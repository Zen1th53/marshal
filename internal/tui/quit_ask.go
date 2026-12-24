package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// quitAskKind is what the open quit question offers.
type quitAskKind int32

const (
	quitAskNone quitAskKind = iota
	// quitAskLeave leaves a Marshal that lives in a host: nothing stops.
	quitAskLeave
	// quitAskStop refuses: the work runs in this window and would end with it.
	quitAskStop
	// quitAskQuit ends the Marshal of this window; nothing runs in it.
	quitAskQuit
)

// quitHold is what the quit question tells about: work that is running, the
// provider sessions the owner opened themselves (F7-F9, F12), and what the
// owner typed and did not send.
type quitHold struct {
	working bool
	// running names the Manual steps running now; empty when working has
	// another cause.
	running  []string
	openRun  bool
	sessions []string
	// chat is a Marshal chat that is open: quitting ends it.
	chat bool
	// unknown means that the host did not say whether work runs in it.
	unknown bool
	// draft is a message in the chat that was not sent.
	draft bool
	// others counts the other terminals that are open on this project.
	others int
	// command is a command of this window that has not finished.
	command bool
	// early is set once Enter came too soon after the question.
	early bool
}

const stillHereAfterStop = "Still here."
const leaveAfterWork = "This terminal owns running work. Use Stop or let it finish, then leave with q."
const stopEverythingAsk = "Leave this terminal? Press Enter a moment later, or Esc to stay."

// leaveAfterRunning is leaveAfterWork with the running steps named.
func leaveAfterRunning(running []string) string {
	if len(running) == 0 {
		return leaveAfterWork
	}
	return upperFirst(joinAnd(running)) + " " + pickWord(len(running), "is", "are") + " running here. Use Stop or let " + pickWord(len(running), "it", "them") + " finish, then leave with q."
}

// leaveRefusal says why this window cannot be left now, "" when it can.
func leaveRefusal(h quitHold) string {
	switch {
	case h.working:
		return leaveAfterRunning(h.running)
	case len(h.sessions) > 0:
		return "Your " + joinAnd(h.sessions) + " " + pickWord(len(h.sessions), "session is", "sessions are") + " still open and would end with this terminal. Close " + pickWord(len(h.sessions), "it", "them") + " first, then leave with q."
	}
	return ""
}

// quitAskStatus is the footer line of the open quit question. It says work
// is running only when some is, and that it goes on only when it does. The
// keys come first: the line is cut at the pane's edge wherever it does not
// wrap.
func quitAskStatus(kind quitAskKind, h quitHold) string {
	if kind == quitAskStop {
		return "Esc stays. " + stayWord + " " + leaveRefusal(h)
	}
	var note string
	switch {
	case kind == quitAskLeave && h.unknown:
		note = "Nothing is stopped. Marshal's host does not answer, so whether work is running is not known."
	case kind == quitAskLeave && len(h.running) > 0:
		note = upperFirst(joinAnd(h.running)) + " " + pickWord(len(h.running), "keeps", "keep") + " running. To stop work, stay and press Ctrl+X twice."
	case kind == quitAskLeave && h.working:
		note = "Work keeps running. To stop it, stay and press Ctrl+X twice."
	case h.openRun:
		note = "The run is open and waits for your next step."
	case kind == quitAskLeave:
		note = "Nothing is stopped."
	case h.chat:
		note = "Quitting closes the Marshal chat."
	default:
		note = "Nothing is running."
	}
	if h.others > 0 {
		note += fmt.Sprintf(" %d more %s open here.", h.others, pickWord(h.others, "terminal is", "terminals are"))
	}
	if h.command {
		note += " The command you started here may end unfinished."
	}
	if h.draft {
		// First: the line can be cut at its end.
		note = "The message you did not send is lost. " + note
	}
	if h.early {
		return "That Enter came too soon. Press it once more to leave · Esc stays. " + leaveWord + " " + stayWord + " " + note
	}
	return "Leave this terminal? " + leaveWord + " " + stayWord + " ⏎ leaves (ready in a moment) · Esc stays. " + note
}

