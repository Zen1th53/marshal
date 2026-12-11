package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/usage"
)

// marshalDock keeps the Marshal chat pane joined at the left edge of the
// Board's tmux window for as long as the Board is the screen. It is not a
// toggle: m only moves keyboard focus to the chat, F11 (bound in the chat
// pane while it is docked) moves it back, and nothing but exit or
// /view classic returns the chat to its own window.
//
// reconcile is the one place that moves panes. It reads where the chat pane
// is and makes it so: it joins the chat when it is elsewhere (first start, a
// recreated chat window), sets its width when the window was resized, and
// breaks it back out when the dock is no longer wanted.
type marshalDock struct {
	mu      sync.Mutex // serialises reconcile; held across tmux commands
	enabled bool       // the TUI owns a screen and has not begun to exit
	pane    string     // chat pane joined now; "" when undocked
	board   string     // Board pane the chat is joined beside
	table   string     // dock key table bound for pane
	window  string     // chat window name to restore on undock
	title   string     // last title installed in tmux
	// paneTitle is the chat pane's own tmux title, held by Marshal whether
	// the chat is docked or in its own window. titleMu guards it: the title
	// is held by reconcile and by the chat's own monitor, which runs whether
	// or not the chat is ever docked.
	titleMu   sync.Mutex
	paneTitle chatPaneTitle
	// pick is the window columns [m] covers in the status title row, and
	// windowID the Board window the click binding was made for.
	pick     [2]int
	windowID string

	docked atomic.Bool // read by paint without taking mu
	// chatKeys is set while the chat pane, not the Board, has the keyboard:
	// the Board's footer then says where its keys go.
	chatKeys atomic.Bool
	// chatSlash is set while the chat's input holds a line that starts with
	// /marshal: those commands belong to the Board, and the chat's own CLI
	// answers "Unknown command" to them. Enter then goes to the Board, which
	// runs the line (chat_slash.go); the Board says so next to its hint.
	chatSlash atomic.Bool
	// strip is what the v2 MARSHAL CHAT strip said at the last paint; a
	// change kicks the dock so the chat's title follows.
	strip atomic.Pointer[dockStrip]
	kick  chan struct{}
}

// dockWait bounds the tmux work of one reconcile, so a wedged server cannot
// hold the dock's lock (and with it exit) indefinitely.
const dockWait = 5 * time.Second

// startDock enables the dock and runs its reconciler until ctx ends. The
// caller defers endDock.
func (w *Workspace) startDock(ctx context.Context) {
	if !w.isTmuxActive() {
		return
	}
	w.dock.mu.Lock()
	w.dock.enabled = true
	if w.dock.kick == nil {
		w.dock.kick = make(chan struct{}, 1)
	}
	kick := w.dock.kick
	w.dock.mu.Unlock()
	w.startBackground(ctx, func(ctx context.Context) {
		focus := time.NewTicker(dockFocusEvery)
		defer focus.Stop()
		for {
			if err := w.reconcileDock(ctx); err != nil && ctx.Err() == nil {
				w.noteDockError(err)
			}
			// Between reconciles, watch which pane has the keyboard.
			for wait := true; wait; {
				select {
				case <-ctx.Done():
					return
				case <-kick:
					wait = false
				case <-focus.C:
					w.pollBoardFocus(ctx)
				}
			}
		}
	})
}

// dockFocusEvery is how often the Board looks at which pane has the keyboard.
const dockFocusEvery = 700 * time.Millisecond

