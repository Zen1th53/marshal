package tui

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// Launch origin is supplied by the command or dispatch boundary, never inferred
// from the provider or whether a launch changes focus.
type nativeLaunchOrigin = app.NativeLaunchOrigin

const (
	nativeLaunchOperator  = app.NativeLaunchOperator
	nativeLaunchAutomated = app.NativeLaunchAutomated
)

// chatRunner runs a tmux command and returns its output, matching
// tmux.RunCommand. It is a seam so delivery can be unit-tested with a fake.
type chatRunner func(ctx context.Context, args ...string) ([]byte, error)

type activeTmuxAgent struct {
	hostOwned       bool
	launchOrigin    nativeLaunchOrigin
	canonicalTaskID string
	executionRunID  string
	id              string // e.g. "codex", "claude", "marshal-chat", "task-01"
	role            string // "worker", "marshal-chat", "task"
	provider        string
	taskID          string
	label           string
	window          string
	windowID        string
	paneID          string
	chatPrompt      chatWait
	chatStartup     chatStartupPhase
	pid             int
	pgid            int
	state           string // "working", "waiting", "done", "failed"
	readOnly        bool
	isJoined        bool
	cancel          context.CancelFunc
	briefingDir     *briefingDir
	doneChan        chan struct{}
	binary          string
	args            []string
	env             []string
	codexHomeID     string
	historyBaseline []string
	chatWatch       *nativeHistoryWatch
	chatConfinement chatConfinement
	sessionID       string
	mcpLaunchID     string
	historyPath     string
	runID           string
	driver          driver.Driver
	handle          *driver.Handle
	supervisor      processgroup.Reference
	cleanupMu       sync.Mutex
	cleaned         bool
	cleaning        bool
}

// runningWorkers lists the task workers this workspace shows.
func (w *Workspace) runningWorkers() []runningWorker {
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	var out []runningWorker
	for _, a := range w.tmuxActiveWins {
		if a.role == "task" && a.taskID != "" {
			out = append(out, runningWorker{ID: a.id, RunID: a.runID, TaskID: a.taskID, Provider: a.provider, State: a.state, Supervisor: a.supervisor})
		}
	}
	return out
}

// noteAlertLocked gives the sessions and workers an alert is about its state,
// and names the tasks among them.
func (w *Workspace) noteAlertLocked(alert app.EgressAlert) (tasks []string) {
	for _, a := range w.tmuxActiveWins {
		if a.role != "marshal-chat" && alertMatchesAgent(alert, a) {
			a.state = alert.State
			if a.taskID != "" {
				tasks = append(tasks, a.taskID)
			}
		}
	}
	return tasks
}

func alertMatchesAgent(alert app.EgressAlert, a *activeTmuxAgent) bool {
	scope := alertScope(alert)
	if alert.TaskID != "" {
		return (a.taskID == alert.TaskID && a.runID == scope) || (a.canonicalTaskID == alert.TaskID && a.executionRunID == scope)
	}
	return a.role == "worker" && a.provider == alert.Worker && a.runID == scope
}

// operatorSession reports whether a is a provider's own window that the owner
// opened in an older Marshal, not a worker on a task.
func (a *activeTmuxAgent) operatorSession() bool {
	return a.role == "worker" && a.taskID == "" && a.launchOrigin == nativeLaunchOperator
}

// workerWindowOpen reports a worker's window, not the chat and not a session
// the owner opened.
func (w *Workspace) workerWindowOpen() bool {
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	for _, a := range w.tmuxActiveWins {
		if a != nil && a.role != "marshal-chat" && !a.operatorSession() {
			return true
		}
	}
	return false
}

