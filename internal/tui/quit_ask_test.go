package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func quitTestWorkspace(t *testing.T) *Workspace {
	t.Helper()
	t.Setenv("TMUX", "")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "")
	w := NewWorkspace(nil, "demo", "session")
	w.homeBoard = true
	w.theme = NewTheme(ThemeNoColor, true, false)
	w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
	w.screen = NewScreen(w.terminal)
	return w
}

func addQuitTestWorker(w *Workspace) {
	w.tmuxMu.Lock()
	w.tmuxActiveWins["task-a"] = &activeTmuxAgent{id: "task-a", role: "task", paneID: "%8", window: "marshal-task-a"}
	w.tmuxMu.Unlock()
}

// quitFakeTmux is a tmux that lists clients (most recent last in its own
// order) and logs every command.
func quitFakeTmux(t *testing.T, w *Workspace, clients string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "argv.log")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\ncase \"$1\" in\n  list-clients) printf '" + clients + "';;\n  display-message) [ \"$5\" = '#{session_id}' ] && printf '$1\\n';;\nesac\nexit 0\n"
	path := filepath.Join(dir, "tmux")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX", "/tmp/tmux-quit-test/default,1,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")
	tmux.SetBinaryPath(path)
	t.Cleanup(tmux.ResetBinaryPath)
	w.tmuxPath = path
	w.tmuxSession = "marshal-quit-test"
	return log
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	data, _ := os.ReadFile(path)
	return string(data)
}

// With nothing running, q still asks before leaving.
func TestQuitConfirmsWhenNothingRuns(t *testing.T) {
	w := quitTestWorkspace(t)
	if w.handleTerminalKey(t.Context(), runeKey('q')) || !w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEnter}) {
		t.Fatal("q did not ask before leaving the idle Board")
	}
}

// Outside tmux nothing keeps running once Marshal ends, so q while work
// runs offers to leave after work finishes.
func TestQuitAsksWhileWorkRunsOutsideTmux(t *testing.T) {
	w := quitTestWorkspace(t)
	addQuitTestWorker(w)
	ctx := context.Background()
	if w.handleTerminalKey(ctx, runeKey('q')) {
		t.Fatal("q quit while a worker runs")
	}
	kind, hold := w.quitAsking()
	if kind != quitAskStop || !hold.working {
		t.Fatalf("quit question %v %+v, want stop with work running", kind, hold)
	}
	if s := quitAskStatus(kind, hold); !strings.Contains(s, leaveAfterWork) || strings.Contains(s, "detach") {
		t.Fatalf("outside tmux the question offers %q", s)
	}
	if w.handleTerminalKey(ctx, KeyEvent{Type: KeyEsc}) {
		t.Fatal("Esc on the quit question quit")
	}
	if got := quitOutput(w); !strings.Contains(got, "Nothing was stopped") {
		t.Fatalf("Esc answer %q", got)
	}
	if kind, _ := w.quitAsking(); kind != quitAskNone {
		t.Fatal("Esc left the quit question open")
	}
	w.handleTerminalKey(ctx, runeKey('q'))
	if w.handleTerminalKey(ctx, runeKey('s')) {
		t.Fatal("s alone stopped everything; it only asks again")
	}
	if w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter}) || !w.workRunning() {
		t.Fatal("the former quit shortcut interrupted work")
	}
}

// In tmux, q while work runs asks; Enter (the default) detaches only the
// terminal that pressed it, the most recent client, and stops nothing.
func TestQuitDetachIsTheDefaultInTmux(t *testing.T) {
	for _, key := range []KeyEvent{{Type: KeyEnter}, runeKey('d')} {
		w := quitTestWorkspace(t)
		log := quitFakeTmux(t, w, `100\t/dev/ttys001\n`)
		addQuitTestWorker(w)
		ctx := context.Background()
		if w.handleTerminalKey(ctx, runeKey('q')) {
			t.Fatal("q quit while a worker runs")
		}
		kind, hold := w.quitAsking()
		if kind != quitAskDetach {
			t.Fatalf("quit question %v, want detach", kind)
		}
		if s := quitAskStatus(kind, hold); !strings.Contains(s, "⏎ or d detaches") {
			t.Fatalf("question %q", s)
		}
		if w.handleTerminalKey(ctx, key) {
			t.Fatalf("%v on the quit question quit", key)
		}
		got := readLog(t, log)
		if !strings.Contains(got, "detach-client -t /dev/ttys001") || strings.Contains(got, "kill-") {
			t.Fatalf("tmux calls:\n%s", got)
		}
		// The detach is said once in Activity; the footer the next
		// terminal finds on return holds no stale "Detached" line.
		if !strings.Contains(quitOutput(w), quitDetachedNote) {
			t.Fatalf("after detach Activity %q", quitOutput(w))
		}
		if a := quitAnswer(w); strings.Contains(a, "etach") {
			t.Fatalf("after detach the footer says %q", a)
		}
		if w.commandExitRequested() {
			t.Fatal("detach asked the workspace to exit")
		}
	}
}

