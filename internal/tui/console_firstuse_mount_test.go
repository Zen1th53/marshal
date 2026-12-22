package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/setup"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/store"
)

func firstUseShell(t *testing.T) (*Workspace, string) {
	t.Helper()
	w, dir := firstUseShellWithoutPlanner(t)
	saveFirstUsePlanner(t, w)
	return w, dir
}

// A saved planner is independent of the project's first work-mode choice.
func saveFirstUsePlanner(t *testing.T, w *Workspace) {
	t.Helper()
	root := w.providerRoot()
	if err := w.savePlannerChoice(root, "claude"); err != nil {
		t.Fatal(err)
	}
	v2ProbeParts.lead = project.SavedPlanner
	w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: root})
}

func firstUseShellWithoutPlanner(t *testing.T) (*Workspace, string) {
	t.Helper()
	return firstUseShellWith(t, "claude", "opencode")
}

func firstUseShellWith(t *testing.T, programs ...string) (*Workspace, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("TMUX", "")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "")
	w, _, dir := consoleFirstUseWorkspace(t, programs...)
	w.workDir = t.TempDir()
	w.homeBoard = true
	w.boardSettings.chooseWorkMode = true
	w.theme = NewTheme(ThemeNoColor, true, false)
	w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
	w.screen = NewScreen(w.terminal)
	t.Cleanup(w.detachConsole)
	return w, dir
}

func firstUseFrame(w *Workspace) string {
	lines, _, _ := w.frameLinesFull(80, 24)
	return consoleFirstUseText(lines)
}

func enterFirstUse(t *testing.T, w *Workspace) *consoleStatus {
	t.Helper()
	consoleViewCommand(t, w, t.Context(), "/view console")
	firstUseFrame(w)
	w.workers.wg.Wait()
	text := firstUseFrame(w)
	if w.consoleMount == nil || !strings.Contains(text, "TYPE") || strings.Contains(text, "Nothing waits on you.") ||
		!strings.Contains(text, "$ "+consoleFirstUseCodex) {
		t.Fatalf("first use did not open in TYPE:\n%s", text)
	}
	return w.consoleMount
}

func TestConsoleFirstUseMountPlanner(t *testing.T) {
	w, _ := firstUseShellWithoutPlanner(t)
	consoleViewCommand(t, w, t.Context(), "/view console")
	text := firstUseFrame(w)
	w.workers.wg.Wait()
	b := w.boardV2()
	if !firstRunOpen(b) || b.Decision != nil || b.Inbox.Count == 0 || !strings.Contains(text, "Choose your planner") ||
		strings.Contains(text, "Engines on this machine") || setup.Current() != nil {
		t.Fatalf("expected only the planner prompt before setup:\n%s", text)
	}

	saveFirstUsePlanner(t, w)
	enterFirstUse(t, w)
}

func TestConsoleFirstUseMountHidden(t *testing.T) {
	w, _ := firstUseShell(t)
	hidden := func(cols, rows int) {
		t.Helper()
		lines, _, _ := w.frameLinesFull(cols, rows)
		w.workers.wg.Wait()
		if setup.Current() != nil || strings.Contains(consoleFirstUseText(lines), "Engines on this machine") {
			t.Fatal("hidden card painted or checked PATH")
		}
	}
	hidden(80, 24)
	w.boardSettings.chooseWorkMode = false
	w.marshalSaid.Store(&marshalSaid{text: "A previous reply", at: time.Now()})
	consoleViewCommand(t, w, t.Context(), "/view console")
	hidden(80, 24)
	w.marshalSaid.Store(nil)
	w.boardSettings.chooseWorkMode = true
	hidden(39, 24)
	hidden(80, 6)
	w.launch.mu.Lock()
	w.launch.phase = launchBlocked
	w.launch.mu.Unlock()
	hidden(80, 24)
	w.launch.mu.Lock()
	w.launch.phase = launchReady
	w.launch.mu.Unlock()
	dvInbox(w, "one.example")
	hidden(80, 24)
	dvInbox(w)
	enterFirstUse(t, w)
}

func TestConsoleFirstUseMountAfterQuestions(t *testing.T) {
	w, _ := firstUseShell(t)
	w.boardSettings.chooseWorkMode = false
	w.boardSettings.workMode = "auto"
	if firstRunOpen(w.boardV2()) {
		t.Fatal("expected both onboarding questions to be closed")
	}
	c := enterFirstUse(t, w)
	statusPress(t, w, "\t")
	if !c.firstView.Focused {
		t.Fatal("missing program did not receive KEYS after onboarding")
	}
	statusPress(t, w, "1")
	w.workers.wg.Wait()
	if text := firstUseFrame(w); !strings.Contains(text, "Check complete") || !strings.Contains(text, "$ "+consoleFirstUseCodex) {
		t.Fatalf("missing program could not be rechecked after onboarding:\n%s", text)
	}
}

