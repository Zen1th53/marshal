package tui

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// The Board's mouse is navigation and the way into a confirmation: a click
// selects, focuses, inspects or opens a view, and a click on an inbox action
// opens the same confirmation its key opens. The Console takes a click on the
// mode, on an answer of its card and on an action of the rework card directly,
// as the Web does.

// boardHitKind is what a click on a region reaches.
type boardHitKind string

const (
	// hitConsoleNext is the sign "N wait for you" of the Console's card: a
	// click shows the next one. hitConsoleAnswer is an answer of that card.
	hitConsoleNext   boardHitKind = "console-next"
	hitConsoleAnswer boardHitKind = "console-answer"
	hitConsoleStatus boardHitKind = "console-status"
	hitComposerRow   boardHitKind = "composer-row"
	hitCompletionRow boardHitKind = "completion-row"
	hitPlanner       boardHitKind = "planner"
	hitRework        boardHitKind = "rework"
	hitReviewChoice  boardHitKind = "review-choice"
	hitTask          boardHitKind = "task"  // a task row: select, then inspect
	hitLane          boardHitKind = "lane"  // a lane row or chip: focus, then show
	hitChip          boardHitKind = "chip"  // a header chip: its view
	hitInbox         boardHitKind = "inbox" // an inbox row, or one of its action buttons
	// hitInspect is a button of the inspector's action row: the key it
	// names, pressed in the inspector on that task.
	hitInspect boardHitKind = "inspect"
	hitStop    boardHitKind = "stop"
	// hitVerify is a provider on the first-use card: a click arms its
	// verify, which Enter runs.
	hitVerify boardHitKind = "verify"
	// hitNote is a background message in Activity: a click shows it
	// whole.
	hitNote boardHitKind = "note"
	// hitGate is an owner gate in the inbox (board_gates.go): its reply
	// button arms the reply, which Enter or a second click sends; its
	// details button opens the view the gate is about.
	hitGate boardHitKind = "gate"
	// hitGuard is the plan-only guard's entry in the inbox
	// (board_guard.go): undo arms, a second click or Enter runs it; keep
	// dismisses it.
	hitGuard boardHitKind = "guard"
	// hitAsk is a choice on an ask card (board_ask.go): a click sends that
	// choice's label to the Marshal chat and closes the card, as its key
	// does. There is no arm step.
	hitAsk boardHitKind = "ask"
	// hitRequirements is a region of the requirements card
	// (board_requirements.go): the Enter or e button, or a line row; a click
	// confirms, starts an edit, or edits that line, as the keys do.
	hitRequirements boardHitKind = "requirements"
	// hitQuota is a button of the all-providers-at-limit card
	// (board_quota.go): r arms auto-resume, s stops here.
	hitQuota boardHitKind = "quota"
	// hitChange is an action on a change card (board_change.go): a click
	// applies the change or keeps the current goal, as its key does.
	hitChange boardHitKind = "change"
	// hitPicker is a candidate on the launch Marshal picker (board_picker.go):
	// a click picks-and-confirms it. id is its index.
	hitPicker boardHitKind = "picker"
	// hitNext is a button on the "what next?" card (board_next.go): a click
	// does the same as its key — n starts the next goal, d opens the Verify
	// view, q quits.
	hitNext boardHitKind = "next"
	// hitAction is a button a painter draws for a registry action
	// (board_keymap.go): its id is the action's ID, and a click runs that
	// action the way its key would.
	hitAction     boardHitKind = "action"
	hitToolReason boardHitKind = "tool-reason"
	// hitPaletteRow is a visible row of the command palette (palette.go):
	// its id is the row's index in cp.filtered.
	hitPaletteRow boardHitKind = "palette"
	// hitKey is the general one: a painted place that stands for a key. A click
	// sends that key to the handler the key has (keyHit, pressKeyHit).
	hitKey boardHitKind = "key"
)

// boardHit is one clickable region of the last Board paint: frame row and
// the cells [x0, x1), both from zero.
type boardHit struct {
	planner     string
	review      *console.AttentionAnswer
	row, x0, x1 int
	index       int
	kind        boardHitKind
	id          string // task id, lane worker, chip name, inbox request key
	action      rune   // inbox: the key the button stands for, 0 for the row

	// hitKey only. key is what a click sends, and to is the handler that takes
	// it; without one the key goes the way of a pressed key. The painter records
	// the place only while that key would be taken, and to checks once more that
	// what it answers is still open. id names the question and the answer: a
	// place counts once it was on screen for a moment, so that the second click
	// of a double-click answers nothing. free is for a place that decides
	// nothing, such as a page or a file: it takes a click at once.
	key   KeyEvent
	to    func(context.Context, KeyEvent)
	free  bool
	since time.Time
}

