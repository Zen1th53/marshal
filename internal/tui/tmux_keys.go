package tui

import (
	"context"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
	"strings"
)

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
func (w *Workspace) bindWorkspaceKeys(ctx context.Context, pane, root string) error {
	if pane == "" {
		return nil
	}
	w.tmuxMu.Lock()
	target := w.marshalTarget()
	w.tmuxMu.Unlock()
	table := workspaceKeyTable(root)
	if pane == target {
		return w.bindBoardKeyTable(ctx, pane, table+"-board", "send-keys", "-t", pane, "F11")
	}
	if err := w.bindKeyTable(ctx, pane, table, target, "select-window", "-t", target, ";", "send-keys", "-t", target, "F11"); err != nil {
		return err
	}
	w.tmuxMu.Lock()
	chat := w.tmuxActiveWins["marshal-chat"]
	isChat := chat != nil && chat.paneID == pane
	w.tmuxMu.Unlock()
	if isChat {
		return bindChatEnter(ctx, pane, table, target)
	}
	return nil
}

// bindWorkspaceKeysBestEffort binds the pane's keys but never fails the
// pane's worker over them: the keys only make the pane easier to drive, and
// on a slow host a tmux query (list-keys) can run past its deadline. A
// worker attempt failed that way was retried as a provider crash. The
// failure shows on the Board instead and the next reconcile binds again.
func (w *Workspace) bindWorkspaceKeysBestEffort(ctx context.Context, pane, root string) {
	if err := w.bindWorkspaceKeys(ctx, pane, root); err != nil && ctx.Err() == nil {
		w.RecordActivity("Marshal dock: keys for pane " + pane + " not bound yet: " + err.Error())
	}
}

// workspaceKeyTable is the key table of the project's agent panes.
func workspaceKeyTable(root string) string {
	return statepath.Name + "-keys-" + tmux.ProjectHash(root)
}

// dockKeyTable is the key table of the Marshal chat pane while it is docked
// in the Board window. It exists only while the dock does.
func dockKeyTable(root string) string {
	return statepath.Name + "-dock-" + tmux.ProjectHash(root)
}

// boardDockKeyTable is the key table of the Board pane while the chat is
// docked beside it. It exists only while the dock does; the Board pane has
// the agent key table before and after.
func boardDockKeyTable(root string) string {
	return statepath.Name + "-board-" + tmux.ProjectHash(root)
}

// The dock keys move the keyboard between the chat and Board. F11 toggles
// from either side or reaches the Board when the chat is dead. Alt+arrow
// toward the other pane moves focus. The opposite direction remains a word move.
const (
	dockToggleKey = "F11"
	dockToBoard   = "M-Right"
	dockToChat    = "M-Left"
)

// bindDockKeys gives the docked chat pane its own table: F11 and Alt+Right
// select the Board pane beside it instead of switching windows, and the
// provider keys reach the Board as they do from any agent pane.
// Enter handles slash submits, and Escape can dismiss the Board's ANSWER popup.
func (w *Workspace) bindDockKeys(ctx context.Context, chat, board, root string) error {
	table := dockKeyTable(root)
	if err := w.bindKeyTable(ctx, chat, table, board, "select-pane", "-t", board); err != nil {
		return err
	}
	if err := bindChatEnter(ctx, chat, table, board); err != nil {
		return err
	}
	// A reused table may still forward q from an earlier version.
	if err := tmux.UnbindKey(ctx, table, "q"); err != nil {
		return err
	}
	if err := bindChatEscape(ctx, chat, table, board); err != nil {
		return err
	}
	return tmux.BindWindowKey(ctx, chat, table, dockToBoard, "select-pane", "-t", board)
}

