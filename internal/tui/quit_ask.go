package tui

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// Quitting ends the tmux session MARSHAL made (endOwnedSession): every
// worker, the Marshal chat and every other terminal attached to it. While
// work runs, q asks first and offers detaching this terminal instead, which
// leaves everything running. With nothing running, detach is not offered:
// q asks once (naming what is open, a run, the chat, a provider session or
// another terminal, which quitting closes) and a deliberate Enter quits. s there only asks
// again: Enter, pressed on its own a moment later, stops everything
// (board_typing.go), so a typed word holding "qs" stops nothing. With no
// open run, nothing open and no other terminal, q read from the terminal
// still asks (quitAskQuit): only Enter, pressed on its own a moment later,
// quits, so a sentence whose q came slowly ("q", a pause, "ani natija?")
// never quits. A q Marshal makes itself (a click) quits at once then.

// quitAskKind is what the open quit question offers.
type quitAskKind int32

const (
	quitAskNone quitAskKind = iota
	// quitAskDetach offers detach (the default) or stop everything.
	quitAskDetach
	// quitAskStop is outside tmux, where nothing can keep running once
	// this process ends: stop everything, or stay.
	quitAskStop
	// quitAskStopSure is s pressed on the question: Enter stops
	// everything, any other key stays.
	quitAskStopSure
	// quitAskQuit is q read from the terminal with nothing open: Enter a
	// moment later quits, any other key stays.
	quitAskQuit
)

// quitDetachedNote is the Activity line a detach leaves.
const quitDetachedNote = "A terminal detached; Marshal and its work kept running."

// quitHold is why q asks before quitting: work that is running, the
// provider sessions the owner opened themselves (F7-F9, F12), and the other
// terminals attached to this session.
type quitHold struct {
	working  bool
	openRun  bool
	sessions []string
	others   int
	// chat is a Marshal chat that is open: quitting ends it.
	chat bool
}

func (h quitHold) any() bool {
	return h.working || h.openRun || len(h.sessions) > 0 || h.others > 0 || h.chat
}

// stillHereAfterStop answers any key but Enter on the stop-everything
// question: nothing was stopped, and which keys stop.
const stillHereAfterStop = "Still here. Nothing was stopped. To stop everything: q, s, wait a moment, then Enter."

// stopEverythingAsk is the question s (on the quit question) and /quit ask.
// Like every question here its keys come before the detail, so a narrow pane
// that cuts the line still shows the key that answers it.
const stopEverythingAsk = "Stop everything? Wait a moment, then ⏎ stops everything · any other key stays. The Marshal, its chat, every worker and the Web Board end."

// quitAskStatus is the footer line of the open quit question. It says work
// is running only when some is: an open provider session the owner started
// is named as that, not as work. The keys come first: the line is cut at the
// pane's edge wherever it does not wrap.
func quitAskStatus(kind quitAskKind, h quitHold) string {
	what, keeps := "Work is still running.", "planner, workers and MCP keep running"
	switch {
	case h.working:
	case h.openRun:
		what, keeps = "The run is open and waits for your next step.", "the run and its chat stay"
	case len(h.sessions) > 0:
		what, keeps = "Your "+joinAnd(h.sessions)+" "+pickWord(len(h.sessions), "session is", "sessions are")+" still open.", "everything stays open"
	case h.others > 0:
		what, keeps = "Another terminal shows this Marshal.", "everything keeps running"
	default:
		what, keeps = "The Marshal chat is open.", "it stays open"
	}
	switch kind {
	case quitAskQuit:
		note := "Nothing is running. Marshal stops and nothing is left running."
		if h.any() {
			note = "Nothing is running. " + strings.TrimSuffix(what, ".") + "; quitting closes it. Marshal stops and nothing is left running."
		}
		return "Quit Marshal? Wait a moment, then ⏎ quits · any other key stays. " + note
	case quitAskStopSure:
		return stopEverythingAsk
	case quitAskStop:
		return "s: stop everything · Esc: stay. " + what + " Quitting stops it."
	}
	stop := "s: stop everything"
	if h.others > 0 {
		stop += " (closes the other terminal too)"
	}
	return "⏎ or d: detach (" + keeps + ") · " + stop + " · Esc: stay. " + what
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

// requestQuit is q: it quits at once when nothing would be lost, and opens
// the quit question otherwise.
func (w *Workspace) requestQuit(ctx context.Context) { w.askQuit(ctx, keyArm{}) }

// requestQuitKey is q read from the terminal (or handed back after
// keySettle): with nothing open it still asks, and a deliberate Enter quits.
// A key Marshal made itself quits as requestQuit does.
func (w *Workspace) requestQuitKey(ctx context.Context, event KeyEvent) {
	if event.At.IsZero() {
		w.requestQuit(ctx)
		return
	}
	// The question shows once the key settled; the Enter counts from then.
	w.askQuit(ctx, keyArm{armed: true, at: event.At.Add(keySettle), keys: w.typing.keys})
}

// askQuit opens the quit question, or quits at once when nothing would be
// lost and arm is unset.
func (w *Workspace) askQuit(ctx context.Context, arm keyArm) {
	h := quitHold{working: w.workRunning(), openRun: w.runOpen(), sessions: w.openProviderSessions(), others: w.otherClients(ctx), chat: w.v2LiveChat().Live}
	if !h.working {
		// Nothing runs: detach is not offered; one confirmation quits.
		if !h.any() && !arm.armed {
			w.requestExit()
			return
		}
		if !arm.armed {
			arm = keyArm{armed: true, at: time.Now(), keys: w.typing.keys}
		}
		w.openQuitAsk(ctx, quitAskQuit, h, arm)
		return
	}
	kind := quitAskDetach
	if !w.isTmuxActive() {
		kind = quitAskStop
	}
	w.openQuitAsk(ctx, kind, h, arm)
}

func (w *Workspace) openQuitAsk(ctx context.Context, kind quitAskKind, hold quitHold, arm keyArm) {
	var table, session string
	if w.isTmuxActive() {
		w.tmuxMu.Lock()
		pane := w.tmuxMarshalPaneID
		w.tmuxMu.Unlock()
		if isPaneID(pane) {
			bound, cancel := context.WithTimeout(ctx, dockWait)
			defer cancel()
			id, err := tmux.RunCommand(bound, "display-message", "-p", "-t", pane, "#{session_id}")
			session = strings.TrimSpace(string(id))
			if err == nil && strings.HasPrefix(session, "$") {
				table = workspaceKeyTable(w.providerRoot()) + "-quit"
				err = tmux.CapturePaneKeys(bound, session, pane, table, "s", "d", "Enter", "Escape", "C-c")
				if err != nil {
					_ = tmux.ReleasePaneKeys(bound, session, table)
					table = ""
				}
			}
			if err != nil {
				w.logTUIError("route quit dialog keys", err)
			}
			_ = tmux.SelectPane(bound, pane)
		}
	}
	w.mu.Lock()
	w.quitAsk, w.quitAskHold, w.quitArm = kind, hold, arm
	w.quitKeyTable, w.quitKeySession = table, session
	w.mu.Unlock()
}

// quitAsking is the open quit question, quitAskNone for none.
func (w *Workspace) quitAsking() (quitAskKind, quitHold) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.quitAsk, w.quitAskHold
}