func upperFirst(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func joinAnd(xs []string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

func pickWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// requestQuit opens the question for a key the Board generated itself.
func (w *Workspace) requestQuit(ctx context.Context) {
	w.askQuit(ctx, w.armKey(KeyEvent{}))
}

// requestQuitKey arms the question once a terminal key has settled.
func (w *Workspace) requestQuitKey(ctx context.Context, event KeyEvent) {
	if event.At.IsZero() {
		w.requestQuit(ctx)
		return
	}
	w.askQuit(ctx, keyArm{armed: true, at: event.At.Add(keySettle), keys: w.typing.keys})
}

func (w *Workspace) askQuit(ctx context.Context, arm keyArm) {
	kind, h := w.quitFacts(ctx)
	w.mu.Lock()
	w.quitAsk, w.quitAskHold, w.quitArm = kind, h, arm
	w.mu.Unlock()
}

// quitHostWait bounds the question to the host, so that one that hangs does
// not hold up the key.
const quitHostWait = 300 * time.Millisecond

// quitFacts reads what leaving this window means now.
func (w *Workspace) quitFacts(ctx context.Context) (quitAskKind, quitHold) {
	h := quitHold{openRun: w.runOpen(), chat: w.v2LiveChat().Live, draft: w.unsentText()}
	if w.guestWindow() {
		h.command = w.commandBusy.Load()
		h.working, h.running, h.unknown = w.workInHost(ctx)
		if others := w.otherTerminals.Load(); others != nil && !h.unknown {
			h.others = (*others)(ctx)
		}
		return quitAskLeave, h
	}
	h.working, h.running, h.sessions = w.quitWouldStopWork(), w.runningManualSteps(), w.openProviderSessions()
	if leaveRefusal(h) != "" {
		return quitAskStop, h
	}
	return quitAskQuit, h
}

// guestWindow reports a window whose Marshal lives in another process: it can
// go at any time and stops nothing.
func (w *Workspace) guestWindow() bool {
	return w.attachedWindow() || w.runtime != nil && !w.runtime.IsLifecycleOwner()
}

// workInHost asks the host whether work runs in it and names the Manual steps.
// The host answers for a run that it drives; an ordered step is in the project's
// records, which this window reads itself. No answer is not "no".
func (w *Workspace) workInHost(ctx context.Context) (working bool, running []string, unknown bool) {
	ctx, cancel := context.WithTimeout(ctx, quitHostWait)
	defer cancel()
	working, running = w.recordedWork(ctx)
	if w.executionClient == nil {
		return working, running, !working
	}
	snapshot, err := w.executionClient.Snapshot(ctx, control.MarshalExecution{ID: w.currentRunID()})
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		// The records say what was started, not that it still runs.
		return false, nil, true
	}
	return working || err == nil && snapshot.MarshalExecution.Running, running, false
}

// recordedWork reads the work that the newest run has under way.
func (w *Workspace) recordedWork(ctx context.Context) (working bool, running []string) {
	if w.runtime == nil || w.store == nil {
		return false, nil
	}
	id, record, err := w.store.LatestMarshalRun(ctx, w.runtime.ProjectID())
	if err != nil || record.Value.State == marshal.Closed {
		return false, nil
	}
	var open []marshal.ManualAttempt
	now := boardNow()
	for _, a := range w.manualAttempts(ctx, id) {
		if a.Finished.IsZero() && (a.Deadline.IsZero() || now.Before(a.Deadline)) {
			open = append(open, a)
		}
	}
	for _, t := range record.Value.Tasks {
		working = working || t.State == marshal.Dispatched
	}
	return working || len(open) > 0, manualStepNames(open, nil)
}

// quitAsking is the open quit question, quitAskNone for none.
func (w *Workspace) quitAsking() (quitAskKind, quitHold) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.quitAsk, w.quitAskHold
}

func (w *Workspace) closeQuitAsk() {
	w.mu.Lock()
	w.quitAsk, w.quitAskHold = quitAskNone, quitHold{}
	w.mu.Unlock()
}