// openProviderSessions names the provider sessions the owner opened that
// are still open, in a stable order.
func (w *Workspace) openProviderSessions() []string {
	var names []string
	w.hand.mu.Lock()
	if s := w.hand.open; s != nil {
		names = append(names, s.name)
	}
	w.hand.mu.Unlock()
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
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

// Automatic setup uses the same launch pipeline as operator commands, but must
// never select an agent window. Explicit commands use an unmarked context.
type tmuxBackgroundLaunchKey struct{}

func tmuxLaunchInBackground(ctx context.Context) bool {
	background, _ := ctx.Value(tmuxBackgroundLaunchKey{}).(bool)
	return background
}

// Notes InitTmux leaves when tmux integration cannot start.
const (
	tmuxForeignSessionNote = "Marshal is running inside another tmux session, so the chat and worker windows can't open here. Quit (Ctrl+C twice) and run marshal from a terminal that isn't inside tmux."
	tmuxStateRefusedNote   = "Marshal can't use this folder's state directory. Run marshal doctor in a terminal to see why."
)

// InitTmux initializes tmux session and window awareness for the workspace.
func (w *Workspace) InitTmux(root ...string) {
	projectRoot := w.providerRoot()
	if len(root) > 0 && root[0] != "" {
		projectRoot = root[0]
	}
	bin, err := tmux.FindBinary()
	if err != nil {
		return
	}
	if err := statepath.Validate(projectRoot); err != nil {
		w.RecordActivity(tmuxStateRefusedNote)
		return
	}
	session, win, winID, pane := tmux.SessionName(projectRoot), statepath.Name, "", ""
	if tmux.IsInsideTmux() {
		if sess, name, id, err := tmux.CurrentSessionAndWindow(context.Background()); err == nil && sess != "" {
			if !tmux.SessionBelongs(sess, projectRoot) {
				w.RecordActivity(tmuxForeignSessionNote)
				return
			}
			session = sess
			if name != "" {
				win = name
			}
			winID = id
		}
		pane, _ = tmux.CurrentPaneID(context.Background())
		if pane != "" {
			// The Board pane is this project's own, or none: a pane in
			// another session would show another project's Board.
			if s, err := tmux.PaneSession(context.Background(), pane); err == nil && s != "" && s != session {
				pane = ""
			}
		}
	}
	w.tmuxMu.Lock()
	w.tmuxPath, w.tmuxSession, w.tmuxMarshalWin, w.tmuxMarshalWinID, w.tmuxMarshalPaneID = bin, session, win, winID, pane
	if w.tmuxActiveWins == nil {
		w.tmuxActiveWins = make(map[string]*activeTmuxAgent)
	}
	target := w.marshalTarget()
	w.tmuxMu.Unlock()
	if tmux.IsInsideTmux() {
		if w.uiEvents != nil && w.tmuxControl.Load() == nil {
			if c, err := tmux.StartControl(w.workers.context(), session); err == nil {
				w.tmuxControl.Store(c)
			}
		}
		_ = w.bindWorkspaceKeys(context.Background(), pane, projectRoot)
	}
	if tmux.IsInsideTmux() {
		_ = tmux.SelectWindow(context.Background(), target)
	}
	w.OpenBoard(projectRoot)
}

// isTmuxActive reports whether tmux is available and MARSHAL is connected to it.
func (w *Workspace) isTmuxActive() bool {
	if !tmux.IsInsideTmux() && os.Getenv("MARSHAL_TEST_FORCE_TMUX") != "1" {
		return false
	}
	w.tmuxMu.Lock()
	path := w.tmuxPath
	w.tmuxMu.Unlock()
	if path == "" {
		w.InitTmux("")
		w.tmuxMu.Lock()
		path = w.tmuxPath
		w.tmuxMu.Unlock()
	}
	return path != "" && (tmux.IsInsideTmux() || os.Getenv("MARSHAL_TEST_FORCE_TMUX") == "1")
}

func providerFKey(provider string) string {
	switch provider {
	case "codex":
		return "F7"
	case "claude":
		return "F8"
	case "opencode":
		return "F9"
	case "antigravity", "agy":
		return "F12"
	default:
		return ""
	}
}

// updateTmuxStatusLine updates the tmux status bar with the states of all active agents.
func (w *Workspace) updateTmuxStatusLine(ctx context.Context) {
	// Serialize before taking the snapshot: an older projection must not
	// finish after a newer one. Status reads never initialize another chat.
	w.tmuxStatusDirty.Store(true)
	if !w.tmuxStatusBusy.CompareAndSwap(false, true) {
		return
	}

	for {
		w.tmuxStatusDirty.Store(false)
		w.tmuxMu.Lock()
		if w.tmuxPath == "" || w.tmuxSession == "" {
			w.tmuxMu.Unlock()
			w.tmuxStatusBusy.Store(false)
			return
		}
		var parts []string
		for _, agent := range w.tmuxActiveWins {
			if agent.role == "marshal-chat" {
				continue
			}
			parts = append(parts, fmt.Sprintf("%s: %s", agent.label, agent.state))
		}
		for _, state := range w.tmuxAlerts {
			parts = append(parts, state)
		}
		sort.Strings(parts)
		target := w.marshalTarget()
		w.tmuxMu.Unlock()

		statusText := ""
		if len(parts) > 0 {
			statusText = fmt.Sprintf(" [%s] ", strings.Join(parts, " | "))
		}
		_ = tmux.SetWindowStatus(ctx, target, RedactContent(statusText, nil))
		if ctx.Err() != nil {
			w.tmuxStatusBusy.Store(false)
			return
		}
		if !w.tmuxStatusDirty.Load() {
			w.tmuxStatusBusy.Store(false)
			if !w.tmuxStatusDirty.Load() || !w.tmuxStatusBusy.CompareAndSwap(false, true) {
				return
			}
		}
	}
}

// reportActiveTmuxSessions prints still-running agent sessions when MARSHAL exits.
func (w *Workspace) reportActiveTmuxSessions() {
	if !w.isTmuxActive() {
		return
	}
	w.tmuxMu.Lock()
	var agents []*activeTmuxAgent
	for _, a := range w.tmuxActiveWins {
		agents = append(agents, copyAgentLocked(a))
	}
	session := w.tmuxSession
	w.tmuxMu.Unlock()
	if len(agents) == 0 {
		return
	}
	fmt.Fprintln(w.out, "\nActive native agent sessions still running in tmux:")
	for _, agent := range agents {
		fmt.Fprintf(w.out, "  • %s (window: %s)\n", agent.label, agent.window)
	}
	fmt.Fprintf(w.out, "Re-attach to this layout anytime with: tmux attach-session -t %s\n", session)
	fmt.Fprintln(w.out, "Ending an agent session remains an explicit action.")
}

// endOwnedSession ends the tmux session MARSHAL created for this project
// when the workspace quits. The Marshal chat and every worker view are closed,
// and the Board's own pane is set to close with this process, so the session
// ends with it and the operator's terminal returns to the shell instead of
// showing the next window of a session nobody drives any more. A session
// MARSHAL did not create is never touched. Detaching never reaches here: the
// workspace goes on running. The caller has stopped every worker and monitor,
// so no pane closed here is mistaken for a worker that died.
func (w *Workspace) endOwnedSession() {
	if !w.isTmuxActive() {
		return
	}
	w.tmuxMu.Lock()
	session, board := w.tmuxSession, w.tmuxMarshalPaneID
	w.tmuxMu.Unlock()
	if session == "" || !isPaneID(board) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), dockWait)
	defer cancel()
	if !tmux.SessionOwned(ctx, session) {
		return
	}
	panes, err := tmux.ListPanes(ctx, "="+session+":")
	if err != nil || !slices.ContainsFunc(panes, func(p tmux.PaneInfo) bool { return p.PaneID == board }) {
		return
	}
	// A pane option outranks a remain-on-exit the operator's tmux
	// configuration sets for the window or globally.
	if err := tmux.SetPaneOption(ctx, board, "remain-on-exit", "off"); err != nil {
		w.RecordActivity("MARSHAL session left open: " + err.Error())
		return
	}
	for _, p := range panes {
		if p.PaneID != board {
			_ = tmux.KillPane(ctx, p.PaneID)
		}
	}
	w.tmuxMu.Lock()
	clear(w.tmuxActiveWins)
	w.tmuxMu.Unlock()
}