// boardHitMap holds the regions of the frame on screen. The paint replaces
// it whole, so a click never reaches a row the screen no longer shows.
type boardHitMap struct {
	mu   sync.Mutex
	hits []boardHit
}

func (m *boardHitMap) set(hits []boardHit) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for i := range hits {
		switch h := &hits[i]; {
		case h.kind == hitKey && !h.free:
			h.since = m.shownSince(*h, now, now)
		case h.kind == hitConsoleAnswer:
			// The card itself has waited (consoleAttention.drawnAt).
			h.since = m.shownSince(*h, time.Time{}, now)
		}
	}
	m.hits = hits
}

// shownSince is when h came on screen, first if this is its first frame. It
// begins again when h takes the place of another answer or word.
func (m *boardHitMap) shownSince(h boardHit, first, now time.Time) time.Time {
	since := first
	for _, old := range m.hits {
		if old.kind != hitKey && old.kind != hitConsoleAnswer {
			continue
		}
		if old.kind == h.kind && old.id == h.id && old.action == h.action {
			since = old.since
		} else if old.row == h.row && old.x0 < h.x1 && h.x0 < old.x1 {
			return now
		}
	}
	return since
}

// at is the region under the cell; a button wins over the row it sits on.
func (m *boardHitMap) at(row, col int) (boardHit, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var found boardHit
	ok := false
	for _, h := range m.hits {
		if h.row == row && col >= h.x0 && col < h.x1 {
			if !ok || h.action != 0 || h.kind == hitKey {
				found, ok = h, true
			}
		}
	}
	return found, ok
}

// beside reports whether row is the one that holds the answers whose id starts so,
// or the next one, where a narrow window goes on with their question.
func (m *boardHitMap) beside(id string, row int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(m.hits, func(h boardHit) bool {
		return h.kind == hitKey && strings.HasPrefix(h.id, id) && (row == h.row || row == h.row+1)
	})
}

// hit records a region on the paint in progress.
func (v boardVisual) hit(h boardHit) {
	if v.hits != nil && h.x1 > h.x0 {
		*v.hits = append(*v.hits, h)
	}
}

// boardMouseWanted reports whether the Board reads the mouse: while it is
// on screen with nothing over it that takes the mouse itself. The palette is
// drawn over the Board and its rows are clickable, so it does not turn the
// mouse off. The diff viewer owns the whole screen and has its own places.
func (w *Workspace) boardMouseWanted() bool {
	return w.boardVisible()
}

// keyHit is the place of a key under a press of the left button.
func (w *Workspace) keyHit(event KeyEvent) (boardHit, bool) {
	if event.Type != KeyMouse || event.MouseButton != 0 || event.MouseRelease ||
		!w.boardVisible() || w.handShown() != nil {
		return boardHit{}, false
	}
	h, ok := w.boardHits.at(event.MouseRow-1, event.MouseColumn-1)
	return h, ok && h.kind == hitKey
}

// pressKeyHit sends the key of a clicked place to its handler. The place has
// kept the wait of a question, so the key itself does not wait again.
func (w *Workspace) pressKeyHit(ctx context.Context, h boardHit, event KeyEvent) (exit bool) {
	w.countKey(event)
	if !h.free && !event.At.IsZero() && event.At.Sub(h.since) < handCardSettles {
		return false
	}
	if h.to == nil {
		return w.handleTerminalKey(ctx, h.key)
	}
	h.to(ctx, h.key)
	if w.commandExitRequested() {
		w.clearTerminal()
		return true
	}
	w.renderFullView()
	return false
}

