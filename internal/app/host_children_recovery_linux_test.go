//go:build linux

package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/worker"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func childrenTestRuntime(t *testing.T) *Runtime {
	t.Helper()
	root := diffTestRepo(t)
	if _, err := Bootstrap(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	r, err := OpenWithOptions(t.Context(), root, Options{RequireLifecycleOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func openChildren(t *testing.T, r *Runtime) *HostChildren {
	t.Helper()
	h, err := OpenHostChildren(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

func readChildren(t *testing.T, h *HostChildren, ok func(hostChildrenFile) bool) hostChildrenFile {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		file, err := h.read(h.path)
		if err == nil && ok(file) {
			return file
		}
		if time.Now().After(deadline) {
			t.Fatalf("the list never became complete: %+v, %v", file, err)
		}
	}
}

func childRuns(ref processgroup.Reference) bool {
	alive, err := processgroup.RunningReference(ref)
	return alive || err != nil
}

// sleeper is a process of this test that a list may name.
func sleeper(t *testing.T) processgroup.Reference {
	t.Helper()
	cmd := exec.Command("/bin/sleep", "300")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	ref, err := processgroup.Identify(cmd)
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func writeChildren(t *testing.T, r *Runtime, name string, content any) string {
	t.Helper()
	data, ok := content.([]byte)
	if !ok {
		var err error
		if data, err = json.Marshal(content); err != nil {
			t.Fatal(err)
		}
	}
	path := statepath.Path(r.ProjectRoot(), "host-children", name+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Host and supervisor are killed. The tool in its own session survives both,
// and the next host ends it by the list on disk.
func TestNextHostStopsWhatACrashLeft(t *testing.T) {
	r := childrenTestRuntime(t)
	first := openChildren(t, r)
	if first.Stopped != 0 || len(first.Left) != 0 {
		t.Fatalf("a new project has leftovers: %+v", first)
	}
	cmd := exec.Command("/bin/sh", "-c", "setsid sleep 300 & wait")
	release, err := processgroup.WrapOwned(cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	if err := processgroup.Start(cmd); err != nil {
		t.Fatal(err)
	}
	file := readChildren(t, first, func(f hostChildrenFile) bool { return len(f.Children) == 1 && len(f.Children[0].Below) >= 2 })
	if info, err := os.Stat(first.path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("list: %v, %v", info, err)
	}
	child := file.Children[0]
	t.Cleanup(func() { _, _ = processgroup.StopOwned(child.Supervisor, processgroup.StopOptions{Known: child.Below}) })
	if child.Program != "sh" || file.Host.PID != os.Getpid() || file.Root != r.ProjectRoot() {
		t.Errorf("list: %+v", file)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	// The host is gone too in this story, so nobody releases the child: a living
	// host would stop its tools itself. Its last list stays on disk.
	first.Close()
	if file, err = first.read(first.path); err != nil || len(file.Children) != 1 {
		t.Fatalf("the list the crash left: %+v, %v", file, err)
	}
	if running, err := processgroup.RunningOf(child); err != nil || len(running) == 0 {
		t.Fatalf("nothing survived, so there is nothing to find: %v", err)
	}
	file.Host = processgroup.Reference{PID: file.Host.PID, Start: file.Host.Start + "1"} // a host that is gone
	old := writeChildren(t, r, strings.TrimSuffix(filepath.Base(first.path), ".json"), file)

	next := openChildren(t, r)
	if next.Stopped != 1 || len(next.Left) != 0 {
		t.Fatalf("stopped %d, left %+v", next.Stopped, next.Left)
	}
	if running, err := processgroup.RunningOf(child); err != nil || len(running) != 0 {
		t.Errorf("still running: %+v, %v", running, err)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the settled list stayed: %v", err)
	}
}

// Without proof nothing is signalled, and the owner can see what was found.
func TestUnprovenLeftoversAreShownNotStopped(t *testing.T) {
	boot, err := processgroup.BootID()
	if err != nil {
		t.Fatal(err)
	}
	r := childrenTestRuntime(t)
	alive := sleeper(t)
	gone := processgroup.Reference{PID: alive.PID, Start: alive.Start + "1"}
	valid := hostChildrenFile{Schema: hostChildrenSchema, Root: r.ProjectRoot(), Boot: boot, Host: gone,
		Children: []processgroup.ChildRecord{{Program: "claude", Supervisor: alive}}}
	change := func(edit func(*hostChildrenFile)) hostChildrenFile { f := valid; edit(&f); return f }
	for name, test := range map[string]struct {
		content any
		reason  string // empty: nothing to show
		stays   bool
	}{
		"another project": {change(func(f *hostChildrenFile) { f.Root = "/elsewhere" }), "another project folder", true},
		"unknown boot":    {change(func(f *hostChildrenFile) { f.Boot = "" }), "restarted", true},
		"earlier boot":    {change(func(f *hostChildrenFile) { f.Boot = "earlier" }), "", false},
		"living host":     {change(func(f *hostChildrenFile) { f.Host = alive }), "still runs", true},
		"newer format":    {change(func(f *hostChildrenFile) { f.Schema = 99 }), "format 99", true},
		"damaged":         {[]byte(`{"schema":1,"chil`), "damaged", true},
		"reused process IDs": {change(func(f *hostChildrenFile) {
			f.Children = []processgroup.ChildRecord{{Program: "claude", Supervisor: gone}}
		}), "", false},
	} {
		t.Run(name, func(t *testing.T) {
			path := writeChildren(t, r, "earlier", test.content)
			h := openChildren(t, r)
			h.Close()
			if h.Stopped != 0 || !childRuns(alive) {
				t.Fatal("an unproven process was stopped")
			}
			if test.reason == "" && len(h.Left) != 0 || test.reason != "" && (len(h.Left) != 1 || !strings.Contains(h.Left[0].Reason, test.reason)) {
				t.Errorf("shown: %+v", h.Left)
			}
			if _, err := os.Stat(path); (err == nil) != test.stays {
				t.Errorf("the list on disk: %v", err)
			}
			_ = os.Remove(path)
		})
	}
	r.ownerMu.Lock()
	lock := r.ownerLock
	r.ownerLock = nil
	r.ownerMu.Unlock()
	_, err = OpenHostChildren(t.Context(), r)
	r.ownerMu.Lock()
	r.ownerLock = lock
	r.ownerMu.Unlock()
	if !errors.Is(err, ErrRuntimeOwned) {
		t.Errorf("a client that does not own the project: %v", err)
	}
}

// A project with saved work keeps every byte of it.
func TestHostChildrenKeepExistingProjectState(t *testing.T) {
	r := childrenTestRuntime(t)
	if err := os.WriteFile(statepath.Path(r.ProjectRoot(), "saved-by-the-owner"), []byte("value"), 0o600); err != nil {
		t.Fatal(err)
	}
	state := func() map[string][32]byte {
		files := map[string][32]byte{}
		err := filepath.WalkDir(statepath.Path(r.ProjectRoot()), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return err
			}
			data, err := os.ReadFile(path)
			files[path] = sha256.Sum256(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	before := state()
	h := openChildren(t, r)
	cmd := exec.Command("/bin/sleep", "300")
	session, err := processgroup.StartSession(cmd, processgroup.SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	readChildren(t, h, func(f hostChildrenFile) bool { return len(f.Children) == 1 })
	if err := session.Stop(); err != nil {
		t.Fatal(err)
	}
	_ = session.Wait()
	h.Close()
	after := state()
	for path, sum := range before {
		if after[path] != sum {
			t.Errorf("%s changed", path)
		}
	}
	if len(after) != len(before) {
		t.Errorf("%d files became %d", len(before), len(after))
	}
}

// Forty children through the launch paths of the product, each started by a
// goroutine whose thread then ends, and 128 more threads ending around them.
func TestProviderLaunchesSurviveThreadChurn(t *testing.T) {
	home, err := os.MkdirTemp("", "hc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	h := openChildren(t, childrenTestRuntime(t))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	const each = 10
	var ends sync.WaitGroup // every wait for a child
	var launched sync.WaitGroup
	var mu sync.Mutex
	var direct []processgroup.Reference
	launch := func(start func(dir string) error) {
		for range each {
			dir := t.TempDir()
			launched.Go(func() {
				runtime.LockOSThread() // never unlocked: this thread ends
				if err := start(dir); err != nil {
					t.Error(err)
				}
			})
		}
	}
	launch(func(dir string) error { // native workers
		native := driver.Native{Provider: "fake", Binary: "/bin/sleep", Parse: func([]byte) []marshal.CommandRecord { return nil }, Args: func(driver.Request) []string { return []string{"300"} }}
		handle, err := native.Launch(ctx, driver.Request{RunID: "run", Task: marshal.Task{PlanTaskID: filepath.Base(dir), BaseCommit: "base", Worker: "fake"}, Worktree: dir, Brief: "write"})
		if err == nil {
			ends.Go(func() { _, _ = native.Wait(context.WithoutCancel(ctx), handle) })
		}
		return err
	})
	launch(func(dir string) error { // supervised workers
		ends.Go(func() {
			_, _ = worker.New(0, 5*time.Second, 1<<10).Run(ctx, adapter.Command{Path: "/bin/sleep", Args: []string{"300"}, Dir: dir})
		})
		return nil
	})
	launch(func(dir string) error { // conversations
		p, err := chattransport.ExecRunner{}.Start(ctx, "/bin/sleep", dir, []string{"300"}, os.Environ())
		if err == nil {
			ends.Go(func() { _ = p.Wait() })
		}
		return err
	})
	launch(func(dir string) error { // helpers that their caller stops
		cmd := exec.CommandContext(ctx, "/bin/sleep", "300")
		cmd.Dir = dir
		cleanup, err := workerlaunch.Start(cmd)
		if err != nil {
			return err
		}
		ref, err := processgroup.Identify(cmd)
		mu.Lock()
		direct = append(direct, ref)
		mu.Unlock()
		ends.Go(func() { _ = cmd.Wait(); cleanup() })
		return err
	})
	launched.Wait()
	if t.Failed() {
		cancel()
		ends.Wait()
		t.FailNow()
	}
	// The supervisor and the program below it.
	file := readChildren(t, h, func(f hostChildrenFile) bool {
		for _, child := range f.Children {
			if len(child.Below) == 0 {
				return false
			}
		}
		return len(f.Children) == 3*each
	})
	all := append([]processgroup.ChildRecord(nil), file.Children...)
	for _, ref := range direct {
		all = append(all, processgroup.ChildRecord{Supervisor: ref})
	}
	if len(all) != 4*each {
		t.Fatalf("%d children", len(all))
	}

	var in, out sync.WaitGroup
	gate := make(chan struct{})
	in.Add(128)
	for range 128 {
		out.Go(func() { runtime.LockOSThread(); in.Done(); <-gate })
	}
	in.Wait()
	close(gate)
	out.Wait()
	time.Sleep(500 * time.Millisecond)
	owners := map[string]int{}
	for _, child := range all {
		if !childRuns(child.Supervisor) {
			t.Errorf("%s (%d) did not survive", child.Program, child.Supervisor.PID)
		}
	}
	lists, _ := filepath.Glob("/proc/self/task/*/children")
	for _, list := range lists {
		data, _ := os.ReadFile(list)
		for _, pid := range strings.Fields(string(data)) {
			for _, child := range all {
				if strconv.Itoa(child.Supervisor.PID) == pid {
					owners[filepath.Dir(list)]++
				}
			}
		}
	}
	if len(owners) != 1 {
		t.Errorf("the children come from %d threads: %v", len(owners), owners)
	}
	cancel()
	ends.Wait()
	if running, err := processgroup.RunningOf(all...); err != nil || len(running) != 0 {
		t.Errorf("left after the stop: %+v, %v", running, err)
	}
	h.Close()
	if _, err := os.Stat(h.path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the list stayed: %v", err)
	}
}