// pollBoardFocus reads whether the Board pane is the selected pane of its
// window and repaints when that changed. An unreadable answer changes nothing.
func (w *Workspace) pollBoardFocus(ctx context.Context) {
	if !w.dock.docked.Load() {
		if w.dock.chatKeys.Swap(false) {
			w.requestRepaint()
		}
		return
	}
	w.tmuxMu.Lock()
	board := w.tmuxMarshalPaneID
	w.tmuxMu.Unlock()
	if !isPaneID(board) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, dockWait)
	defer cancel()
	out, err := tmux.RunCommand(ctx, "display-message", "-p", "-t", board, "#{pane_active}")
	if err != nil {
		return
	}
	var chat bool
	switch strings.TrimSpace(string(out)) {
	case "0":
		chat = true
	case "1":
	default:
		return
	}
	if w.dock.chatKeys.Swap(chat) != chat {
		w.requestRepaint()
	}
}

// kickDock asks the reconciler to look again: after a resize, a view change
// or a chat restart. Kicks coalesce.
func (w *Workspace) kickDock() {
	// The status line's width and title row follow the window too.
	w.kickStatus()
	w.dock.mu.Lock()
	kick := w.dock.kick
	w.dock.mu.Unlock()
	if kick == nil {
		return
	}
	select {
	case kick <- struct{}{}:
	default:
	}
}

// endDock disables the dock and returns the chat to its own window, so
// nothing the operator had open is lost when the Board exits.
func (w *Workspace) endDock() {
	w.dock.mu.Lock()
	w.dock.enabled = false
	w.dock.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), dockWait)
	defer cancel()
	if err := w.reconcileDock(ctx); err != nil {
		w.noteDockError(err)
	}
}

// dockedChat reports the docked chat pane, if any.
func (w *Workspace) dockedChat() string {
	w.dock.mu.Lock()
	defer w.dock.mu.Unlock()
	return w.dock.pane
}

// boardLayoutMode is the layout mode the Board paints with: Split while the
// chat holds the left of its window.
func (w *Workspace) boardLayoutMode() layout.Mode {
	if w.dock.docked.Load() || w.nativeChatShown() {
		return layout.Split
	}
	return layout.Home
}

// dockWidth is the chat's width in a window cols wide. Below the split
// minimum the chat stays docked anyway with the same share, and the Board
// paints its home screen in what is left (board_home.go).
func dockWidth(cols int) int {
	chat, _, _ := layout.SplitWidths(cols)
	return max(chat, 1)
}

// reconcileStartupDock adopts a chat already beside the Board before the
// terminal dock loop starts. It never moves or resizes a startup layout.
func (w *Workspace) reconcileStartupDock(ctx context.Context) error {
	// The v2 frame is built before dock.mu is taken: its collectors read the
	// whole workspace.
	strip := w.dockStripNow()
	w.dock.mu.Lock()
	defer w.dock.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, dockWait)
	defer cancel()
	w.tmuxMu.Lock()
	board := w.tmuxMarshalPaneID
	chat := copyAgentLocked(w.tmuxActiveWins["marshal-chat"])
	w.tmuxMu.Unlock()
	if chat == nil || !isPaneID(chat.paneID) || !isPaneID(board) || chat.paneID == board {
		return nil
	}
	boardGeo, err := tmux.QueryPaneGeometry(ctx, board)
	if err != nil {
		return err
	}
	chatGeo, err := tmux.QueryPaneGeometry(ctx, chat.paneID)
	if err != nil {
		return err
	}
	if chatGeo.WindowID != boardGeo.WindowID {
		return nil
	}
	return w.adoptDockLocked(ctx, chat, board, w.providerRoot(), chatGeo.PaneWidth, boardGeo.WindowID, boardGeo.WindowWidth, strip)
}