// Caller holds tmuxMu. Targets are immutable pane IDs when known.
func (w *Workspace) marshalTarget() string {
	if w.tmuxMarshalPaneID != "" {
		return w.tmuxMarshalPaneID
	}
	if w.tmuxMarshalWinID != "" {
		return w.tmuxMarshalWinID
	}
	if win, ok := strings.CutPrefix(w.tmuxMarshalWin, w.tmuxSession+":"); ok {
		return tmux.SessionWindow(w.tmuxSession, win)
	}
	// Exact session and window: a bare name may match another project's.
	return tmux.SessionWindow(w.tmuxSession, w.tmuxMarshalWin)
}

// workspaceKeyTable is the key table of the project's agent panes.
func workspaceKeyTable(root string) string {
	return statepath.Name + "-keys-" + tmux.ProjectHash(root)
}

// A snapshot has its own zero mutex; mutable fields are read under tmuxMu.
func copyAgentLocked(a *activeTmuxAgent) *activeTmuxAgent {
	if a == nil {
		return nil
	}
	return &activeTmuxAgent{hostOwned: a.hostOwned, launchOrigin: a.launchOrigin, canonicalTaskID: a.canonicalTaskID, executionRunID: a.executionRunID, id: a.id, role: a.role, provider: a.provider, taskID: a.taskID, label: a.label, window: a.window, windowID: a.windowID, paneID: a.paneID, pid: a.pid, pgid: a.pgid, state: a.state, readOnly: a.readOnly, isJoined: a.isJoined, cancel: a.cancel, briefingDir: a.briefingDir, doneChan: a.doneChan, binary: a.binary, args: a.args, env: a.env, codexHomeID: a.codexHomeID, sessionID: a.sessionID, mcpLaunchID: a.mcpLaunchID, historyPath: a.historyPath, historyBaseline: a.historyBaseline, chatWatch: a.chatWatch, chatConfinement: a.chatConfinement, runID: a.runID, driver: a.driver, handle: a.handle, supervisor: a.supervisor}
}

