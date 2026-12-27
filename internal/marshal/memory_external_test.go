//go:build external && unix

package marshal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
)

// Other processes at the memory of one project. Each is this test binary, which runs only
// the test that started it, in folders of the test.

func anotherProcess(t *testing.T, role string, env ...string) *exec.Cmd {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program, "-test.run=^"+t.Name()+"$")
	cmd.Env = append(append(os.Environ(), env...), "MARSHAL_TEST_ROLE="+role)
	return cmd
}

// A Marshal that is killed in the middle of its saves loses nothing that it has confirmed on
// the page, and the next start finds each memory whole: as it was before the last click or as
// that click made it. While it lives, no second one starts in its project.
func TestKilledWhileItSaves(t *testing.T) {
	folder, state := os.Getenv("MARSHAL_TEST_FOLDER"), os.Getenv(stateVariable)
	if os.Getenv("MARSHAL_TEST_ROLE") == "writer" {
		m := remembers(t, folder, state)
		from, _ := strconv.Atoi(os.Getenv("MARSHAL_TEST_FROM"))
		for n := from; ; n++ {
			if n%3 == 0 {
				title := fmt.Sprint("Note ", n)
				if err := m.r.needsOfTerminal(nil).Memory.Add(title, "Body of "+title, "fact"); err != nil {
					t.Fatal(err)
				}
			}
			c := m.one("Count")
			m.press("edit", map[string]any{"id": c.ID, "title": "Count", "body": fmt.Sprint(n), "kind": "fact", "seen": c.Changed})
			fmt.Println("saved", n)
		}
	}
	folder, state = t.TempDir(), t.TempDir()
	m := remembers(t, folder, state)
	if err := m.r.needsOfTerminal(nil).Memory.Add("Count", "0", "fact"); err != nil {
		t.Fatal(err)
	}
	last, inside := 0, 0
	for round := range 24 {
		m.r.close()
		cmd := anotherProcess(t, "writer", "MARSHAL_TEST_FOLDER="+folder, stateVariable+"="+state, fmt.Sprint("MARSHAL_TEST_FROM=", last+1))
		said := &lockedText{first: make(chan struct{})}
		cmd.Stdout, cmd.Stderr = said, said
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-said.first:
		case <-time.After(20 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("it never saved: %s", said)
		}
		if round == 0 {
			h := newHeads()
			h.engines = &duo{playedEngine: &playedEngine{Head: engines.New()}}
			if _, err := open(h, folder, state, 0); err == nil || !strings.Contains(err.Error(), "Marshal is already open in this folder") {
				t.Errorf("a second one started: %v", err)
			}
		}
		time.Sleep(time.Duration(round*7) * time.Millisecond)
		if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
			t.Fatalf("it ended by itself: %v %s", err, said)
		}
		var exit *exec.ExitError
		if err := cmd.Wait(); !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
			t.Fatalf("not killed: %v %s", err, said)
		}
		saved := last
		for _, line := range strings.Split(said.String(), "\n") {
			if number, ok := strings.CutPrefix(line, "saved "); ok {
				saved, _ = strconv.Atoi(number)
			}
		}
		m.open()
		now, err := strconv.Atoi(m.one("Count").Body)
		if err != nil || now != saved && now != saved+1 {
			t.Fatalf("round %d: %d was confirmed, and now it is %d: %v", round, saved, now, err)
		}
		if now == saved+1 {
			inside++
		}
		glass := m.r.needsOfTerminal(nil).Memory
		all, err := glass.Search("")
		notes := map[string]string{}
		for _, one := range all {
			notes[one.Title] = one.Body
		}
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		for n := 3; n <= saved; n += 3 {
			if title := fmt.Sprint("Note ", n); notes[title] != "Body of "+title {
				t.Fatalf("round %d: %q is lost or damaged: %q", round, title, notes[title])
			}
		}
		// What was begun after the last confirmed click may wait or be kept, and is whole.
		waiting, err := glass.Waiting()
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		for _, one := range waiting {
			if one.Body != "Body of "+one.Title {
				t.Fatalf("round %d: half a proposal: %+v", round, one)
			}
			if err := glass.ChooseSeen(one.ID, "keep", one.Changed, "", time.Time{}); err != nil {
				t.Fatal(err)
			}
		}
		last = now
	}
	t.Logf("24 hard ends in %d confirmed saves; %d times the save after them was whole too", last, inside)
}