// reconcileDock makes tmux match the dock's intent. It is idempotent: a call
// with nothing to change runs only the two geometry queries.
func (w *Workspace) reconcileDock(ctx context.Context) error {
	// The v2 frame is built before dock.mu is taken: its collectors read the
	// whole workspace.
	strip := w.dockStripNow()
	w.dock.mu.Lock()
	defer w.dock.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, dockWait)
	defer cancel()

	w.mu.RLock()
	want := w.dock.enabled && !w.boardClassic
	w.mu.RUnlock()
	w.tmuxMu.Lock()
	board := w.tmuxMarshalPaneID
	var chat *activeTmuxAgent
	if a := w.tmuxActiveWins["marshal-chat"]; a != nil {
		chat = copyAgentLocked(a)
	}
	w.tmuxMu.Unlock()
	if chat == nil || !isPaneID(chat.paneID) || !isPaneID(board) {
		want = false
	}
	if chat != nil && isPaneID(chat.paneID) {
		// Runs last, still under dock.mu and within ctx: the pane title is
		// the strip, never what the CLI printed.
		defer func() {
			title, _ := w.dockTitleWith(chat, strip, 0, false)
			run := func(ctx context.Context, args ...string) ([]byte, error) { return tmux.RunCommand(ctx, args...) }
			// Best effort: a pane gone meanwhile is the next reconcile's.
			// The chat's monitor holds the same title (titleMu).
			w.dock.titleMu.Lock()
			defer w.dock.titleMu.Unlock()
			_ = holdChatPaneTitle(ctx, run, &w.dock.paneTitle, chat.paneID, title)
		}()
	}
	root := w.providerRoot()

	if !want || (w.dock.pane != "" && w.dock.pane != chat.paneID) {
		// Undock, or forget a docked pane that has been replaced: the
		// replacement is joined below.
		err := w.undockLocked(ctx, root, chat)
		if !want {
			// The dock does not own the session's mouse option now: the
			// reconciler does, so a click still works on an undocked Board.
			w.reconcileBoardMouse(ctx, board)
			return err
		}
		if err != nil {
			return err
		}
	}

	boardGeo, err := tmux.QueryPaneGeometry(ctx, board)
	if err != nil {
		return err
	}
	chatGeo, err := tmux.QueryPaneGeometry(ctx, chat.paneID)
	if err != nil {
		// The chat pane is gone; its monitor restarts it and the restart
		// kicks the dock again.
		w.forgetDockLocked(ctx)
		return nil
	}
	width := dockWidth(boardGeo.WindowWidth)
	if chatGeo.WindowID != boardGeo.WindowID {
		// remain-on-exit was set on the chat's own window; in the Board's
		// window it must be the pane's, so a crash is restarted in place.
		_ = tmux.SetPaneOption(ctx, chat.paneID, "remain-on-exit", "on")
		if err := tmux.DockPane(ctx, chat.paneID, board, width); err != nil {
			return err
		}
	} else if chatGeo.PaneWidth != width {
		if err := tmux.ResizePaneWidth(ctx, chat.paneID, width); err != nil {
			return err
		}
	}
	return w.adoptDockLocked(ctx, chat, board, root, width, boardGeo.WindowID, boardGeo.WindowWidth, strip)
}

// reconcileBoardMouse owns the tmux session's mouse option while the dock is
// not active. The dock turns it on for the pair when a chat is docked
// (styleDockLocked) and off when it undocks (forgetDockLocked); here, with no
// dock, it stays on whenever the Board is the screen inside this MARSHAL
// session so a click still selects and opens, and is unset otherwise — a
// non-Board screen, or the exit that clears w.dock.enabled before this runs.
// Caller holds dock.mu.
func (w *Workspace) reconcileBoardMouse(ctx context.Context, board string) {
	if !isPaneID(board) {
		return
	}
	if w.dock.enabled && w.boardMouseWanted() {
		_, _ = tmux.RunCommand(ctx, "set-option", "-t", board, "mouse", "on")
		return
	}
	_, _ = tmux.RunCommand(ctx, "set-option", "-u", "-t", board, "mouse")
}

