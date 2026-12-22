package tui

import (
	"context"
	"strings"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/usage"
)

// With the Marshal chat open the screen is one frame: the vitals row over the
// whole width, a row with both titles, the chat on the left and the Board on
// the right. The titles say which side has the keyboard; a click, F11 or an
// Alt+arrow toward the other side moves it.

// marshalDock is what the last frame showed of the chat beside the Board.
type marshalDock struct {
	docked atomic.Bool // the chat is in the frame
	// chatKeys and chatSlash belong to a chat window Marshal did not draw;
	// nothing sets them, and their last readers' change removes them.
	chatKeys  atomic.Bool
	chatSlash atomic.Bool
	// strip is what the chat's title said at the last paint of the home.
	strip atomic.Pointer[dockStrip]
	split atomic.Pointer[splitFrame]
	// opened is set once OpenBoard ran.
	opened atomic.Bool
}

// splitFrame is where the parts of the last frame are, for the mouse. It is
// nil while the Board has the whole width.
type splitFrame struct {
	chatW  int // columns of the chat; the rule is the next one
	top    int // rows above the chat and the Board
	titles int // the title row, -1 without one
	pick   int // first column of [m] in the title row, -1 when not shown
}

// frameLines composes the frame paint draws, with its cursor. With the chat
// open it splits the window: chat on the left, a rule, the Board on the right.
func (w *Workspace) frameLines(cols, rows int) ([]string, int, int) {
	if s := w.handShown(); s != nil {
		w.dock.docked.Store(false)
		w.dock.split.Store(nil)
		w.dock.strip.Store(nil)
		w.boardHits.set(nil)
		return s.handFrame(cols, rows)
	}
	chatW, boardW, _ := layout.SplitWidths(cols)
	if !w.nativeChatShown() || w.diffViewer.IsOpen() || w.homeThread() != nil || chatW < 1 || boardW < 1 {
		w.dock.docked.Store(false)
		w.dock.split.Store(nil)
		return w.frameLinesFull(cols, rows)
	}
	w.dock.docked.Store(true)
	w.mu.RLock()
	th := w.theme
	w.mu.RUnlock()
	v := boardVisual{theme: th}
	split := &splitFrame{chatW: chatW, titles: -1, pick: -1}
	var top []string
	if rows >= 2 {
		top = append(top, w.vitalsRow(th, cols))
	}
	if rows-len(top) >= 3 {
		split.titles = len(top)
		top = append(top, "")
	}
	split.top = len(top)
	rows -= len(top)

	// The Board's paint records what a click reaches from its own corner.
	w.boardHits.set(nil)
	w.dock.strip.Store(nil)
	right, cr, cc := w.frameLinesVitals(boardW, rows, true)
	w.boardHits.shift(len(top), chatW+1)
	left, lr, lc, focused := w.nativeChatFrame(th, chatW, rows)

	rule := v.boxVert()
	if th != nil {
		rule = th.Colorize(th.Border, rule)
	}
	if split.titles >= 0 {
		strip := w.monitorDockStrip()
		chat, at := w.chatTitle(strip, chatW)
		if at >= 0 && at+len("[m]") <= chatW {
			split.pick = at
		}
		top[split.titles] = v.sideTitle(focused, chat, chatW) + rule + v.sideTitle(!focused, boardDockTitle, boardW)
	}
	w.dock.split.Store(split)

	out := make([]string, rows)
	for i := range rows {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		out[i] = PadCell(l, chatW) + rule + PadCell(r, boardW)
	}
	out = append(top, out...)
	if focused {
		return out, lr + len(top), lc
	}
	return out, cr + len(top), cc + chatW + 1
}

// boardLayoutMode is the layout mode the Board paints with: Split while the
// chat holds the left of the window.
func (w *Workspace) boardLayoutMode() layout.Mode {
	if w.nativeChatShown() {
		return layout.Split
	}
	return layout.Home
}

// vitalsInStatus reports whether something outside the frame carries the
// vitals row. Marshal draws the whole screen, so nothing does.
func (w *Workspace) vitalsInStatus() bool { return false }

// boxVert is the rule between the chat and the Board.
func (v boardVisual) boxVert() string {
	if v.theme != nil && v.theme.BoxVert != "" {
		return v.theme.BoxVert
	}
	return "│"
}

// dockMarkerW is the width of the focus marker in front of each title. Both
// states are the same width, so the title and [m] do not move when focus does.
const dockMarkerW = 12