// holdMarshalChatTitle named a chat's own window; the frame draws the title.
func (w *Workspace) holdMarshalChatTitle(context.Context, *activeTmuxAgent, dockStrip) error {
	return nil
}

// showWorkers puts the running workers, which have no window, where the
// commands and views of this package look for them.
func (w *Workspace) showWorkers(workers []app.NativeTaskView, survivors []agentRecord) (changed bool) {
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	if w.tmuxActiveWins == nil {
		w.tmuxActiveWins = make(map[string]*activeTmuxAgent)
	}
	shown := map[string]bool{}
	show := func(r agentRecord) *activeTmuxAgent {
		shown[r.ID] = true
		a := w.tmuxActiveWins[r.ID]
		if a == nil || a.supervisor != r.Supervisor {
			a = &activeTmuxAgent{}
			w.tmuxActiveWins[r.ID] = a
		}
		changed = changed || a.state != r.Outcome
		a.hostOwned, a.readOnly = true, true
		a.id, a.role, a.launchOrigin = r.ID, r.Role, r.LaunchOrigin
		a.taskID, a.provider, a.runID, a.label, a.state = r.TaskID, r.Provider, r.RunID, r.Label, r.Outcome
		a.supervisor, a.executionRunID, a.canonicalTaskID = r.Supervisor, r.ExecutionRunID, r.CanonicalTaskID
		return a
	}
	for _, r := range survivors {
		show(r)
	}
	for _, view := range workers {
		a := show(view.Record)
		a.driver, a.handle = view.Driver, view.Handle
	}
	for id, a := range w.tmuxActiveWins {
		if a.hostOwned && !shown[id] {
			delete(w.tmuxActiveWins, id)
			changed = true
		}
	}
	return changed
}