// adoptDockLocked installs the same keys and title for every path that puts
// the chat beside the Board. width is the chat pane's width, for fitting the
// title; window and windowW are the Board window's id and width; strip is the
// v2 strip the title shows (dockStripNow, taken before dock.mu). Caller holds
// dock.mu.
func (w *Workspace) adoptDockLocked(ctx context.Context, chat *activeTmuxAgent, board, root string, width int, window string, windowW int, strip dockStrip) error {
	rebound := false
	if w.dock.pane != chat.paneID || w.dock.board != board {
		rebound = true
		if err := w.bindDockKeys(ctx, chat.paneID, board, root); err != nil {
			return err
		}
		if err := w.bindBoardDockKeys(ctx, board, chat.paneID, root); err != nil {
			return err
		}
		w.dock.pane, w.dock.board, w.dock.table, w.dock.window = chat.paneID, board, dockKeyTable(root), chat.window
	}
	// tmux owns the title row, outside the provider's PTY. The CLI still
	// receives every ordinary key and may repaint its entire own screen.
	if w.statusOwned() {
		// The status line's second row carries the titles, so [m] can be
		// clicked; the click binding follows where [m] lands.
		title, at := w.dockTitleWith(chat, strip, width, true)
		pick := [2]int{-1, -1}
		if at >= 0 {
			pick = [2]int{dockMarkerW + at, dockMarkerW + at + len("[m]")}
		}
		if rebound || pick != w.dock.pick || window != w.dock.windowID {
			if err := w.bindDockClicks(ctx, root, window, chat.paneID, board, width, pick[0], pick[1]); err != nil {
				return err
			}
			w.dock.pick, w.dock.windowID = pick, window
		}
		w.publishDockStatus(&dockStatus{window: window, chat: chat.paneID, board: board, chatW: width, boardW: max(0, windowW-1-width), chatTitle: title})
	} else {
		title, _ := w.dockTitleWith(chat, strip, width, false)
		if title != w.dock.title {
			if err := tmux.SetPaneOption(ctx, chat.paneID, "@marshal_dock_title", title); err != nil {
				return err
			}
			w.dock.title = title
		}
	}
	if w.dock.pane == chat.paneID && !w.dock.docked.Load() {
		if err := w.styleDockLocked(ctx, board); err != nil {
			return err
		}
	}
	w.tmuxMu.Lock()
	if current := w.tmuxActiveWins[chat.id]; current != nil && current.paneID == chat.paneID {
		current.isJoined = true
	}
	w.tmuxMu.Unlock()
	if !w.dock.docked.Swap(true) {
		w.requestRepaint()
	}
	return nil
}

// undockLocked breaks the docked pane back into its own window, if it is
// still beside the Board, removes the dock's key table and gives the pane
// the ordinary agent key table again. Caller holds dock.mu.
func (w *Workspace) undockLocked(ctx context.Context, root string, chat *activeTmuxAgent) error {
	pane, board := w.dock.pane, w.dock.board
	if pane == "" {
		return nil
	}
	var errs []error
	if paneGeo, err := tmux.QueryPaneGeometry(ctx, pane); err == nil {
		if boardGeo, err := tmux.QueryPaneGeometry(ctx, board); err != nil || boardGeo.WindowID == paneGeo.WindowID {
			if err := tmux.UndockPane(ctx, pane, w.dock.window); err != nil {
				errs = append(errs, err)
			} else {
				// The chat's window is new; its id is what F11 and the
				// exit return compare against.
				windowID := ""
				if g, err := tmux.QueryPaneGeometry(ctx, pane); err == nil {
					windowID = g.WindowID
				}
				w.tmuxMu.Lock()
				for _, a := range w.tmuxActiveWins {
					if a.paneID == pane {
						a.isJoined = false
						if windowID != "" {
							a.windowID = windowID
						}
					}
				}
				w.tmuxMu.Unlock()
			}
		}
	}
	errs = append(errs, w.forgetDockLocked(ctx))
	// After the dock's release, which unsets the pane's options: a chat that
	// stays gets its workspace keys back.
	if chat != nil && chat.paneID == pane {
		if _, err := tmux.QueryPaneGeometry(ctx, pane); err == nil {
			errs = append(errs, w.bindWorkspaceKeys(ctx, pane, root))
		}
	}
	if isPaneID(board) {
		_ = tmux.SelectPane(ctx, board)
	}
	return errors.Join(errs...)
}