// Tool servers of two engines, each a process, propose while both windows change and keep
// memories. Nothing is lost and nothing is written over.
func TestProcessesShareTheMemory(t *testing.T) {
	const each = 20
	folder, state := os.Getenv("MARSHAL_TEST_FOLDER"), os.Getenv(stateVariable)
	if role := os.Getenv("MARSHAL_TEST_ROLE"); role != "" {
		var calls strings.Builder
		for n := range each {
			fmt.Fprintf(&calls, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"memory_remember","arguments":{"title":"%s %d","body":"By %s.","kind":"fact"}}}`+"\n", n+1, role, n, role)
		}
		var told bytes.Buffer
		if _, err := serveTools(strings.Split(os.Getenv("MARSHAL_TEST_ARGS"), "\n"), strings.NewReader(calls.String()), &told); err != nil || strings.Contains(told.String(), `"isError":true`) {
			t.Fatalf("%v %s", err, told.String())
		}
		return
	}
	folder, state = t.TempDir(), t.TempDir()
	m := remembers(t, folder, state)
	if err := m.r.needsOfTerminal(nil).Memory.Add("Count", "0", "fact"); err != nil {
		t.Fatal(err)
	}
	start, err := m.r.memory.ToolsStart(folder, "c1")
	if err != nil {
		t.Fatal(err)
	}
	ctx, end := context.WithTimeout(t.Context(), 60*time.Second)
	defer end()
	var both sync.WaitGroup
	for _, name := range []string{"Claude", "Codex"} {
		cmd := anotherProcess(t, name, "MARSHAL_TEST_FOLDER="+folder, stateVariable+"="+state, "MARSHAL_TEST_ARGS="+strings.Join(start.Args, "\n"))
		both.Go(func() {
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s: %v %s", name, err, out)
			}
		})
	}
	over := make(chan struct{})
	go func() { both.Wait(); close(over) }()
	edits, kept := 0, 0
	for running := true; running || kept < 2*each; {
		select {
		case <-over:
			running = false
		case <-ctx.Done():
			t.Fatalf("%d kept after %d changes", kept, edits)
		default:
		}
		c := m.one("Count")
		edits++
		m.press("edit", map[string]any{"id": c.ID, "title": "Count", "body": fmt.Sprint(edits), "kind": "fact", "seen": c.Changed})
		glass := m.r.needsOfTerminal(nil).Memory
		waiting, err := glass.Waiting()
		if err != nil {
			t.Fatal(err)
		}
		if len(waiting) > 0 {
			one := waiting[0]
			if err := glass.ChooseSeen(one.ID, "keep", one.Changed, "", time.Time{}); err != nil {
				t.Fatal(err)
			}
			kept++
		}
	}
	m.r.close()
	m.open()
	all, err := m.r.needsOfTerminal(nil).Memory.Search("")
	names := map[string]bool{}
	for _, one := range all {
		names[one.Title] = true
	}
	if err != nil || len(all) != 2*each+1 || len(names) != len(all) || m.one("Count").Body != fmt.Sprint(edits) {
		t.Fatalf("%d memories after %d changes, the count is %s: %v", len(all), edits, m.one("Count").Body, err)
	}
	t.Logf("%d proposals of two processes and %d changes of the page, none lost", 2*each, edits)
}

// lockedText is what a process has said so far.
type lockedText struct {
	mu    sync.Mutex
	text  bytes.Buffer
	once  sync.Once
	first chan struct{} // closed with the first line about a save
}

func (l *lockedText) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, err := l.text.Write(p)
	if strings.Contains(l.text.String(), "saved ") {
		l.once.Do(func() { close(l.first) })
	}
	return n, err
}

func (l *lockedText) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// A Marshal that is killed while it brings a saved copy back leaves the memories of the copy
// or those from before it, never a mixture, and the next start mends what was half done.
func TestKilledWhileACopyComesBack(t *testing.T) {
	folder, state := os.Getenv("MARSHAL_TEST_FOLDER"), os.Getenv(stateVariable)
	if os.Getenv("MARSHAL_TEST_ROLE") != "" {
		m := remembers(t, folder, state)
		m.r.endAll()
		fmt.Println("saved is the copy")
		told, back := m.r.bringBack(os.Getenv("MARSHAL_TEST_COPY"))
		if !back {
			t.Fatal(told)
		}
		fmt.Println("whole")
		time.Sleep(time.Minute) // it is killed
		return
	}
	const notes = 40
	folder, state = t.TempDir(), t.TempDir()
	m := remembers(t, folder, state)
	sides := []string{"first", "second"}
	copies := map[string]string{}
	for at, side := range sides {
		for n := range notes {
			title := fmt.Sprint("Note ", n)
			if at == 0 {
				if err := m.r.needsOfTerminal(nil).Memory.Add(title, side, "fact"); err != nil {
					t.Fatal(err)
				}
				continue
			}
			c := m.one(title)
			m.press("edit", map[string]any{"id": c.ID, "title": title, "body": side, "kind": "fact", "seen": c.Changed})
		}
		c, err := m.r.opened.SaveCopy(inACopy...)
		if err != nil {
			t.Fatal(err)
		}
		copies[side] = c.ID
	}
	now, changed, halves := "second", 0, 0
	homes, err := filepath.Glob(filepath.Join(state, "projects", "*", "places"))
	if err != nil || len(homes) != 1 {
		t.Fatalf("%v %v", homes, err)
	}
	half := func() bool {
		_, err := os.Lstat(filepath.Join(filepath.Dir(homes[0]), ".restoring"))
		return err == nil
	}
	var whole time.Duration // how long the first one takes, which is not killed before its end
	for round := range 30 {
		other := sides[0]
		if now == other {
			other = sides[1]
		}
		m.r.close()
		cmd := anotherProcess(t, "restorer", "MARSHAL_TEST_FOLDER="+folder, stateVariable+"="+state, "MARSHAL_TEST_COPY="+copies[other])
		said := &lockedText{first: make(chan struct{})}
		cmd.Stdout, cmd.Stderr = said, said
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-said.first:
		case <-time.After(20 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("it never began: %s", said)
		}
		if began := time.Now(); round == 0 {
			for !strings.Contains(said.String(), "whole") {
				if time.Since(began) > 20*time.Second {
					_ = cmd.Process.Kill()
					t.Fatalf("it never ended: %s", said)
				}
				time.Sleep(time.Millisecond)
			}
			whole = time.Since(began)
		} else if round%3 == 0 { // anywhere
			time.Sleep(whole * time.Duration(round) / 28)
		} else { // from the moment when the data are being changed
			for !half() && !strings.Contains(said.String(), "whole") { // without a pause: it can be over in less than a millisecond
			}
			if round%3 == 2 {
				time.Sleep(whole * time.Duration(round) / 1000)
			}
		}
		if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
			t.Fatalf("it ended by itself: %v %s", err, said)
		}
		_ = cmd.Wait()
		confirmed := strings.Contains(said.String(), "whole")
		if half() {
			halves++
		}
		m.open()
		all, err := m.r.needsOfTerminal(nil).Memory.Search("")
		if err != nil || len(all) != notes {
			t.Fatalf("round %d: %d memories, %v", round, len(all), err)
		}
		is := all[0].Body
		for _, one := range all {
			if one.Body != is || is != now && is != other {
				t.Fatalf("round %d: %q beside %q", round, one.Body, is)
			}
		}
		if confirmed && is != other {
			t.Fatalf("round %d: it was brought back, and now it is %q again", round, is)
		}
		if is != now {
			changed++
		}
		now = is
	}
	if changed == 0 || changed == 30 || halves == 0 {
		t.Errorf("not tried in the middle: %d changed, %d in the middle", changed, halves)
	}
	t.Logf("30 hard ends within %v: %d after the copy was there, %d before, %d in the middle", whole, changed, 30-changed, halves)
}