// handleBoardMouse is a click on the Board. It returns false for anything
// that is not the Board's: a mouse report with the Board hidden. Over the diff
// viewer the wheel goes through the hunks and nothing below it is reached.
func (w *Workspace) handleBoardMouse(ctx context.Context, event KeyEvent) bool {
	if event.Type != KeyMouse || !w.boardVisible() {
		return false
	}
	if w.diffViewer.IsOpen() {
		switch event.MouseButton {
		case 64:
			w.diffViewer.HandleKey(KeyEvent{Type: KeyUp})
		case 65:
			w.diffViewer.HandleKey(KeyEvent{Type: KeyDown})
		}
		return true
	}
	// The palette is drawn over the Board: it takes the wheel and the click
	// itself, so it is handled before the Board's own "left press only" rule.
	if w.palette.IsOpen() {
		return w.handlePaletteMouse(ctx, event)
	}
	if event.MouseButton == 0 && !event.MouseRelease && w.consolePointer(ctx, event, false) {
		return true
	}
	if w.completionOpen {
		return false
	}
	// Only a left press acts; releases, other buttons and the wheel are
	// the Board's to ignore, so they never reach the composer.
	if event.MouseRelease || event.MouseButton != 0 {
		return true
	}
	// A click during the opening animation (P2-03) ends it, as any key does.
	if w.openingAnimating() && !w.answerWaitsForOwner() {
		w.endOpening()
		return true
	}
	if w.boardHelp.Load() {
		// A click closes help; one that lands on a help line naming a runnable
		// key also runs that action, as pressing the key would. A KeyConfirm
		// key only opens its confirmation, so the mouse still never decides.
		w.boardHelp.Store(false)
		if h, ok := w.boardHits.at(event.MouseRow-1, event.MouseColumn-1); ok && h.kind == hitAction {
			w.runBoardAction(ctx, h.id)
		}
		return true
	}
	h, ok := w.boardHits.at(event.MouseRow-1, event.MouseColumn-1)
	if ok && h.kind == hitToolReason {
		if c := w.mountedConsole(); c != nil && c.focus != nil && w.consoleShownFree() && !w.consoleAsking() && !w.inboxView.Confirming() {
			a := &c.attention
			a.sync(c.focused, event)
			if a.dock.FocusReason(h.id) {
				w.consoleTakeKeys(ctx, c)
				c.focused = true
				w.requestRepaint()
			}
		}
		return true
	}
	if ok && h.kind == hitRework {
		if c := w.homeConsoleStatus(); c != nil && c == w.consoleMount && w.consoleShownFree() {
			a := &c.attention
			if key, ok := strings.CutPrefix(h.id, a.drawn.Revision+":"); ok {
				a.event = event
				a.dock.ClickRework(a.drawn, key)
			}
		}
		return true
	}
	if ok && h.kind == hitReviewChoice && h.review != nil {
		c := w.homeConsoleStatus()
		if c != nil && c.actor == "owner" && c == w.consoleMount && w.consoleShownFree() && !w.consoleAsking() && !w.inboxView.Confirming() && c.attention.dock.Target() == h.review.ID && c.attention.dock.Offers(h.review.Choice.Key) {
			if result := c.attention.submit(*h.review); result.Feedback != "" {
				w.memoryAnswer(result.Feedback, true)
			}
		}
		return true
	}
	// The hint bar's lead for the confirmation, picker or composer that has
	// the keyboard is that owner's own key (board_hints.go); it acts even
	// where every other click is held back below.
	if ok && h.kind == hitAction && hintHoldsKeyboard(h.id) {
		w.runBoardAction(ctx, h.id)
		return true
	}
	if ok && h.kind == hitPlanner && !w.inboxView.Confirming() {
		if c := w.mountedConsole(); c != nil {
			dock := &c.attention.dock
			if target := dock.Target(); target.Revision == h.planner {
				dock.Choose(target, h.id)
			}
		}
		return true
	}
	// The card stands above the message box, so a draft in it stays as it is.
	if ok && (h.kind == hitConsoleNext || h.kind == hitConsoleAnswer) {
		w.clickConsoleCard(h, event)
		return true
	}
	// A confirmation in progress, or a command being typed, keeps the
	// keyboard: a click must not move the decision under it.
	if w.inboxView.Confirming() || w.composing() {
		return true
	}
	// The mid-run Marshal picker is an overlay: a click on a row picks and
	// applies it, a click anywhere else closes it (choosing is reversible and
	// never acts mid-step, so a click may decide here).
	if w.marshalPickerOpen() {
		if ok && h.kind == hitPicker {
			if h.action != 0 {
				w.clickPickerSetting(ctx, h)
			} else {
				w.clickMarshalPicker(ctx, h.id)
			}
		} else {
			w.closeMarshalPicker()
		}
		return true
	}
	if !ok {
		return true
	}
	// The launch screen is modal and has nothing to click.
	if w.pickerOpen() {
		return true
	}
	w.mu.RLock()
	p := w.state.Marshal
	w.boardUI.ack, w.boardUI.ackSeq = w.state.LastOutput, w.outputSeq.Load()
	w.mu.RUnlock()
	if p == nil {
		p = &MarshalPanel{}
	}
	ui := &w.boardUI
	items := w.boardInbox()
	w.inboxView.Update(items)
	focus := ui.pane(len(items) > 0)
	switch h.kind {
	case hitTask:
		if !slices.ContainsFunc(p.Board.Tasks, func(t boardmodel.TaskRow) bool { return t.ID == h.id }) {
			return true
		}
		ui.focus, ui.task = layout.Tasks, h.id
	case hitLane:
		if !slices.ContainsFunc(p.Board.Lanes, func(l boardmodel.Lane) bool { return l.Worker == h.id }) {
			return true
		}
		again := focus == layout.Lanes && ui.lane == h.id
		ui.focus, ui.lane = layout.Lanes, h.id
		if again {
			// A click on the focused lane shows its worker, as Enter does.
			w.enterLane(p.Board)
		}
	case hitChip:
		w.openChip(h.id)
	case hitStop:
		w.dropDecisionFocus()
		w.boardUI.focus = layout.Inbox
		w.handleBoardKey(KeyEvent{Type: KeyEnter})
	case hitVerify:
		w.armFirstUseVerify(h.id)
	case hitV2Key:
		// A v2 card's button presses the key it names (boardv2_mouse.go).
		w.clickV2Key(ctx, h.id)
	case hitNote:
		if id, err := strconv.Atoi(h.id); err == nil {
			w.openNote(id)
		}
	case hitGate:
		w.clickGate(h.id, h.action)
	case hitGuard:
		w.clickGuard(h.action)
	case hitAsk:
		if i, err := strconv.Atoi(h.id); err == nil {
			w.answerAsk(i)
		}
	case hitRequirements:
		w.clickRequirements(h.id)
	case hitQuota:
		w.clickQuota(h.action)
	case hitChange:
		w.clickChange(h.id)
	case hitNext:
		w.clickNext(h.id)
	case hitInspect:
		// The same paths the inspector's keys take: a decision button
		// opens the inbox's confirmation, never decides; o shows the pane.
		if h.action == 'o' {
			w.inspectorWorker(h.id)
		} else {
			w.inspectorDecision(h.id, h.action)
		}
	case hitAction:
		// A registry button runs its action the one way its key does.
		w.runBoardAction(ctx, h.id)
	case hitInbox:
		want := slices.IndexFunc(items, func(it boardmodel.InboxItem) bool { return it.Request.Key() == h.id })
		if want < 0 {
			return true
		}
		cur := slices.IndexFunc(items, func(it boardmodel.InboxItem) bool { return it.Request.Key() == w.inboxView.Selected() })
		if cur >= 0 && cur != want {
			w.inboxView.Move(want - cur)
		}
		ui.focus = layout.Inbox
		if h.action != 0 {
			// The button opens the confirmation; Enter in it decides.
			w.inboxView.Begin(h.action)
		}
	}
	return true
}