// forgetDockLocked removes the dock's key binding and marks it undocked.
func (w *Workspace) forgetDockLocked(ctx context.Context) error {
	// Best effort: a missing pane is the reason this path is sometimes called.
	// Clear the Board window too, so later splits do not inherit the title row.
	root := w.providerRoot()
	var errs []error
	if isPaneID(w.dock.board) {
		for _, option := range []string{"pane-border-status", "pane-border-format", "pane-border-style", "pane-active-border-style"} {
			_, _ = tmux.RunCommand(ctx, "set-option", "-wu", "-t", w.dock.board, option)
		}
		_, _ = tmux.RunCommand(ctx, "set-option", "-pu", "-t", w.dock.board, "@marshal_board_title")
		// Mouse focus is the dock's; the session's own setting returns.
		_, _ = tmux.RunCommand(ctx, "set-option", "-u", "-t", w.dock.board, "mouse")
		// The Board pane gets the agent key table back: F11 there is
		// the Board's own key again.
		errs = append(errs, tmux.UnbindKeyTable(ctx, boardDockKeyTable(root)), w.bindWorkspaceKeys(ctx, w.dock.board, root))
	}
	if isPaneID(w.dock.pane) {
		_, _ = tmux.RunCommand(ctx, "set-option", "-pu", "-t", w.dock.pane, "@marshal_dock_title")
		// No Enter or Escape of the dock waits for a Board it left, and a
		// popup left open must not keep Escape from the chat's CLI.
		releaseChatKeys(ctx, w.dock.pane, w.dock.table)
		chatPopupSync.want.Store(0)
	}
	if w.dock.table != "" {
		errs = append(errs, tmux.UnbindKeyTable(ctx, w.dock.table))
	}
	err := errors.Join(errs...)
	w.publishDockStatus(nil)
	w.dock.pane, w.dock.board, w.dock.table, w.dock.window, w.dock.title = "", "", "", "", ""
	w.dock.pick, w.dock.windowID = [2]int{}, ""
	if w.dock.docked.Swap(false) {
		w.requestRepaint()
	}
	return err
}

// dockBorderFormat titles both docked panes on tmux's border row: the
// selected pane's title is drawn bold in the accent colour with a marker, the
// other dimmed, so where the keyboard is shows at a glance from either side.
// The chat's title is @marshal_dock_title, the Board's @marshal_board_title.
var dockBorderFormat = dockBorderFormatFor(true)

// dockMarkerW is the width of the focus marker in front of each pane title.
// Both states are the same width, so the title and the [m] click range do
// not move when focus does.
const dockMarkerW = 12

// dockFocusMarker is the words in front of a pane's title: KEYS HERE on the
// pane that has the keyboard, how to get it on the other.
func dockFocusMarker(active, unicode bool) string {
	if active {
		if unicode {
			return " ▶ KEYS HERE"
		}
		return " > KEYS HERE"
	}
	return " F11 to type"
}

func dockBorderFormatFor(unicode bool) string {
	return "#{?pane_active,#[fg=" + tmuxColour("accent") + "#,bg=default#,bold]" + dockFocusMarker(true, unicode) +
		",#[fg=" + tmuxColour("dim") + "#,bg=default#,nobold]" + dockFocusMarker(false, unicode) + "}" +
		"#{?@marshal_dock_title,#{@marshal_dock_title},#{@marshal_board_title}}#[default]"
}

// boardDockTitle is the Board pane's border title while the chat is docked:
// how to reach the chat, and that typing here reaches it too.
const boardDockTitle = " BOARD  ·  F11 / Alt+← chat  ·  s: say it to the Marshal from here "