func (w *Workspace) closeQuitAsk() {
	w.mu.Lock()
	table, session := w.quitKeyTable, w.quitKeySession
	w.quitAsk, w.quitAskHold = quitAskNone, quitHold{}
	w.quitKeyTable, w.quitKeySession = "", ""
	w.mu.Unlock()
	if table != "" {
		ctx, cancel := context.WithTimeout(context.Background(), dockWait)
		defer cancel()
		if err := tmux.ReleasePaneKeys(ctx, session, table); err != nil {
			w.logTUIError("restore tmux keys after quit dialog", err)
		}
	}
}

// handleQuitAskKey answers the open quit question with event: Enter or d
// detaches (where tmux can), s stops everything, any other key stays. It
// reports whether the question took the key and whether the workspace
// exits.
func (w *Workspace) handleQuitAskKey(ctx context.Context, event KeyEvent) (took, exit bool) {
	kind, hold := w.quitAsking()
	if kind == quitAskNone {
		return false, false
	}
	if event.Type == KeyMouse || event.Type == KeyUnknown {
		// A pointer move or a report the terminal sent on its own is not
		// an answer; the question stays.
		return true, false
	}
	if (kind == quitAskDetach || kind == quitAskStop) && isRune(event, 's') {
		w.mu.Lock()
		w.quitAsk, w.quitArm = quitAskStopSure, w.armKey(event)
		w.mu.Unlock()
		return true, false
	}
	w.closeQuitAsk()
	if event.Type == KeyCtrlC {
		w.setOutput("Still here. Nothing was stopped.", false)
		return true, false
	}
	switch {
	case kind == quitAskStopSure:
		// Only a deliberate Enter, the next key a moment after s, stops.
		w.mu.RLock()
		arm := w.quitArm
		w.mu.RUnlock()
		if w.deliberateConfirm(arm, event) {
			w.requestExit()
			return true, true
		}
		if event.Type == KeyEnter {
			w.setOutput("Still here: that Enter came right after s, so nothing was stopped. To stop everything press q, s, wait a moment, then Enter.", false)
			return true, false
		}
		// Another key (a second s, say) keeps everything: say which keys
		// would have stopped, for an owner who could not read them.
		w.setOutput(stillHereAfterStop, false)
		return true, false
	case kind == quitAskQuit:
		w.mu.RLock()
		arm := w.quitArm
		w.mu.RUnlock()
		if w.deliberateConfirm(arm, event) {
			w.requestExit()
			return true, true
		}
		if w.tooSoonEnter(arm, event) {
			w.setOutput(tooSoonNote("Marshal did not quit", "Press q, then Enter a moment later."), false)
			return true, false
		}
	case kind == quitAskDetach && (event.Type == KeyEnter || isRune(event, 'd')):
		if err := w.detachThisClient(ctx); err != nil {
			w.setOutput("Could not detach: "+err.Error()+". Nothing was stopped; tmux's own detach key (Ctrl+B then d) also works.", true)
			return true, false
		}
		// The terminal that detached prints that Marshal keeps running;
		// the Board says it once in Activity, never in the footer, which
		// the next terminal to attach would find stale.
		w.RecordActivity(quitDetachedNote)
		w.keysBackToChat(ctx, hold)
		return true, false
	}
	w.setOutput("Still here. Nothing was stopped.", false)
	return true, false
}

