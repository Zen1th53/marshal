//go:build unix

package adapters

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// The programs are empty files that are never started: run plays them.
func TestPrepare(t *testing.T) {
	programs := t.TempDir()
	for _, name := range []string{"node", "npm", "codex"} {
		if err := os.WriteFile(filepath.Join(programs, name), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := lookup("codex")
	node, offline := "18.1.0", true
	put := func(folder, version string) {
		home := filepath.Join(folder, "node_modules", filepath.FromSlash(a.Package))
		_ = os.MkdirAll(home, 0o700)
		_ = os.WriteFile(filepath.Join(home, "package.json"), fmt.Appendf(nil, `{"name":%q,"version":%q,"bin":"main.js"}`, a.Package, version), 0o600)
		_ = os.WriteFile(filepath.Join(home, "main.js"), nil, 0o600)
	}
	k := &Keeper{Folder: filepath.Join(t.TempDir(), "adapters"), Env: []string{"PATH=" + programs}}
	k.Run = func(_ context.Context, program string, _ []string, folder string, _ []string, line func(string)) error {
		switch {
		case filepath.Base(program) == "node":
			line("node " + node + " " + program)
		case offline:
			line("npm error code ENOTFOUND")
			return errors.New("exit 1")
		default:
			put(folder, a.Version)
		}
		return nil
	}
	refused := func(engine, words string, button bool) {
		t.Helper()
		_, err := k.Prepare(context.Background(), engine, "", func(string) {})
		var p *Problem
		if !errors.As(err, &p) || !strings.Contains(p.Text, words) || button != (p.Page != "") {
			t.Errorf("%v, want %q", err, words)
		}
	}
	var said []string
	ready := func(want string) *Launch {
		t.Helper()
		said = nil
		l, err := k.Prepare(context.Background(), "codex", "", func(line string) { said = append(said, line) })
		if err != nil || l.Version != want {
			t.Fatalf("%+v, %v", l, err)
		}
		return l
	}
	refused("claude", "not installed", true)
	refused("codex", "Node.js 22", true)
	node = "22.5.0"
	refused("codex", "there is no network", false)
	put(k.home(a, "1.0.0"), "1.0.0")
	old := ready("1.0.0") // the upgrade fails, so the old one goes on
	const upgrading = "Upgrading what Codex needs. This can take some minutes."
	if !slices.Equal(said, []string{upgrading, "The newer adapter for Codex could not be downloaded: there is no network. Marshal uses 1.0.0."}) {
		t.Errorf("said %q", said)
	}
	offline = false
	ready(a.Version).Release()
	if !slices.Equal(said, []string{upgrading, "Starting Codex…"}) {
		t.Errorf("said %q", said)
	}
	if ready(a.Version).Release(); len(said) != 0 {
		t.Errorf("said %q about an adapter that is there", said)
	}
	if node = "18.1.0"; k.node == "" { // it was good, so it is not asked at every opening
		t.Error("the Node.js that was found is not kept")
	}
	ready(a.Version).Release()
	k.Worked("codex", a.Version)
	if len(k.installed(a)) != 2 {
		t.Error("a version in use was deleted")
	}
	old.Release()
	k.Worked("codex", a.Version)
	if have := k.installed(a); len(have) != 1 || have[0] != a.Version {
		t.Errorf("installed: %v", have)
	}
}

// Antigravity speaks ACP itself: no Node.js, no npm, no folder needed.
func TestBuiltIn(t *testing.T) {
	programs := t.TempDir()
	k := &Keeper{Env: []string{"PATH=" + programs}}
	list := k.List()
	if len(list) != 3 || list[2].Engine != "antigravity" || list[2].Title != "Antigravity" || list[2].Found || list[2].Version != "" {
		t.Fatalf("without agy: %+v", list)
	}
	if _, err := k.Prepare(context.Background(), "antigravity", "", func(string) {}); err == nil {
		t.Fatal("prepared without agy")
	} else {
		var p *Problem
		if !errors.As(err, &p) || p.Label != "Install Antigravity" || p.Page != "https://antigravity.google/download" {
			t.Errorf("got %+v", err)
		}
	}
	agy := filepath.Join(programs, "agy")
	if err := os.WriteFile(agy, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	list = k.List()
	if !list[2].Found || list[2].Version != builtIn {
		t.Fatalf("with agy: %+v", list[2])
	}
	var said []string
	l, err := k.Prepare(context.Background(), "antigravity", "", func(line string) { said = append(said, line) })
	if err != nil || l.Version != builtIn || l.Program != agy || !slices.Equal(l.Args, []string{"acp"}) || len(said) != 0 {
		t.Fatalf("launch: %+v, err=%v, said=%q", l, err, said)
	}
	l.Release()
	k.Worked("antigravity", l.Version)
	if _, err := k.Prepare(context.Background(), "antigravity", builtIn, func(string) {}); err == nil {
		t.Error("retried built-in ACP when it was excluded")
	}
}

// Whoever waits while somebody else installs is told that it goes on.
func TestWaitingTells(t *testing.T) {
	programs, folder := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(programs, "npm"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		k := &Keeper{Folder: folder, Env: []string{"PATH=" + programs}}
		k.Run = func(context.Context, string, []string, string, []string, func(string)) error {
			return errors.New("exit 1")
		}
		a, _ := lookup("claude")
		unlock, err := lock(t.Context(), filepath.Join(folder, ".lock"))
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(12*time.Second, unlock)
		var said []string
		_ = k.install(t.Context(), a, folder, func(line string) { said = append(said, line) })
		if !slices.Equal(said, []string{"Installing what Claude Code needs. This can take some minutes.",
			"Installing what Claude Code needs, 5 seconds so far.", "Installing what Claude Code needs, 10 seconds so far."}) {
			t.Errorf("said %q", said)
		}
	})
}

func TestSharedInstall(t *testing.T) {
	if numbers("1.-1.0") != nil {
		t.Fatal("accepted a negative version")
	}
	root := t.TempDir()
	programs := t.TempDir()
	for _, name := range []string{"codex", "node", "npm"} {
		if err := os.WriteFile(filepath.Join(programs, name), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := lookup("codex")
	folder := filepath.Join(root, "[a]", a.Engine)
	old := filepath.Join(folder, staging+"partial")
	other := filepath.Join(root, "a", a.Engine, staging+"live")
	for _, path := range []string{old, other} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var installs atomic.Int32
	fresh := func() *Keeper {
		k := &Keeper{Folder: filepath.Dir(folder), Env: []string{"PATH=" + programs}}
		k.Run = func(_ context.Context, program string, _ []string, place string, _ []string, line func(string)) error {
			if filepath.Base(program) == "node" {
				line("node 22.0.0 " + program)
				return nil
			}
			installs.Add(1)
			home := filepath.Join(place, "node_modules", a.Package)
			if err := os.MkdirAll(home, 0700); err != nil {
				return err
			}
			data := fmt.Appendf(nil, `{"name":%q,"version":%q,"bin":"main.js"}`, a.Package, a.Version)
			if err := os.WriteFile(filepath.Join(home, "package.json"), data, 0600); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(home, "main.js"), nil, 0600)
		}
		return k
	}
	var both sync.WaitGroup
	for range 2 {
		both.Go(func() {
			launch, err := fresh().Prepare(t.Context(), a.Engine, "", func(string) {})
			if err != nil {
				t.Error(err)
				return
			}
			launch.Release()
		})
	}
	both.Wait()
	if installs.Load() != 1 {
		t.Fatal(installs.Load())
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("partial install remained")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("removed another installation")
	}
	k := fresh()
	k.Folder = filepath.Join(programs, "node")
	if _, err := k.Prepare(t.Context(), a.Engine, "", func(string) {}); err == nil || err.Error() != "Marshal cannot write to its folder for the adapters." {
		t.Fatal(err)
	}
}

func TestInstallProgram(t *testing.T) {
	bin := t.TempDir()
	put := func(path string) {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(bin, "npm"))
	put(filepath.Join(bin, "node"))
	k := Keeper{Folder: t.TempDir(), Env: []string{"PATH=" + bin}}
	attempts := 0
	k.Run = func(_ context.Context, program string, args []string, folder string, _ []string, line func(string)) error {
		if filepath.Base(program) == "node" {
			line("node 22.1.0 " + program)
			return nil
		}
		attempts++
		if !slices.Contains(args, "--include=optional") || !slices.Contains(args, "--ignore-scripts") || !slices.Contains(args, "@anthropic-ai/claude-code@2.1.358") {
			t.Fatal(args)
		}
		if attempts == 1 {
			return errors.New("private failure")
		}
		put(filepath.Join(folder, "node_modules", "@anthropic-ai", "claude-code-"+platform(), "claude"))
		pkg := filepath.Join(folder, "node_modules", "@anthropic-ai", "claude-code", "package.json")
		put(pkg)
		if err := os.WriteFile(pkg, []byte(`{"name":"@anthropic-ai/claude-code","version":"2.1.358"}`), 0600); err != nil {
			t.Fatal(err)
		}
		return nil
	}
	var progress []string
	install := func() error {
		return k.Install(t.Context(), "claude", func(s string) { progress = append(progress, s) })
	}
	if k.List()[0].Found || attempts != 0 {
		t.Fatal("started before click")
	}
	if err := install(); err == nil || strings.Contains(err.Error(), "private") || k.List()[0].Found {
		t.Fatal(err)
	}
	if err := install(); err != nil || !k.List()[0].Found || len(progress) == 0 {
		t.Fatal(err, progress)
	}
	if got := k.List()[0].Program; got != "2.1.358" {
		t.Fatalf("installed version %q", got)
	}
	a, _ := lookup("claude")
	home := filepath.Join(k.home(a, a.Version), "node_modules", a.Package)
	put(filepath.Join(home, "main.js"))
	if err := os.WriteFile(filepath.Join(home, "package.json"), fmt.Appendf(nil, `{"name":%q,"version":%q,"bin":"main.js"}`, a.Package, a.Version), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(prefix string) {
		l, err := k.Prepare(t.Context(), "claude", "", func(s string) { t.Log(s) })
		if err != nil {
			t.Fatal(err)
		}
		defer l.Release()
		if !strings.HasPrefix(l.Env[0], "CLAUDE_CODE_EXECUTABLE="+filepath.Clean(prefix)+string(filepath.Separator)) {
			t.Fatal(l.Env)
		}
	}
	check(k.Folder)
	put(filepath.Join(bin, "claude"))
	if err := install(); err != nil || attempts != 2 {
		t.Fatal(err, attempts)
	}
	check(bin)
}

func TestClaudeMusl(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
	k := Keeper{Folder: t.TempDir()}
	dir := filepath.Join(k.Folder, "claude", "program", "node_modules", "@anthropic-ai", "claude-code-"+platform()+"-musl")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "claude"), nil, 0700); err != nil {
		t.Fatal(err)
	}
	if !k.List()[0].Found {
		t.Fatal("npm selected the musl binary but it was not found")
	}
}