// styleDockLocked frames the docked panes: titles on the top border row,
// the selected pane's border in the accent colour, and mouse focus on so a
// click selects either pane. Caller holds dock.mu.
func (w *Workspace) styleDockLocked(ctx context.Context, board string) error {
	opts := [][2]string{
		{"pane-border-format", dockBorderFormatFor(w.dockUnicode())},
		{"pane-border-status", "top"},
	}
	if w.statusOwned() {
		// The titles are on the status line's second row instead.
		opts = nil
	}
	opts = append(opts, [][2]string{
		{"pane-border-style", "fg=" + tmuxColour("faint")},
		{"pane-active-border-style", "fg=" + tmuxColour("accent") + ",bold"},
	}...)
	for _, o := range opts {
		if err := tmux.SetWindowOption(ctx, board, o[0], o[1]); err != nil {
			return err
		}
	}
	if err := tmux.SetPaneOption(ctx, board, "@marshal_board_title", boardDockTitle); err != nil {
		return err
	}
	// Session scope: the operator's other sessions keep their own setting.
	// Every MARSHAL key table carries the server's mouse bindings, so a
	// provider CLI that reads the mouse still gets it and the wheel scrolls
	// one that does not.
	_, err := tmux.RunCommand(ctx, "set-option", "-t", board, "mouse", "on")
	return err
}

// dockTitle is the chat pane's title: the Board v2 MARSHAL CHAT strip
// (dockStripTitle): the provider's glyph, provider · model · effort, the
// chat's binding, the stage, the requests answered and whether its input is
// clear, then [m] to switch. It uses only snapshots already in
// memory (the v2 view model, the last usage reading, the chat's launch
// arguments and the theme); it never opens a file or consults the store on
// the rendering path. width is the chat pane's width in columns; the title
// then fits it less the focus marker (dockMarkerW cells); width <= 0 skips the fit. The
// caller holds neither w.mu nor dock.mu.
func (w *Workspace) dockTitle(chat *activeTmuxAgent, width int) string {
	title, _ := w.dockTitleAt(chat, width, false)
	return title
}

// dockTitleAt is dockTitle; pad lays it out exactly width-dockMarkerW cells wide with
// "[m] switch" flush right (the status line's title row), and it also
// returns the cell offset of "[m]" in the title, -1 when it is not shown.
func (w *Workspace) dockTitleAt(chat *activeTmuxAgent, width int, pad bool) (string, int) {
	return w.dockTitleWith(chat, w.dockStripNow(), width, pad)
}

// dockUnicode reports whether the theme draws non-ASCII glyphs.
func (w *Workspace) dockUnicode() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.theme == nil || w.theme.Unicode
}

// dockTitleWith is dockTitleAt with the v2 strip already taken.
func (w *Workspace) dockTitleWith(chat *activeTmuxAgent, strip dockStrip, width int, pad bool) (string, int) {
	w.mu.RLock()
	unicode := w.theme == nil || w.theme.Unicode
	w.mu.RUnlock()
	qs, read := w.usageQuotas()
	title, at := dockStripTitle(dockStripFill(strip, chat.provider, chat.args, qs, read), unicode, max(0, width-12), pad)
	// Put the transport before truncation so narrow docks still identify paste.
	title = " paste/tmux " + strings.TrimLeft(title, " ")
	if at >= 0 {
		at += 11
	}
	return title, at
}

// dockStripFill gives the strip the chat's own provider and model where the
// Marshal collector left them empty: the provider the chat runs, and the
// model it was started with (--model) or its provider's last usage reading
// names, in its short form ("claude-opus-5-5" is "Opus 5.5").
func dockStripFill(s dockStrip, provider string, args []string, qs []usage.Quota, read bool) dockStrip {
	if s.provider == "" {
		s.provider = dockTitleText(provider)
	}
	if s.model == "" && s.provider == dockTitleText(provider) && providerWorker(provider) != "codex" {
		id := chatModelArg(args)
		if id == "" && read {
			if q, ok := usage.DispatchQuota(qs, s.provider); ok {
				id = q.Model
			}
		}
		_, s.model = modelDisplayName(id)
	}
	return s
}