// keysBackToChat gives the keys back to the open Marshal chat once the last
// terminal has detached. q is a Board key, so the owner had to bring the keys
// to the Board to leave; left there, the next `marshal` showed the chat but
// sent what was typed to the Board, which drops it. With another terminal
// still attached nothing moves: the focus is shared, and it is in use.
func (w *Workspace) keysBackToChat(ctx context.Context, hold quitHold) {
	if !hold.chat || hold.others > 0 {
		return
	}
	if w.nativeChatShown() {
		w.focusNativeChat(true)
		return
	}
	if pane := w.dockedChat(); pane != "" {
		_ = tmux.SelectPane(ctx, pane)
	}
}

// workRunning reports whether quitting would stop work in progress: a
// command or Marshal step running here, a worker open, or a task a worker
// holds. A run that only waits (approved, with its tasks queued and no
// worker on them) is not work running, and neither is the Marshal chat or a
// provider session the owner opened (openProviderSessions). It reads only
// in-memory state.
func (w *Workspace) workRunning() bool {
	if w.commandBusy.Load() || w.marshalStepRunning() {
		return true
	}
	w.tmuxMu.Lock()
	for _, a := range w.tmuxActiveWins {
		if a != nil && a.role != "marshal-chat" && !a.operatorSession() {
			w.tmuxMu.Unlock()
			return true
		}
	}
	w.tmuxMu.Unlock()
	if p := w.marshalPanel(); p != nil && !p.Stopped {
		for _, task := range p.Tasks {
			if task.State == marshal.Dispatched {
				return true
			}
		}
	}
	return false
}

// runOpen reports whether a run is open: it exists and is not closed. A run
// that waits for the owner (a hand-in to review, an accepted task to merge,
// a Manual run between orders) is not work running, but quitting at once
// would still end its Marshal chat in the middle of it, so q asks.
func (w *Workspace) runOpen() bool {
	p := w.marshalPanel()
	return p != nil && p.RunID != "" && p.State != "" && p.State != marshal.Closed
}

// operatorSession reports whether a is a provider's own interface the owner
// opened (F7-F9, F12), not a worker on a task.
func (a *activeTmuxAgent) operatorSession() bool {
	return a.role == "worker" && a.taskID == "" && a.launchOrigin == nativeLaunchOperator
}

// openProviderSessions names the provider sessions the owner opened that
// are still open, in a stable order.
func (w *Workspace) openProviderSessions() []string {
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	var names []string
	for _, a := range w.tmuxActiveWins {
		if a == nil || !a.operatorSession() {
			continue
		}
		name := strings.TrimSpace(a.label)
		if name == "" {
			name = a.provider
		}
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// tmuxClients is this session's attached terminals, most recently used
// first.
func (w *Workspace) tmuxClients(ctx context.Context) ([]string, error) {
	w.tmuxMu.Lock()
	session := w.tmuxSession
	w.tmuxMu.Unlock()
	if session == "" {
		return nil, nil
	}
	out, err := tmux.RunCommand(ctx, "list-clients", "-t", "="+session, "-F", "#{client_activity}\t#{client_name}")
	if err != nil {
		return nil, err
	}
	type client struct {
		at   int64
		name string
	}
	var cs []client
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		at, name, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || name == "" {
			continue
		}
		n, _ := strconv.ParseInt(at, 10, 64)
		cs = append(cs, client{n, name})
	}
	// Most recent first; a stable insertion sort keeps tmux's order on ties.
	for i := 1; i < len(cs); i++ {
		for j := i; j > 0 && cs[j].at > cs[j-1].at; j-- {
			cs[j], cs[j-1] = cs[j-1], cs[j]
		}
	}
	names := make([]string, len(cs))
	for i, c := range cs {
		names[i] = c.name
	}
	return names, nil
}

// otherClients is how many terminals besides this one show this session;
// 0 outside tmux or when tmux cannot say.
func (w *Workspace) otherClients(ctx context.Context) int {
	if !w.isTmuxActive() {
		return 0
	}
	cs, err := w.tmuxClients(ctx)
	if err != nil || len(cs) < 2 {
		return 0
	}
	return len(cs) - 1
}

// detachThisClient detaches the terminal that pressed the key, the most
// recently used client of this session, and leaves every other terminal,
// the Marshal and the workers running.
func (w *Workspace) detachThisClient(ctx context.Context) error {
	cs, err := w.tmuxClients(ctx)
	if err != nil {
		return err
	}
	if len(cs) == 0 {
		return errNoClient
	}
	_, err = tmux.RunCommand(ctx, "detach-client", "-t", cs[0])
	return err
}

type quitError string

func (e quitError) Error() string { return string(e) }

const errNoClient = quitError("no terminal is attached to this session")
