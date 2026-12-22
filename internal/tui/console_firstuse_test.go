package tui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/setup"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/rivo/uniseg"
)

// consoleFirstUseInstall puts empty programs on the test's PATH.
func consoleFirstUseInstall(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 97\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// consoleFirstUseWorkspace is a real Board workspace before any run, with one
// finished readiness probe, on a PATH holding only Git, tmux, npm, node and
// the given programs. No program on it is ever run.
func consoleFirstUseWorkspace(t *testing.T, programs ...string) (*Workspace, *consoleFirstUse, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	consoleFirstUseInstall(t, dir, "git", "tmux", "npm", "node")
	consoleFirstUseInstall(t, dir, programs...)
	savedParts, savedCopy, savedSetup := v2ProbeParts, webLinkCopy, setup.Current()
	w := NewWorkspace(nil, "project", "session")
	w.screen = NewScreen(nil)
	t.Cleanup(func() {
		w.Close()
		v2ProbeParts, webLinkCopy = savedParts, savedCopy
		setup.Publish(savedSetup)
	})
	setup.Publish(nil)
	v2ProbeParts.lead = func(string) string { return "" }
	v2ProbeParts.lookPath = exec.LookPath
	v2ProbeParts.repo = func(context.Context, string) v2Repo { return v2Repo{} }
	v2ProbeParts.platform = func() (bool, string, string) { return true, "Linux amd64", "" }
	v2ProbeParts.browser = func() (bool, string) { return true, "" }
	v2ProbeParts.telemetry = func(string) (bool, bool) { return false, true }
	v2ProbeParts.current = func(context.Context, string) (string, bool) { return "", false }
	webLinkCopy = func(*Workspace, string) (bool, error) {
		t.Error("clipboard used without a copy")
		return false, nil
	}
	w.refreshV2Marshal(t.Context(), v2ProbeInput{})
	return w, w.newConsoleFirstUse(), dir
}

func consoleFirstUseText(lines []string) string { return StripANSI(strings.Join(lines, "\n")) }

// consoleFirstUseWait repaints until the card shows want, as the UI loop does.
func consoleFirstUseWait(t *testing.T, f *consoleFirstUse, v console.FirstUseView, want string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		text := consoleFirstUseText(f.View(v))
		if strings.Contains(text, want) {
			return text
		}
		if time.Now().After(deadline) {
			t.Fatalf("card never showed %q:\n%s", want, text)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func consoleFirstUseRow(text, engine string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if strings.Contains(line, engine) {
			return line
		}
	}
	return ""
}

var consoleFirstUseWide = console.FirstUseView{Cols: 120, Rows: 37, Focused: true}

const consoleFirstUseCodex = "npm i -g @openai/codex"

// The command is known before the host's program check ends. This reason is
// only shown once it has, so a later result cannot replace the card mid-test.
const consoleFirstUseChecked = "codex was not found on PATH."

// The rows are the Board's own readiness: ready, missing and unknown, with
// OpenCode a worker only. The one command comes from the host's check.
func TestConsoleFirstUseReadinessFromBoard(t *testing.T) {
	w, f, _ := consoleFirstUseWorkspace(t, "claude", "opencode")
	w.prov.mu.Lock()
	w.prov.snap = providerSnapshot{Loaded: true, At: time.Now(), Providers: []store.ProviderStatus{{Provider: "claude", VerifiedAt: time.Now()}}}
	w.prov.mu.Unlock()
	text := consoleFirstUseWait(t, f, consoleFirstUseWide, consoleFirstUseChecked)
	for engine, state := range map[string]string{"Claude": "ready", "Codex": "missing", "Antigravity": "missing", "OpenCode (worker only)": "unknown"} {
		if row := consoleFirstUseRow(text, engine); !strings.Contains(row, state) {
			t.Errorf("%s: %q, want %s", engine, row, state)
		}
	}
	if strings.Count(text, "$ ") != 1 || !strings.Contains(text, "codex was not found on PATH.") {
		t.Errorf("want one command and one reason:\n%s", text)
	}
}

// A missing system program takes c, with the command of the package manager
// this machine has. It is a program, not an engine.
func TestConsoleFirstUseSystemProgram(t *testing.T) {
	_, f, dir := consoleFirstUseWorkspace(t, "claude", "brew")
	if err := os.Remove(filepath.Join(dir, "tmux")); err != nil {
		t.Fatal(err)
	}
	text := consoleFirstUseWait(t, f, consoleFirstUseWide, "$ brew install tmux")
	if !strings.Contains(consoleFirstUseRow(text, "brew install tmux"), "c copy") || !strings.Contains(text, "Programs on this machine") ||
		!strings.Contains(text, consoleFirstUseCodex) || !strings.Contains(consoleFirstUseRow(text, "tmux  "), "missing") {
		t.Fatalf("tmux guidance:\n%s", text)
	}
}

// Without npm here the card still shows the one install command Marshal knows
// for Codex, as Home does, and nothing else.
func TestConsoleFirstUseNoVerifiedCommand(t *testing.T) {
	w, f, dir := consoleFirstUseWorkspace(t, "claude")
	if err := os.Remove(filepath.Join(dir, "npm")); err != nil {
		t.Fatal(err)
	}
	f.View(consoleFirstUseWide)
	w.workers.wg.Wait()
	if setup.Current() == nil {
		t.Fatal("the first paint asked for no program check")
	}
	text := consoleFirstUseText(f.View(consoleFirstUseWide))
	if !strings.Contains(consoleFirstUseRow(text, "Codex"), "missing") || !strings.Contains(text, "Check again") {
		t.Fatalf("card:\n%s", text)
	}
	for _, never := range []string{"curl", "sudo", "brew"} {
		if strings.Contains(text, never) {
			t.Errorf("unknown command %q shown:\n%s", never, text)
		}
	}
	if strings.Count(text, "$ ") != 1 || !strings.Contains(text, "$ "+consoleFirstUseCodex) {
		t.Errorf("known command missing:\n%s", text)
	}
	if f.Key(consoleFirstUseWide, KeyEvent{Type: KeyRune, Rune: '4'}) {
		t.Error("4 taken with nothing to copy")
	}
}

// Creating the card checks nothing. Painting it asks for one program check,
// and for none when this process already has one.
func TestConsoleFirstUseChecksOnce(t *testing.T) {
	w, f, _ := consoleFirstUseWorkspace(t, "claude")
	w.workers.wg.Wait()
	if setup.Current() != nil {
		t.Fatal("creating the card checked programs")
	}
	f.View(consoleFirstUseWide)
	w.workers.wg.Wait()
	first := setup.Current()
	for range 5 {
		f.View(consoleFirstUseWide)
		w.newConsoleFirstUse().View(consoleFirstUseWide)
	}
	w.workers.wg.Wait()
	if first == nil || setup.Current() != first {
		t.Fatal("painting repeated the program check")
	}
}

// Copy hands over the exact command. The answer says what the clipboard did,
// and the command stays selectable.
func TestConsoleFirstUseCopy(t *testing.T) {
	for _, tc := range []struct {
		name string
		sure bool
		err  error
		want string
	}{
		{"confirmed", true, nil, "Copied"},
		{"sent to the terminal", false, nil, "Sent. Select if paste fails."},
		{"denied", false, errors.New("no clipboard"), "Copy blocked. Select command."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, f, _ := consoleFirstUseWorkspace(t, "claude", "agy", "opencode")
			var copied []string
			webLinkCopy = func(_ *Workspace, text string) (bool, error) {
				copied = append(copied, text)
				return tc.sure, tc.err
			}
			consoleFirstUseWait(t, f, consoleFirstUseWide, consoleFirstUseChecked)
			if !f.Key(consoleFirstUseWide, KeyEvent{Type: KeyRune, Rune: 'c'}) {
				t.Fatal("c not taken")
			}
			text := consoleFirstUseWait(t, f, consoleFirstUseWide, tc.want)
			if !strings.Contains(text, "$ "+consoleFirstUseCodex) {
				t.Fatalf("command left the card:\n%s", text)
			}
			w.workers.wg.Wait()
			if !slices.Equal(copied, []string{consoleFirstUseCodex}) {
				t.Fatalf("copied %q", copied)
			}
		})
	}
}

// Check again reads PATH: the owner's fix shows without a restart and the
// command goes. An unchanged machine is answered in place.
func TestConsoleFirstUseCheckAgain(t *testing.T) {
	w, f, dir := consoleFirstUseWorkspace(t, "claude")
	one := KeyEvent{Type: KeyRune, Rune: '1'}
	consoleFirstUseWait(t, f, consoleFirstUseWide, consoleFirstUseChecked)
	if !f.Key(consoleFirstUseWide, one) {
		t.Fatal("1 not taken")
	}
	consoleFirstUseWait(t, f, consoleFirstUseWide, "Check complete")
	consoleFirstUseInstall(t, dir, "codex")
	if row := consoleFirstUseRow(consoleFirstUseText(f.View(consoleFirstUseWide)), "Codex"); !strings.Contains(row, "missing") {
		t.Fatalf("changed without a check: %q", row)
	}
	f.Key(consoleFirstUseWide, one)
	w.workers.wg.Wait()
	text := consoleFirstUseText(f.View(consoleFirstUseWide))
	if row := consoleFirstUseRow(text, "Codex"); row == "" || strings.Contains(row, "missing") || strings.Contains(text, "$ ") {
		t.Fatalf("after the fix:\n%s", text)
	}
}

// While the Board's own probe runs, Check again says it failed and changes
// nothing; the next press works.
func TestConsoleFirstUseCheckBusy(t *testing.T) {
	w, f, dir := consoleFirstUseWorkspace(t, "claude")
	one := KeyEvent{Type: KeyRune, Rune: '1'}
	consoleFirstUseWait(t, f, consoleFirstUseWide, consoleFirstUseChecked)
	running := func(on bool) {
		w.v2m.mu.Lock()
		w.v2m.running = on
		w.v2m.mu.Unlock()
	}
	consoleFirstUseInstall(t, dir, "codex")
	running(true)
	f.Key(consoleFirstUseWide, one)
	if text := consoleFirstUseWait(t, f, consoleFirstUseWide, "Check failed. Try again."); !strings.Contains(consoleFirstUseRow(text, "Codex"), "missing") {
		t.Fatalf("a refused check changed the rows:\n%s", text)
	}
	running(false)
	f.Key(consoleFirstUseWide, one)
	w.workers.wg.Wait()
	if row := consoleFirstUseRow(consoleFirstUseText(f.View(consoleFirstUseWide)), "Codex"); row == "" || strings.Contains(row, "missing") {
		t.Fatalf("second check: %q", row)
	}
}

// One job per press while it runs; Close drops its late result, the card
// works again after a reconnect, and a closed workspace leaves nothing
// pending.
func TestConsoleFirstUseCloseAndReconnect(t *testing.T) {
	w, f, _ := consoleFirstUseWorkspace(t, "claude")
	copyKey := KeyEvent{Type: KeyRune, Rune: 'c'}
	consoleFirstUseWait(t, f, consoleFirstUseWide, consoleFirstUseChecked)
	gate, entered := make(chan struct{}), make(chan struct{}, 4)
	webLinkCopy = func(*Workspace, string) (bool, error) {
		entered <- struct{}{}
		<-gate
		return true, nil
	}
	if !f.Key(consoleFirstUseWide, copyKey) {
		t.Fatal("c not taken")
	}
	<-entered
	if !f.Key(consoleFirstUseWide, copyKey) {
		t.Fatal("repeat press fell through")
	}
	if text := consoleFirstUseText(f.View(consoleFirstUseWide)); !strings.Contains(text, "Copying...") {
		t.Fatalf("while copying:\n%s", text)
	}
	f.Close()
	close(gate)
	w.workers.wg.Wait()
	if len(entered) != 0 {
		t.Fatal("two copies for one job")
	}
	f.mu.Lock()
	late := len(f.done)
	f.mu.Unlock()
	if late != 0 || f.ctx != nil {
		t.Fatalf("%d late results kept after Close", late)
	}
	if text := consoleFirstUseText(f.View(consoleFirstUseWide)); strings.Contains(text, "Cop") || !strings.Contains(text, "Check again") {
		t.Fatalf("after reconnect:\n%s", text)
	}
	one := KeyEvent{Type: KeyRune, Rune: '1'}
	f.Key(consoleFirstUseWide, one)
	consoleFirstUseWait(t, f, consoleFirstUseWide, "Check complete")
	w.Close()
	f.Close()
	f.Key(consoleFirstUseWide, one)
	if text := consoleFirstUseText(f.View(consoleFirstUseWide)); strings.Contains(text, "Checking...") {
		t.Fatalf("a refused job stays pending:\n%s", text)
	}
}

// The card yields to the blocked launch screen, to other focus, to pasted
// text and to every key it does not own, and fits narrow terminals or not at
// all.
func TestConsoleFirstUseYieldsAndFits(t *testing.T) {
	w, f, _ := consoleFirstUseWorkspace(t, "claude")
	one := KeyEvent{Type: KeyRune, Rune: '1'}
	unfocused := consoleFirstUseWide
	unfocused.Focused = false
	pasted := one
	pasted.Burst = true
	if f.Key(unfocused, one) || f.Key(consoleFirstUseWide, pasted) {
		t.Fatal("took a key it does not own")
	}
	for _, r := range "rqams?" {
		if f.Key(consoleFirstUseWide, KeyEvent{Type: KeyRune, Rune: r}) {
			t.Fatalf("took %q", r)
		}
	}
	if f.Key(consoleFirstUseWide, KeyEvent{Type: KeyEnter}) {
		t.Fatal("took Enter")
	}
	for _, v := range []console.FirstUseView{{Cols: 48, Rows: 27, ASCII: true}, {Cols: 80, Rows: 21}, {Cols: 120, Rows: 37, Light: true}} {
		lines := f.View(v)
		if len(lines) == 0 || len(lines) > v.Rows {
			t.Fatalf("%dx%d: %d rows", v.Cols, v.Rows, len(lines))
		}
		for _, line := range lines {
			if n := uniseg.StringWidth(StripANSI(line)); n != v.Cols {
				t.Fatalf("%dx%d: row is %d cells: %q", v.Cols, v.Rows, n, StripANSI(line))
			}
		}
	}
	if f.View(console.FirstUseView{Cols: 30, Rows: 20}) != nil {
		t.Fatal("painted without room")
	}
	w.launch.mu.Lock()
	w.launch.phase = launchBlocked
	w.launch.mu.Unlock()
	if f.View(consoleFirstUseWide) != nil || f.Key(consoleFirstUseWide, one) {
		t.Fatal("card over the blocked launch screen")
	}
}
