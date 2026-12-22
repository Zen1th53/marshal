package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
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

// Work of this very window would end with it, so neither q nor Ctrl+C leaves.
func TestWindowThatOwnsRunningWorkStays(t *testing.T) {
	w := quitTestWorkspace(t)
	addQuitTestWorker(w)
	ctx := t.Context()
	w.handleTerminalKey(ctx, runeKey('q'))
	kind, hold := w.quitAsking()
	if s := quitAskStatus(kind, hold); kind != quitAskStop || !strings.Contains(s, leaveAfterWork) {
		t.Fatalf("question %v %q", kind, s)
	}
	if w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter}) || !w.workRunning() {
		t.Fatal("Enter ended running work")
	}
	if w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlC}) || w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlC}) {
		t.Fatal("Ctrl+C twice ended running work")
	}
	if got := quitOutput(w); got != leaveAfterWork {
		t.Fatalf("Ctrl+C twice answers %q", got)
	}
}

// A provider session the owner opened is no work, but it ends with the window.
func TestQuitNamesAnOpenProviderSessionNotWork(t *testing.T) {
	w := quitTestWorkspace(t)
	w.tmuxMu.Lock()
	w.tmuxActiveWins["opencode"] = &activeTmuxAgent{id: "opencode", role: "worker", label: "OpenCode", provider: "opencode", launchOrigin: nativeLaunchOperator, paneID: "%9"}
	w.tmuxMu.Unlock()
	w.handleTerminalKey(t.Context(), runeKey('q'))
	kind, hold := w.quitAsking()
	if s := quitAskStatus(kind, hold); w.workRunning() || kind != quitAskStop || !strings.Contains(s, "Your OpenCode session is still open") {
		t.Fatalf("question %v %q", kind, s)
	}
}

// presenceHost is a host whose work goes on whatever this window does.
type presenceHost struct {
	attachedHost
	seen []control.SessionOperation
}

func (h *presenceHost) Snapshot(_ context.Context, q control.Query) (control.Snapshot, error) {
	return control.Snapshot{MarshalExecution: control.MarshalExecutionState{Running: true}}, nil
}

func (h *presenceHost) SessionOperation(_ context.Context, c control.SessionCommand) (control.SessionReply, error) {
	if err := c.Validate(); err != nil {
		return control.SessionReply{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seen = append(h.seen, c.Operation)
	return control.SessionReply{Lease: &control.ClientLease{RenewBefore: time.Now().Add(time.Minute)}}, nil
}

func (h *presenceHost) presence() (joined, left control.Ref, stops int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, op := range h.seen {
		switch op := op.(type) {
		case control.ClientJoined:
			joined = op.Client
		case control.ClientLeft:
			left = op.Client
		}
	}
	return joined, left, len(h.submitted)
}

// A window attached to a host says that it is there and that it left, shows a
// work mode chosen elsewhere, and stops nothing when it goes.
func TestAttachedWindowLeavesTheWorkRunning(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-leave", false)
	w.homeBoard = true
	w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	w.refreshBoardSettings(t.Context())
	host := &presenceHost{attachedHost: attachedHost{hub: control.NewHub("epoch", 16)}}
	w.AttachExecutionClient(host)
	chatWaitFor(t, "the window to join", func() bool { joined, _, _ := host.presence(); return joined != "" })

	record, err := rt.Store().GetMarshalSettings(t.Context(), rt.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	record.Value.WorkMode = marshal.WorkModeManual
	if _, _, err := rt.Store().CommitMarshalSettings(t.Context(), rt.ProjectID(), record.Value, record.Revision, "owner"); err != nil {
		t.Fatal(err)
	}
	chatWaitFor(t, "the mode chosen elsewhere", func() bool { return w.boardV2().Top.WorkMode == "manual" })

	w.requestQuit(t.Context())
	kind, hold := w.quitAsking()
	if s := quitAskStatus(kind, hold); kind != quitAskLeave || !strings.Contains(s, "Work keeps running.") {
		t.Fatalf("question %v %q", kind, s)
	}
	if !answerQuitAfterSettle(t, w) {
		t.Fatal("Enter did not leave")
	}
	w.Close()
	if joined, left, stops := host.presence(); left != joined || stops != 0 {
		t.Fatalf("joined as %q, left as %q, %d commands sent", joined, left, stops)
	}
}

// The host's Web Board is told at once when a terminal chose the work mode.
func TestHostFollowsAWorkModeChosenInATerminal(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-mode", false)
	withChatHost(t, w)
	w.refreshBoardSettings(t.Context())
	started := make(chan struct{})
	w.workModeHold.pending = append(w.workModeHold.pending, func() { close(started) })
	record, err := rt.Store().GetMarshalSettings(t.Context(), rt.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	record.Value.WorkMode = marshal.WorkModeManual
	if _, _, err := rt.Store().CommitMarshalSettings(t.Context(), rt.ProjectID(), record.Value, record.Revision, "owner"); err != nil {
		t.Fatal(err)
	}
	before := w.boardRevision.Load()
	w.refreshBoardSettings(t.Context())
	if w.boardRevision.Load() == before || w.boardV2().Top.WorkMode != "manual" {
		t.Fatal("the Board's frame is not renewed")
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the chat that waited for the choice did not start")
	}
}

func answerQuitAfterSettle(t *testing.T, w *Workspace) bool {
	t.Helper()
	if kind, _ := w.quitAsking(); kind == quitAskNone || w.commandExitRequested() {
		t.Fatal("expected a pending quit question")
	}
	return w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEnter, At: w.quitArm.at.Add(keySettle + confirmPause)})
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