// Leaving with q and Enter while the Marshal chat is open gives the keys back
// to the chat, after the detach: q is a Board key, so the keys were on the
// Board, and the next `marshal` used to find them there with the chat on
// screen. With another terminal still attached the shared focus stays put.
func TestQuitDetachReturnsKeysToTheOpenChat(t *testing.T) {
	for _, tc := range []struct {
		name    string
		clients string
		chat    bool
		want    bool
	}{
		{"chat open, last terminal", `100\t/dev/ttys001\n`, true, true},
		{"chat open, another terminal stays", `100\t/dev/ttys001\n300\t/dev/ttys002\n`, true, false},
		{"no chat", `100\t/dev/ttys001\n`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := quitTestWorkspace(t)
			log := quitFakeTmux(t, w, tc.clients)
			addQuitTestWorker(w)
			if tc.chat {
				openQuietChat(w, "codex")
				w.tmuxMu.Lock()
				w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", provider: "codex", paneID: "%7", state: "working"}
				w.tmuxMu.Unlock()
				w.dock.mu.Lock()
				w.dock.pane, w.dock.board = "%7", "%1"
				w.dock.mu.Unlock()
			}
			ctx := context.Background()
			w.handleTerminalKey(ctx, runeKey('q'))
			if kind, _ := w.quitAsking(); kind != quitAskDetach {
				t.Fatalf("quit question %v, want detach", kind)
			}
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter})
			got := readLog(t, log)
			detach := strings.Index(got, "detach-client -t ")
			focus := strings.Index(got, "select-pane -t %7")
			if detach < 0 {
				t.Fatalf("no detach:\n%s", got)
			}
			if tc.want && focus < detach {
				t.Fatalf("the keys were not returned to the chat after the detach:\n%s", got)
			}
			if !tc.want && strings.Contains(got, "select-pane") {
				t.Fatalf("the focus moved:\n%s", got)
			}
		})
	}
}

func answerQuitAfterSettle(t *testing.T, w *Workspace) bool {
	t.Helper()
	if kind, _ := w.quitAsking(); kind == quitAskNone || w.commandExitRequested() {
		t.Fatal("expected a pending quit question")
	}
	return w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEnter, At: w.quitArm.at.Add(keySettle + confirmPause)})
}

// A second terminal on the same session is reason enough to ask, even with
// nothing running: before, q there ended the session under the first
// terminal too. Detach leaves the other terminal attached.
func TestQuitAsksWithAnotherTerminal(t *testing.T) {
	w := quitTestWorkspace(t)
	log := quitFakeTmux(t, w, `100\t/dev/ttys001\n300\t/dev/ttys002\n`)
	ctx := context.Background()
	if w.handleTerminalKey(ctx, runeKey('q')) {
		t.Fatal("q quit with another terminal attached")
	}
	kind, hold := w.quitAsking()
	if kind != quitAskDetach || hold.working || hold.others != 1 {
		t.Fatalf("quit question %v %+v, want detach for one other terminal", kind, hold)
	}
	if s := quitAskStatus(kind, hold); !strings.Contains(s, "⏎ or d detaches") || !strings.Contains(s, "closes the Board in the other terminal too") {
		t.Fatalf("question %q", s)
	}
	if answerQuitAfterSettle(t, w) {
		t.Fatal("detach exited the workspace")
	}
	got := readLog(t, log)
	if !strings.Contains(got, "detach-client -t /dev/ttys002") || strings.Contains(got, "detach-client -t /dev/ttys001") {
		t.Fatalf("detached the wrong terminal:\n%s", got)
	}
}

// Ctrl+C closes the quit question without quitting.
func TestQuitQuestionCtrlCStays(t *testing.T) {
	w := quitTestWorkspace(t)
	addQuitTestWorker(w)
	ctx := context.Background()
	w.handleTerminalKey(ctx, runeKey('q'))
	if w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlC}) {
		t.Fatal("Ctrl+C on the quit question quit")
	}
	if kind, _ := w.quitAsking(); kind != quitAskNone {
		t.Fatal("Ctrl+C left the quit question open")
	}
}

func quitAnswer(w *Workspace) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.answer
}

func quitOutput(w *Workspace) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.state.LastOutput
}