func TestConsoleFirstUseMountUnpaintedCopy(t *testing.T) {
	w, _ := firstUseShell(t)
	c := enterFirstUse(t, w)
	statusPress(t, w, "\t")
	verified := setup.Current()
	setup.Publish(nil)
	if text := firstUseFrame(w); !c.firstView.Focused || !strings.Contains(consoleFirstUseRow(text, "https://antigravity.google"), "c copy") {
		t.Fatalf("expected the first link on c:\n%s", text)
	}
	setup.Publish(verified)
	if w.consoleFirstUseInput(ParseKey([]byte("c"))) || c.firstUse.ctx != nil {
		t.Fatal("copied a command before it was painted")
	}
}

func TestConsoleFirstUseMountReady(t *testing.T) {
	w, dir := firstUseShell(t)
	consoleFirstUseInstall(t, dir, "codex", "agy")
	w.refreshV2Marshal(t.Context(), v2ProbeInput{Root: w.providerRoot()})
	now := time.Now()
	snap := providerSnapshot{Loaded: true, At: now}
	for _, name := range v2ProviderOrder {
		snap.Providers = append(snap.Providers, store.ProviderStatus{Provider: name, VerifiedAt: now})
	}
	w.prov.mu.Lock()
	w.prov.snap = snap
	w.prov.mu.Unlock()
	rows := vm.ProjectFirstUse(w.boardV2().Limits, nil).Engines
	if len(rows) != len(v2ProviderOrder) {
		t.Fatalf("incomplete readiness rows: %v", rows)
	}
	for _, row := range rows {
		if row.State != vm.EngineReady {
			t.Fatalf("expected ready row: %v", row)
		}
	}
	consoleViewCommand(t, w, t.Context(), "/view console")
	for _, asking := range []bool{true, false} {
		w.boardSettings.chooseWorkMode = asking
		text := firstUseFrame(w)
		w.workers.wg.Wait()
		if w.consoleMount == nil || w.consoleMount.firstUse.checked || setup.Current() != nil || strings.Contains(text, "Engines on this machine") {
			t.Fatalf("ready card painted or checked PATH (asking=%t):\n%s", asking, text)
		}
	}
}

func TestConsoleFirstUseMountOccupied(t *testing.T) {
	w, _ := firstUseShell(t)
	b := w.boardV2()
	if _, show := w.firstUseSlot(b); !show {
		t.Fatal("expected an empty home with missing programs")
	}
	for name, occupy := range map[string]func(*vm.Board){
		"run":      func(b *vm.Board) { b.Top.Run = "run" },
		"planning": func(b *vm.Board) { b.Top.State = "PLANNING" },
		"result":   func(b *vm.Board) { b.LastRun = true },
		"pause":    func(b *vm.Board) { b.Paused = &vm.Paused{} },
		"approval": func(b *vm.Board) { b.Approvals = []vm.Approval{{}} },
		"prompt":   func(b *vm.Board) { b.NowLine.ChatPrompt = "Question" },
		"startup":  func(b *vm.Board) { b.NowLine.ChatStartup = "Starting" },
		"queued":   func(b *vm.Board) { b.NowLine.ChatQueued = true },
	} {
		occupied := b
		occupy(&occupied)
		if _, show := w.firstUseSlot(occupied); show {
			t.Errorf("setup overlaps %s", name)
		}
	}
}

func TestConsoleFirstUseMountKeys(t *testing.T) {
	w, dir := firstUseShell(t)
	c := enterFirstUse(t, w)
	f := c.firstUse
	statusPress(t, w, "c", "1")
	if w.composer.Text() != "c1" || f.ctx != nil {
		t.Fatal("TYPE triggered a card action")
	}
	statusPress(t, w, "\t", "S", "1")
	if !c.editor.Open || f.ctx != nil {
		t.Fatal("preset key escaped the editor")
	}
	statusPress(t, w, "\x1b")
	var copied []string
	webLinkCopy = func(_ *Workspace, text string) (bool, error) {
		copied = append(copied, text)
		return true, nil
	}
	statusPress(t, w, "c")
	w.workers.wg.Wait()
	if text := firstUseFrame(w); len(copied) != 1 || copied[0] != consoleFirstUseCodex || !strings.Contains(text, "Copied") {
		t.Fatalf("copy %q:\n%s", copied, text)
	}
	consoleFirstUseInstall(t, dir, "codex")
	w.v2m.mu.Lock()
	w.v2m.running = true
	w.v2m.mu.Unlock()
	statusPress(t, w, "1")
	w.workers.wg.Wait()
	if text := firstUseFrame(w); !strings.Contains(text, "Check failed. Try again.") || !strings.Contains(text, consoleFirstUseCodex) {
		t.Fatalf("busy check changed readiness:\n%s", text)
	}
	w.v2m.mu.Lock()
	w.v2m.running = false
	w.v2m.mu.Unlock()
	statusPress(t, w, "1")
	w.workers.wg.Wait()
	text := firstUseFrame(w)
	if strings.Contains(text, "$ ") || !strings.Contains(text, "Open the link to install.") || !strings.Contains(consoleFirstUseRow(text, "Codex"), "unknown") || !strings.Contains(text, "KEYS") {
		t.Fatalf("recheck without sign-in evidence:\n%s", text)
	}
	statusPress(t, w, "\t")
	if w.composer.Text() != "c1" {
		t.Fatal("lost parked draft")
	}
	statusPress(t, w, "\t", "c")
	w.workers.wg.Wait()
	if len(copied) != 2 || copied[1] != "https://antigravity.google" {
		t.Fatalf("copied %q", copied)
	}
	statusPress(t, w, "2")
	w.workers.wg.Wait()
	if len(copied) != 2 || !strings.Contains(w.GetUIState().LastOutput, "2 does nothing here") {
		t.Fatal("card took a key it does not show")
	}
}