// handleQuitAskKey handles the leave confirmation and reports whether the
// terminal loop should exit.
func (w *Workspace) handleQuitAskKey(ctx context.Context, event KeyEvent) (took, exit bool) {
	kind, hold := w.quitAsking()
	if kind == quitAskNone {
		return false, false
	}
	if hold.early && event.Type == KeyRune && event.Rune == 'q' {
		w.requestQuitKey(ctx, event) // asked again, not answered
		return true, false
	}
	if event.Type == KeyMouse || event.Type == KeyUnknown {
		// A pointer move or a report the terminal sent on its own is not
		// an answer; the question stays.
		return true, false
	}
	w.mu.RLock()
	arm := w.quitArm
	w.mu.RUnlock()
	if kind != quitAskStop && w.tooSoonEnter(arm, event) {
		// The question stays, and counts from this key: a held Enter does
		// not answer it.
		w.mu.Lock()
		w.quitAskHold.early = true
		w.quitArm = keyArm{armed: true, at: event.At, keys: w.typing.keys}
		w.mu.Unlock()
		w.setOutput(tooSoonNote("Marshal stayed open", "Press Enter once more to leave, or Esc to stay."), true)
		return true, false
	}
	w.closeQuitAsk()
	if event.Type == KeyCtrlC {
		w.setOutput(stillHereAfterStop, false)
		return true, false
	}
	if w.deliberateConfirm(arm, event) {
		// Work can have started while the question was open.
		if why := w.leaveRefused(); why != "" {
			w.setOutput(why, false)
			return true, false
		}
		w.requestExit()
		return true, true
	}
	w.setOutput("Still here. Nothing was stopped.", false)
	return true, false
}

// leaveRefused says why this window cannot be left now, "" when it can. Every
// key that leaves asks it. A window that is not the home of the work can
// always go.
func (w *Workspace) leaveRefused() string {
	if w.guestWindow() {
		return ""
	}
	return leaveRefusal(quitHold{working: w.quitWouldStopWork(), running: w.runningManualSteps(), sessions: w.openProviderSessions()})
}

func (w *Workspace) quitWouldStopWork() bool {
	if w.runtime != nil && !w.runtime.IsLifecycleOwner() {
		return false
	}
	w.mu.RLock()
	dispatching := len(w.governedDispatches) > 0
	w.mu.RUnlock()
	return dispatching || w.runPausable.Load() > 0 || w.workRunning() || w.manualStage.Load() != nil || len(w.startingManualBuilds(nil)) > 0 || len(w.runningManualSteps()) > 0
}

// workRunning reports whether quitting would stop work in progress: a
// command or Marshal step running here, a worker open, or a task a worker
// holds. A run that only waits (approved, with its tasks queued and no
// worker on them) is not work running, and neither is the Marshal chat or a
// provider session the owner opened (openProviderSessions). It reads only
// in-memory state.
func (w *Workspace) workRunning() bool {
	if w.runtime != nil && !w.runtime.IsLifecycleOwner() {
		return false
	}
	if w.commandBusy.Load() || w.marshalStepRunning() {
		return true
	}
	if w.workerShown() {
		return true
	}
	if p := w.marshalPanel(); p != nil && !p.Stopped {
		for _, task := range p.Tasks {
			if task.State == marshal.Dispatched {
				return true
			}
		}
	}
	return false
}

// runningManualSteps names the Manual steps this terminal runs now, as the
// quit question says them: "the review of order-1", "the build of order-2",
// "the final check".
func (w *Workspace) runningManualSteps() []string {
	if w.runtime != nil && !w.runtime.IsLifecycleOwner() {
		return nil
	}
	running := w.runningManualAttempts(context.Background())
	return manualStepNames(running, w.startingManualBuilds(running))
}

func manualStepNames(running []marshal.ManualAttempt, starting []*startingBuild) []string {
	var names []string
	add := func(name string) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, a := range running {
		stage, _, _ := strings.Cut(a.Stage, ".")
		switch {
		case a.TaskID != "" && (stage == "build" || stage == "review" || stage == "merge"):
			add("the " + stage + " of " + cleanBoard(a.TaskID))
		case stage == "check":
			add("the final check")
		case stage == "close":
			add("the delivery of the run")
		}
	}
	for _, b := range starting {
		add("the build of " + cleanBoard(b.task))
	}
	return names
}

// runOpen reports whether a run is open: it exists and is not closed. A run
// that waits for the owner (a hand-in to review, an accepted task to merge,
// a Manual run between orders) is not work running, but quitting
// would still end its Marshal chat in the middle of it, so q asks.
func (w *Workspace) runOpen() bool {
	p := w.marshalPanel()
	return p != nil && p.RunID != "" && p.State != "" && p.State != marshal.Closed
}