// handlePaletteMouse is a mouse report while the command palette is open over
// the Board. Console lists run a row on the first press. The classic Board
// keeps its select-then-run behavior.
func (w *Workspace) handlePaletteMouse(ctx context.Context, event KeyEvent) bool {
	// The wheel moves the selection by one, like ↑/↓.
	switch event.MouseButton {
	case 64:
		w.palette.HandleKey(KeyEvent{Type: KeyUp})
		return true
	case 65:
		w.palette.HandleKey(KeyEvent{Type: KeyDown})
		return true
	}
	// Beyond the wheel only a left press acts; releases and other buttons
	// are ignored so they never reach the composer.
	if event.MouseRelease || event.MouseButton != 0 {
		return true
	}
	h, ok := w.boardHits.at(event.MouseRow-1, event.MouseColumn-1)
	if !ok || h.kind != hitPaletteRow {
		// A click outside the box closes the palette, as Esc does.
		w.palette.Close()
		return true
	}
	i, err := strconv.Atoi(h.id)
	if err != nil {
		return true
	}
	if i < 0 || i >= len(w.palette.filtered) {
		return true
	}
	if w.mountedConsole() != nil || w.palette.list != nil {
		w.palette.Select(i)
	}
	if w.palette.Selected() == i {
		// A click on the selected row runs it the one way Enter does.
		if action, run := w.palette.HandleKey(KeyEvent{Type: KeyEnter}); run && action != nil && !w.askPaletteStop(event, *action) {
			w.runPaletteAction(ctx, *action)
		}
		return true
	}
	// A first click only selects the row; a second click on it runs it.
	w.palette.Select(i)
	return true
}

// boardChipViews maps the header chips that stand for a body view to the
// key that opens it.
var boardChipViews = map[string]rune{"health": '4', "host": 'h'}

// openChip opens what a header chip stands for: its view, or the Board with
// the pane it counts focused.
func (w *Workspace) openChip(name string) {
	ui := &w.boardUI
	if r, ok := boardChipViews[name]; ok {
		if !w.switchBodyView(KeyEvent{Type: KeyRune, Rune: r}) {
			w.setOutput("That view has nothing to read in this session.", true)
		}
		return
	}
	var pane layout.PaneID
	switch name {
	case "inbox":
		pane = layout.Inbox
	case "lanes":
		pane = layout.Lanes
	case "run", "state", "done", "brand":
		pane = layout.Tasks
	default:
		return
	}
	w.closeBodyViews()
	ui.focus = pane
}

// boardClickableChips are the header chips a click acts on; the rest
// (clock) is read-only and record no region.
func boardChipClickable(name string) bool {
	switch name {
	case "inbox", "lanes", "run", "state", "done", "brand":
		return true
	}
	_, ok := boardChipViews[name]
	return ok
}
