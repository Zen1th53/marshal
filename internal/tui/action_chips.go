package tui

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// The buttons over the message box: the two or three things the owner most
// likely wants now, one click each. They are the first of Actions, so Ctrl+K and
// Enter do the first of them.

const mostChips = 3

// actionChips picks the buttons of this moment. An action the Marshal named in
// [brackets] in its last answer comes first, when Marshal itself offers that
// action now: what a model writes only chooses among the owner's own actions.
func (w *Workspace) actionChips(c *consoleStatus, b vm.Board) []PaletteAction {
	all := w.allActions()
	rows := w.boardFunctions(c, b, all)
	var chips []PaletteAction
	add := func(more ...PaletteAction) {
		for _, a := range more {
			if !slices.ContainsFunc(chips, func(o PaletteAction) bool { return o.ID == a.ID }) {
				chips = append(chips, a)
			}
		}
	}
	id := func(ids ...string) []PaletteAction {
		var found []PaletteAction
		for _, id := range ids {
			if i := slices.IndexFunc(rows, func(a PaletteAction) bool { return a.ID == id }); i >= 0 {
				found = append(found, rows[i])
			}
		}
		return found
	}
	add(namedActions(c.lastAnswer(), offeredActions(rows, all))...)
	steps := nextSteps(rows)
	add(steps[:min(len(steps), 2)]...)
	if w.limitIsLow() {
		add(id("console.engine")...)
	}
	add(id("console.web")...)
	if len(steps) == 0 {
		add(id("console.sessions", "console.engine")...)
	}
	return chips[:min(len(chips), mostChips)]
}

var bracketed = regexp.MustCompile(`\[([^\[\]\n]{2,60})\]`)

// offeredActions are the Console's rows and the steps of every other task that
// can be done now; the rows have those of one task only.
func offeredActions(rows, all []PaletteAction) []PaletteAction {
	offered := slices.Clone(rows)
	for _, a := range all {
		if strings.HasPrefix(a.ID, "manual.") && strings.Contains(a.ID, "/") && !a.Disabled && !namedAgain(rows, a) {
			a.group, a.Shortcut = groupNow, ""
			offered = append(offered, a)
		}
	}
	return offered
}

// namedActions are the actions whose names stand in [brackets] in text.
func namedActions(text string, rows []PaletteAction) []PaletteAction {
	var named []PaletteAction
	for _, m := range bracketed.FindAllStringSubmatch(text, -1) {
		name := strings.Join(strings.Fields(m[1]), " ")
		if i := slices.IndexFunc(rows, func(a PaletteAction) bool {
			if a.ID == "console.quit" {
				return false
			}
			w, _ := wayOf("/marshal", strings.Fields(strings.TrimPrefix(a.Command, "/marshal")))
			return strings.EqualFold(a.Title, name) || strings.HasPrefix(a.ID, "manual.") && strings.EqualFold(w.label, name)
		}); i >= 0 {
			named = append(named, rows[i])
		}
	}
	return named
}

// lastAnswer is the text of the newest turn of the conversation on the screen.
func (c *consoleStatus) lastAnswer() string {
	t := c.thread
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.layout.Reply(console.ThreadScroll{})
}

// limitIsLow reports a limit of the Marshal's engine that is nearly used up, also
// after the owner chose to wait.
func (w *Workspace) limitIsLow() bool {
	s := w.v2CardState()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.low != nil || len(s.state.waiting) > 0
}

// chipRow paints the buttons that fit in one line of cols cells, and their
// places counted from the line's own row. The last buttons go first.
func (w *Workspace) chipRow(v boardVisual, c *consoleStatus, chips []PaletteAction, cols int) (string, []boardHit) {
	line, at := " ", 1
	var hits []boardHit
	for _, a := range chips {
		word := "[" + a.Title + "]"
		width := VisibleLen(word)
		if at+width+1 > cols {
			break
		}
		hits = append(hits, boardHit{kind: hitKey, x0: at, x1: at + width, id: "chip:" + a.ID, free: a.group != groupNow,
			to: func(ctx context.Context, _ KeyEvent) { clickCall.action(w, ctx, c, a) }})
		line += v.fg("accent", word) + "  "
		at += width + 2
	}
	if len(hits) == 0 {
		return "", nil
	}
	return PadCell(line, cols), hits
}

// pressAction runs the action a button named, when Marshal still offers it. The
// button has kept the wait of a question (pressKeyHit).
func (w *Workspace) pressAction(ctx context.Context, c *consoleStatus, a PaletteAction) {
	if w.mountedConsole() != c || c.actor != "owner" {
		return
	}
	all := w.allActions()
	rows := offeredActions(w.consoleFunctions(c, all), all)
	i := slices.IndexFunc(rows, func(now PaletteAction) bool { return now.ID == a.ID && now.Command == a.Command })
	if i < 0 {
		w.setOutput(upperFirst(a.Title)+" is not possible now: the work has moved on.", false)
		return
	}
	step, _, _ := strings.Cut(a.ID, "/")
	if oneOf(step, "manual.build", "manual.review", "manual.merge") || !w.askPaletteStop(KeyEvent{Type: KeyMouse}, rows[i]) {
		w.runPaletteAction(ctx, rows[i])
	}
}

// chipsFree reports whether the line over the message box belongs to the buttons:
// no question, list or first choice is open.
func (c *consoleStatus) chipsFree(w *Workspace, b vm.Board, asking, listing bool) bool {
	if asking || listing || b.Top.ChooseWorkMode || c.editor.Open || c.actor != "owner" || c.focus == nil || c.panels != nil && c.panels.Open() {
		return false
	}
	w.chatLine.mu.Lock()
	menu := w.chatLine.menu
	w.chatLine.mu.Unlock()
	return menu == menuNone && !w.completionOpen && !w.marshalPickerOpen() && w.noteLine() == "" && !w.usageAsked(b)
}

// besideCard leaves out the buttons whose answers the card on the screen has: the
// steps of the work belong to it.
func besideCard(chips []PaletteAction, card console.AttentionID) []PaletteAction {
	if card == (console.AttentionID{}) {
		return chips
	}
	return slices.DeleteFunc(slices.Clone(chips), func(a PaletteAction) bool {
		return a.group == groupNow || card.Kind == waitsWeb && a.ID == "console.web"
	})
}