// A mouse report is not an answer: the quit question stays open.
func TestQuitQuestionIgnoresMouse(t *testing.T) {
	w := quitTestWorkspace(t)
	addQuitTestWorker(w)
	ctx := context.Background()
	w.handleTerminalKey(ctx, runeKey('q'))
	if w.handleTerminalKey(ctx, KeyEvent{Type: KeyMouse}) {
		t.Fatal("a mouse report quit")
	}
	if kind, _ := w.quitAsking(); kind == quitAskNone {
		t.Fatal("a mouse report closed the quit question")
	}
}

// A provider session the owner opened (F9 OpenCode) is not work: q asks,
// since quitting closes it, but names it instead of "Work is still
// running", which the owner read with 0 workers on the Board.
func TestQuitNamesAnOpenProviderSessionNotWork(t *testing.T) {
	w := quitTestWorkspace(t)
	w.tmuxMu.Lock()
	w.tmuxActiveWins["opencode"] = &activeTmuxAgent{id: "opencode", role: "worker", label: "OpenCode", provider: "opencode", launchOrigin: nativeLaunchOperator, paneID: "%9"}
	w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", paneID: "%1"}
	w.tmuxMu.Unlock()
	if w.workRunning() {
		t.Fatal("an open provider session and the chat count as work running")
	}
	if w.handleTerminalKey(context.Background(), runeKey('q')) {
		t.Fatal("q quit at once with an open provider session")
	}
	kind, hold := w.quitAsking()
	s := quitAskStatus(kind, hold)
	if strings.Contains(s, "Work is still running") || !strings.Contains(s, "Your OpenCode session is still open.") {
		t.Fatalf("quit question %q", s)
	}
}

// A run that only waits, its task queued with no worker on it, is not work
// running, but it is open: q asks before it ends the run's Marshal chat, and
// says the run waits instead of "Work is still running". A single q used to
// end a Manual session whose task waited for review.
func TestQuitAsksWhenTheRunOnlyWaits(t *testing.T) {
	w := quitTestWorkspace(t)
	w.mu.Lock()
	w.state.Marshal = &MarshalPanel{RunID: "run-1", State: marshal.Approved, Tasks: []MarshalTaskRow{{ID: "order-1", State: marshal.Queued}}}
	w.mu.Unlock()
	if w.workRunning() {
		t.Fatal("a queued task with no worker counts as work running")
	}
	if w.handleTerminalKey(context.Background(), runeKey('q')) {
		t.Fatal("q quit at once while a run is open")
	}
	kind, hold := w.quitAsking()
	if s := quitAskStatus(kind, hold); !hold.openRun || strings.Contains(s, "Work is still running") || !strings.Contains(s, "The run is open") {
		t.Fatalf("quit question %q %+v", s, hold)
	}
	w.closeQuitAsk()
	w.mu.Lock()
	w.state.Marshal.State = marshal.Closed
	w.mu.Unlock()
	if w.handleTerminalKey(t.Context(), runeKey('q')) || !w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEnter}) {
		t.Fatal("q did not ask before leaving the closed run")
	}
	w.mu.Lock()
	w.state.Marshal.State = marshal.Approved
	w.mu.Unlock()
	w.mu.Lock()
	w.state.Marshal.Tasks[0].State = marshal.Dispatched
	w.mu.Unlock()
	if !w.workRunning() {
		t.Fatal("a task a worker holds is not work running")
	}
}

func TestReleaseQuitDialogOwnsNativeChatKeys(t *testing.T) {
	w := quitTestWorkspace(t)
	tr := &typedChatTransport{}
	w.chat.tr = tr
	w.chat.view.SetFocused(true)
	ctx := t.Context()
	w.requestQuit(ctx)
	if !w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter}) {
		t.Error("Enter did not quit")
	}
	if tr.count() != 0 || w.chat.view.Text() != "" {
		t.Error("quit input reached the chat")
	}
}

func TestReleaseQuitDialogCapturesTmuxKeys(t *testing.T) {
	w := quitTestWorkspace(t)
	addQuitTestWorker(w)
	log := quitFakeTmux(t, w, "")
	w.tmuxMarshalPaneID = "%3"
	w.requestQuit(t.Context())
	argv := readLog(t, log)
	for _, want := range []string{
		"d send-keys -t %3 d", "Enter send-keys -t %3 Enter",
		"Any send-keys -t %3 Escape", "@marshal_modal_key_table",
	} {
		if !strings.Contains(argv, want) {
			t.Errorf("quit dialog routed no %q to the Board:\n%s", want, argv)
		}
	}
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEsc})
	if got := readLog(t, log); !strings.Contains(got, "set-option -u -t $1 @marshal_modal_key_table") {
		t.Fatalf("cancelling did not restore tmux input:\n%s", got)
	}
}