// chatModelArg is the model the chat was started with (--model/-m), or "".
func chatModelArg(args []string) string {
	for i, a := range args {
		if a == "--" {
			break
		}
		if v, ok := strings.CutPrefix(a, "--model="); ok {
			return v
		}
		if (a == "--model" || a == "-m") && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// modelDisplayName is how a model id reads in the title, long and short:
// "gpt-6.1-sol" is "GPT-6.1-Sol" and "6.1-Sol", "claude-opus-5-5" is
// "Claude Opus 5.5" and "Opus 5.5" (a trailing date stamp goes). Any other
// id is shown as it is. An empty id gives "".
func modelDisplayName(id string) (long, short string) {
	var clean strings.Builder
	for _, r := range id {
		// '/' separates an OpenCode provider from its model
		// ("opencode/deepseek-v4.1-flash-free"); dropping it ran the two
		// names together.
		if clean.Len() < 40 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '/') {
			clean.WriteRune(r)
		}
	}
	id = clean.String()
	if id == "" {
		return "", ""
	}
	title := func(s string) string {
		if s == "" {
			return s
		}
		return strings.ToUpper(s[:1]) + s[1:]
	}
	lower := strings.ToLower(id)
	switch {
	case strings.HasPrefix(lower, "gpt-"):
		parts := strings.Split(id[4:], "-")
		for i := range parts {
			parts[i] = title(parts[i])
		}
		rest := strings.Join(parts, "-")
		return "GPT-" + rest, rest
	case strings.HasPrefix(lower, "claude-"):
		parts := strings.Split(id[7:], "-")
		if n := len(parts); n > 1 && len(parts[n-1]) == 8 && strings.Trim(parts[n-1], "0123456789") == "" {
			parts = parts[:n-1]
		}
		var words, nums []string
		for _, p := range parts {
			if p != "" && strings.Trim(p, "0123456789") == "" {
				nums = append(nums, p)
			} else {
				words = append(words, title(p))
			}
		}
		rest := strings.Join(words, " ")
		if len(nums) > 0 {
			rest = strings.TrimSpace(rest + " " + strings.Join(nums, "."))
		}
		return "Claude " + rest, rest
	}
	return id, id
}

func dockTitleText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 40 {
			break
		}
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == ' ' {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// invalidateDockKeys makes the next reconcile bind the dock's keys to pane
// again: a chat restarted in place has had the ordinary agent table bound.
func (w *Workspace) invalidateDockKeys(pane string) {
	w.dock.mu.Lock()
	defer w.dock.mu.Unlock()
	if w.dock.pane == pane {
		w.dock.board = ""
	}
}

// focusMarshalChat moves keyboard focus to the docked chat pane. It docks
// first when the chat is not docked yet.
func (w *Workspace) focusMarshalChat(ctx context.Context) error {
	pane := w.dockedChat()
	if pane == "" {
		if err := w.reconcileDock(ctx); err != nil {
			return err
		}
		if pane = w.dockedChat(); pane == "" {
			return errors.New("No Marshal chat is open; /marshal chat starts it.")
		}
	}
	return tmux.SelectPane(ctx, pane)
}

func isPaneID(s string) bool {
	return len(s) > 1 && s[0] == '%'
}

// noteDockError keeps a failure of the dock's own tmux calls (a probe that
// timed out or was killed) out of Activity: it is Marshal's machinery, not
// news for the owner, and the next reconcile tries again. The detail goes
// to the TUI error log.
func (w *Workspace) noteDockError(err error) {
	w.logTUIError("Marshal dock", err)
}