func TestConsoleFirstUseMountPriority(t *testing.T) {
	w, _ := firstUseShell(t)
	c := enterFirstUse(t, w)
	statusPress(t, w, "\t")
	if !c.firstView.Focused {
		t.Fatal("Tab did not focus the card")
	}
	if w.consoleFirstUseInput(KeyEvent{Type: KeyRune, Rune: 'c', Burst: true}) ||
		w.consoleFirstUseInput(KeyEvent{Type: KeyRune, Rune: '1', Paste: "1"}) {
		t.Fatal("pasted text triggered an action")
	}
	// The inbox can change before the terminal repaints.
	dvInbox(w, "one.example")
	if w.consoleFirstUseInput(ParseKey([]byte("1"))) || c.firstUse.ctx != nil {
		t.Fatal("stale card took a decision key")
	}
	if text := firstUseFrame(w); !c.focused || strings.Contains(text, "Engines on this machine") {
		t.Fatalf("first use displaced the pending question:\n%s", text)
	}
}

func TestConsoleFirstUseMountWidths(t *testing.T) {
	w, _ := firstUseShell(t)
	enterFirstUse(t, w)
	statusPress(t, w, "\t")
	for _, size := range []struct {
		cols, rows int
		mode       ThemeMode
		unicode    bool
	}{
		{48, 30, ThemeNoColor, false}, {80, 24, ThemeDefault, true}, {120, 40, ThemeLight, true},
	} {
		w.theme = NewTheme(size.mode, size.unicode, false)
		lines, _, _ := w.frameLinesFull(size.cols, size.rows)
		text := consoleFirstUseText(lines)
		if len(lines) != size.rows || !strings.Contains(lines[size.rows-1], "KEYS") || strings.Count(text, "Engines on this machine") != 1 ||
			!strings.Contains(text, "OpenCode (worker only)") || !strings.Contains(text, consoleFirstUseCodex) || !strings.Contains(text, "Check again") {
			t.Fatalf("%dx%d:\n%s", size.cols, size.rows, text)
		}
		for _, line := range lines {
			if VisibleLen(line) != size.cols {
				t.Fatalf("expected %d cells: %q", size.cols, line)
			}
		}
	}
}

func TestConsoleFirstUseMountExit(t *testing.T) {
	w, _ := firstUseShell(t)
	c := enterFirstUse(t, w)
	f := c.firstUse
	statusPress(t, w, "\t", "1")
	w.workers.wg.Wait()
	if f.ctx == nil {
		t.Fatal("no recheck session")
	}
	w.boardSettings.chooseWorkMode = false
	w.marshalSaid.Store(&marshalSaid{text: "A previous reply", at: time.Now()})
	if text := firstUseFrame(w); f.ctx != nil || strings.Contains(text, "Engines on this machine") {
		t.Fatalf("card outlived first use:\n%s", text)
	}
	for _, key := range []string{"1", "c"} {
		statusPress(t, w, key)
		if !strings.Contains(w.GetUIState().LastOutput, key+" does nothing here") || f.ctx != nil {
			t.Fatalf("lost bare Home %s", key)
		}
	}
	w.marshalSaid.Store(nil)
	w.v2m.mu.Lock()
	w.v2m.probe.TelemetryOn, w.v2m.probe.Told = true, false
	w.v2m.mu.Unlock()
	consoleViewCommand(t, w, t.Context(), "/view board")
	c = enterFirstUse(t, w)
	if c.firstUse == f {
		t.Fatal("reconnected to old card")
	}
	statusPress(t, w, "\t", "1")
	w.workers.wg.Wait()
	f = c.firstUse
	if f.ctx == nil || !strings.Contains(firstUseFrame(w), "Check complete") {
		t.Fatal("reconnected usage card could not recheck")
	}
	consoleViewCommand(t, w, context.WithValue(t.Context(), settingsActorKey{}, "visitor"), "/view console")
	if f.ctx != nil || w.palette.consoleStatus.firstUse == f {
		t.Fatal("replacement kept the session")
	}
	firstUseFrame(w)
	statusPress(t, w, "\t", "1")
	w.workers.wg.Wait()
	f = w.consoleMount.firstUse
	if f.ctx == nil {
		t.Fatal("replacement did not start its own check")
	}
	consoleViewCommand(t, w, t.Context(), "/view classic")
	if f.ctx != nil || w.consoleMount != nil || !w.boardClassic {
		t.Fatal("classic retained first use")
	}
}