// dockFocusMarker is the words in front of a side's title: KEYS HERE on the
// side that has the keyboard, how to get it on the other.
func dockFocusMarker(active, unicode bool) string {
	if active {
		if unicode {
			return " ▶ KEYS HERE"
		}
		return " > KEYS HERE"
	}
	return " F11 to type"
}

// boardDockTitle is the Board's title beside the chat: how to reach the chat,
// and that typing here reaches it too.
const boardDockTitle = " BOARD  ·  F11 / Alt+← chat  ·  s: say it to the Marshal from here "

// sideTitle is one side's part of the title row.
func (v boardVisual) sideTitle(active bool, title string, width int) string {
	if !v.unicode() {
		title = strings.NewReplacer("·", ".", "←", "Left").Replace(title)
	}
	line := PadCell(Truncate(dockFocusMarker(active, v.unicode())+title, width), width)
	if active {
		return v.bold(v.fg("accent", line))
	}
	return v.fg("dim", line)
}

// chatTitle is the chat's title without the focus marker, laid out for a chat
// of width columns, and the column of the frame [m] starts at, -1 for none.
// It reads only snapshots already in memory.
func (w *Workspace) chatTitle(strip dockStrip, width int) (string, int) {
	w.mu.RLock()
	unicode := w.theme == nil || w.theme.Unicode
	w.mu.RUnlock()
	w.chat.mu.Lock()
	provider := w.chat.provider
	w.chat.mu.Unlock()
	qs, read := w.usageQuotas()
	title, at := dockStripTitle(dockStripFill(strip, provider, nil, qs, read), unicode, width, true)
	if at >= 0 {
		at += dockMarkerW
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

// shift moves every region: the Board painted them from its own corner.
func (m *boardHitMap) shift(rows, cols int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.hits {
		m.hits[i].row += rows
		m.hits[i].x0 += cols
		m.hits[i].x1 += cols
	}
}

// handleSplitKey takes what moves the keyboard between the chat and the
// Board: a click on either side, and Alt with the arrow toward the other one.
// A click on [m] opens the Marshal picker. While a question or an overlay is
// open it takes nothing: that one has the keys.
func (w *Workspace) handleSplitKey(ctx context.Context, event KeyEvent) bool {
	split := w.dock.split.Load()
	if split == nil || !w.nativeChatShown() || w.splitHeld() {
		return false
	}
	focused := w.nativeChatFocused()
	if event.Alt && event.Arrow {
		switch {
		case event.Type == KeyWordRight && focused:
			w.focusNativeChat(false)
			return true
		case event.Type == KeyWordLeft && !focused && !w.composing():
			w.focusNativeChat(true)
			return true
		}
		return false
	}
	if event.Type != KeyMouse || event.MouseRelease {
		return false
	}
	row, col := event.MouseRow-1, event.MouseColumn-1
	inChat := col < split.chatW
	switch event.MouseButton {
	case 64, 65:
		// The wheel scrolls the chat it is over, whoever has the keys.
		if inChat && row >= split.top {
			w.scrollNativeChat(3 * (1 - 2*(event.MouseButton-64)))
			return true
		}
		return false
	case 0:
	default:
		return false
	}
	switch {
	case row < split.top && row != split.titles || col == split.chatW:
		return false
	case row == split.titles && split.pick >= 0 && col >= split.pick && col < split.pick+len("[m]"):
		w.focusNativeChat(false)
		if w.boardVisible() {
			w.openMarshalPicker(ctx)
		}
		return true
	case inChat:
		w.focusNativeChat(true)
		return true
	}
	if focused {
		w.focusNativeChat(false)
	}
	// On the Board itself the click also does what it lands on.
	return row == split.titles
}

// splitHeld reports whether a question or an overlay has the keyboard.
func (w *Workspace) splitHeld() bool {
	return w.stopAsk.Load() || w.keyQuestionOpen() || w.interruptArmed ||
		w.palette.IsOpen() || w.boardHelp.Load() || w.diffViewer.IsOpen() ||
		w.completionOpen || w.marshalPickerOpen() || w.pickerOpen() ||
		w.inboxView.Inspecting() || w.inboxView.Confirming() || w.boardConfirmArmed()
}

func (w *Workspace) scrollNativeChat(lines int) {
	w.chat.mu.Lock()
	w.chat.view.Scroll(lines)
	w.chat.mu.Unlock()
}

// kickDock paints again after something the titles show has changed.
func (w *Workspace) kickDock() { w.requestRepaint() }

// laneMoved tells the Board follower a lane's reported status changed.
// It never blocks: one pending nudge covers any number of changes.
func (w *Workspace) laneMoved() {
	select {
	case w.laneNudge <- struct{}{}:
	default:
	}
}