// bindBoardDockKeys gives the Board pane its own table while the chat is
// docked. F11 selects a live chat or asks the Board to reopen a dead one.
func (w *Workspace) bindBoardDockKeys(ctx context.Context, board, chat, root string) error {
	table := boardDockKeyTable(root)
	if err := w.bindBoardKeyTable(ctx, board, table, "if-shell", "-F", "-t", chat, "'#{pane_dead}'",
		"'send-keys -t "+board+" F11'", "'select-pane -t "+chat+"'"); err != nil {
		return err
	}
	return tmux.BindWindowKey(ctx, board, table, dockToChat, "select-pane", "-t", chat)
}

// forwardedStopKeys are the keys earlier builds forwarded from every agent
// and chat pane to the Board as Stop.
var forwardedStopKeys = []string{"C-x", "M-x"}

// bindBoardKeyTable lets the Board handle its own function keys. Its table
// must never jump directly to a provider pane, bypassing Home's input routing.
func (w *Workspace) bindBoardKeyTable(ctx context.Context, pane, table string, f11 ...string) error {
	for _, provider := range []string{"codex", "claude", "opencode", "antigravity"} {
		if err := tmux.UnbindKey(ctx, table, providerFKey(provider)); err != nil {
			return err
		}
	}
	return bindControlKeys(ctx, pane, table, f11...)
}

// bindKeyTable binds the control-centre keys of pane in table: the provider
// keys not yet open are sent to target, F11 runs f11. The
// server's mouse bindings are copied in, so a click still selects a pane and
// the wheel still scrolls while the table is the client's.
func (w *Workspace) bindKeyTable(ctx context.Context, pane, table, target string, f11 ...string) error {
	for _, provider := range []string{"codex", "claude", "opencode", "antigravity"} {
		w.tmuxMu.Lock()
		active := w.tmuxActiveWins[provider] != nil
		w.tmuxMu.Unlock()
		if !active {
			key := providerFKey(provider)
			if err := tmux.BindWindowKey(ctx, pane, table, key, "send-keys", "-t", target, key); err != nil {
				return err
			}
		}
	}
	return bindControlKeys(ctx, pane, table, f11...)
}

func bindControlKeys(ctx context.Context, pane, table string, f11 ...string) error {
	if err := tmux.BindWindowKey(ctx, pane, table, dockToggleKey, f11...); err != nil {
		return err
	}
	// Ctrl+X and Alt+X belong to the pane they are typed in: OpenCode's
	// leader key is Ctrl+X, and forwarding it stopped every worker while the
	// owner used OpenCode's own shortcuts in the Marshal chat. Stop all
	// workers is the Board's own Ctrl+X, which asks once. A table kept from
	// an earlier Marshal still forwards them, so they are unbound here.
	for _, key := range forwardedStopKeys {
		if err := tmux.UnbindKey(ctx, table, key); err != nil {
			return err
		}
	}
	return tmux.BindMouseKeys(ctx, table)
}

// A snapshot has its own zero mutex; mutable fields are read under tmuxMu.
func copyAgentLocked(a *activeTmuxAgent) *activeTmuxAgent {
	if a == nil {
		return nil
	}
	return &activeTmuxAgent{hostOwned: a.hostOwned, launchOrigin: a.launchOrigin, canonicalTaskID: a.canonicalTaskID, executionRunID: a.executionRunID, id: a.id, role: a.role, provider: a.provider, taskID: a.taskID, label: a.label, window: a.window, windowID: a.windowID, paneID: a.paneID, pid: a.pid, pgid: a.pgid, state: a.state, readOnly: a.readOnly, isJoined: a.isJoined, cancel: a.cancel, briefingDir: a.briefingDir, doneChan: a.doneChan, binary: a.binary, args: a.args, env: a.env, codexHomeID: a.codexHomeID, sessionID: a.sessionID, mcpLaunchID: a.mcpLaunchID, historyPath: a.historyPath, historyBaseline: a.historyBaseline, chatWatch: a.chatWatch, chatConfinement: a.chatConfinement, runID: a.runID, driver: a.driver, handle: a.handle, supervisor: a.supervisor}
}
