package tui

import (
	"context"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/viewdata"
)

// boardHints is the hint bar of one paint: registry IDs in display order,
// the lead the first matching state rule gives and then the tail, only the
// actions that can run now. footerSpans renders each as its first key and
// its Hint, a button for the action.
func (w *Workspace) boardHints(v boardVisual) []string {
	if w.launchBlocked() {
		// The Blocked screen takes only r, q and help.
		return w.availableHints([]string{"launch.retry", "launch.help"})
	}
	var lead []string
	// Rules 1-3 hold the keyboard: any other key cancels the confirmation,
	// moves in the picker or is typed, so the tail's keys do not act there.
	tail := true
	inView := v.hostView || v.memView || v.provView || v.verView || v.secView || v.planView || v.archView
	switch {
	case w.boardConfirmArmed(): // 1: an armed confirmation
		lead, tail = []string{"confirm.enter", "confirm.cancel"}, false
	case w.noProviderScreen(): // 2: nothing to choose, only install, check, go on
		return w.availableHints([]string{"picker.recheck", "picker.board", "picker.quit"})
	case w.pickerOpen() || w.marshalPickerOpen(): // 2: a picker
		lead, tail = []string{"picker.use", "picker.choose", "picker.keep"}, false
	case w.composing(): // 3: typing
		lead, tail = []string{"typing.send", "typing.cancel"}, false
	case inView: // 10: a body view's own keys
		lead = v.viewHints()
	default: // the home screen's keys
		lead = []string{"home.chat", "task.retry", "home.web", "marshal.say"}
	}
	out := lead
	if tail {
		out = append(slices.Clone(lead), "palette")
		if v.docked || w.nativeChatShown() {
			out = append(out, "marshal.chat")
		}
	}
	return w.availableHints(out)
}

// viewHints is rule 10: the open body view's keys, the ones its footer has
// always shown.
func (v boardVisual) viewHints() []string {
	switch {
	case v.viewNoRun && (v.verView || v.secView || v.planView):
		return []string{"view.leave", "marshal.say"}
	case v.hostView:
		return []string{"view.scroll", "view.leave"}
	case v.memView:
		return []string{"view.select", "memory.keep", "memory.reject", "memory.confirm", "memory.evidence", "memory.page", "view.leave"}
	case v.provView:
		return []string{"view.select", "providers.verify", "view.leave"}
	case v.verView:
		return []string{"view.select", "verify.return", "view.leave"}
	case v.secView:
		return []string{"view.select", "security.allow", "security.deny", "view.leave"}
	case v.planView:
		return []string{"view.select", "plan.open", "view.leave"}
	case v.archView:
		return []string{"arch.open", "view.leave"}
	}
	return nil
}

// availableHints keeps the ids whose action can run now, each once.
func (w *Workspace) availableHints(ids []string) []string {
	var out []string
	for _, id := range ids {
		k, ok := boardAction(id)
		if !ok || slices.Contains(out, id) {
			continue
		}
		if run, _ := k.available(w); run {
			out = append(out, id)
		}
	}
	return out
}

// hintHoldsKeyboard reports whether id is a lead of rules 1-3: a hint for the
// confirmation, picker or composer that has the keyboard. A click on one
// reaches it even while that keyboard owner swallows other clicks, and the
// footer shows these beside the status line.
func hintHoldsKeyboard(id string) bool {
	return strings.HasPrefix(id, "confirm.") || strings.HasPrefix(id, "picker.") || strings.HasPrefix(id, "typing.")
}

// hintKey is how the hint bar writes a row's key: the first of its Keys,
// "⏎" for Enter ("Enter" in ASCII), "esc", "^X" for a Ctrl key, and the keys
// of one alternative joined by "/" ("j k" is "j/k").
func (v boardVisual) hintKey(keys string) string {
	first, _, _ := strings.Cut(keys, "  ")
	switch {
	case first == "Enter":
		if v.unicode() {
			return "⏎"
		}
		return "Enter"
	case first == "Esc":
		return "esc"
	case first == "↑↓" && !v.unicode():
		return "Up/Dn"
	case strings.HasPrefix(first, "Ctrl+"):
		return "^" + strings.TrimPrefix(first, "Ctrl+")
	}
	return strings.ReplaceAll(first, " ", "/")
}

// boardConfirmArmed reports whether a confirmation waits for Enter: a stuck
// task's retry, the guard's undo, an owner gate's reply, a first-use verify
// or an inbox decision.
func (w *Workspace) boardConfirmArmed() bool {
	g := &w.guard
	g.mu.Lock()
	guard := g.alert != nil && g.armed
	g.mu.Unlock()
	return guard || w.gateArmed() != "" || w.inboxView.Confirming()
}

// firstUseBoard reports whether the first-use card is on screen: the Board
// with no run, not blocked.
func (w *Workspace) firstUseBoard() bool {
	return w.boardVisible() && w.marshalPanel() == nil && !w.launchBlocked()
}

// pressing is a Run that presses ev through the path a keypress takes, so a
// click on the hint does exactly what its key does.
func pressing(ev KeyEvent) func(*Workspace, context.Context) {
	return func(w *Workspace, ctx context.Context) { w.handleTerminalKey(ctx, ev) }
}

// boardHintKeymap is the hint bar's own rows: one per key and label a state
// rule shows that no key row of boardKeymap writes that way. They are
// listed only, so help, the palette and the keymap tests never see them;
// boardAction finds them, and a click runs their Run. It is filled in init:
// a Run reaches handleTerminalKey, which reaches boardAction, so a literal
// would be an initialization cycle.
var boardHintKeymap []boardKey

func init() {
	confirmWhy := reason("Nothing is waiting for Enter.")
	noProvider := (*Workspace).noProviderScreen
	pickerOpen := func(w *Workspace) bool { return !w.noProviderScreen() && (w.pickerOpen() || w.marshalPickerOpen()) }
	composing := func(w *Workspace) bool { return w.composing() }
	anyView := func(w *Workspace) bool { return w.anyBodyView() }
	viewWhy := reason("No view is open.")
	mem := func(w *Workspace) bool { return w.memView.Load() }
	memWhy := reason("Open the Memory view first.")
	memCandidate := func(w *Workspace) bool { candidate, _ := w.memSelection(); return w.memView.Load() && candidate }
	memAwaiting := func(w *Workspace) bool { _, awaiting := w.memSelection(); return w.memView.Load() && awaiting }
	memCandidateWhy := reason("Select a candidate in REVIEW QUEUE first.")
	sec := func(w *Workspace) bool { return w.secView.Load() }
	secWhy := reason("Open the Security view first.")
	row := func(id, keys, hint string, when func(*Workspace) bool, why func(*Workspace) string, run func(*Workspace, context.Context)) boardKey {
		return boardKey{Group: "HINT", Keys: keys, Hint: hint, Listed: true, Class: KeyOpen, ID: id, When: when, Why: why, Run: run}
	}
	boardHintKeymap = []boardKey{
		// Rule 1. Enter decides, so a click on it only says so: a click
		// never decides. Esc cancels, the key's own path.
		row("confirm.enter", "Enter", "confirm", (*Workspace).boardConfirmArmed, confirmWhy, func(w *Workspace, _ context.Context) {
			w.setOutput("Press Enter to confirm; a click never confirms.", false)
		}),
		row("confirm.cancel", "Esc", "cancel", (*Workspace).boardConfirmArmed, confirmWhy, pressing(KeyEvent{Type: KeyEsc})),
		// Rule 2. The launch picker must be answered, so only the Marshal
		// and task pickers keep on Esc.
		row("picker.recheck", "r", "check again", noProvider, reason("No install screen is open."), pressing(KeyEvent{Type: KeyRune, Rune: 'r'})),
		row("picker.board", "Enter", "board", noProvider, reason("No install screen is open."), pressing(KeyEvent{Type: KeyEnter})),
		row("picker.quit", "q", "quit", noProvider, reason("No install screen is open."), pressing(KeyEvent{Type: KeyRune, Rune: 'q'})),
		row("picker.use", "Enter", "use", pickerOpen, reason("No picker is open."), pressing(KeyEvent{Type: KeyEnter})),
		row("picker.choose", "↑↓", "choose", pickerOpen, reason("No picker is open."), pressing(KeyEvent{Type: KeyDown})),
		row("picker.keep", "Esc", "keep", (*Workspace).marshalPickerOpen, reason("No picker that keeps on Esc is open."), pressing(KeyEvent{Type: KeyEsc})),
		// Rule 3.
		row("typing.send", "Enter", "send", composing, reason("Nothing is being typed."), pressing(KeyEvent{Type: KeyEnter})),
		row("typing.cancel", "Esc", "cancel", composing, reason("Nothing is being typed."), pressing(KeyEvent{Type: KeyEsc})),
		// Rule 10: a body view's keys, each its key's own path.
		row("view.scroll", "j k", "scroll", anyView, viewWhy, nil),
		row("view.select", "j k", "select", anyView, viewWhy, nil),
		row("view.leave", "Esc", "board", anyView, viewWhy, pressing(KeyEvent{Type: KeyEsc})),
		// keep and reject act on a candidate; a record awaiting the owner's
		// confirmation takes only a, so r is not offered there.
		row("memory.keep", "a", "keep", memCandidate, memCandidateWhy, pressing(KeyEvent{Type: KeyRune, Rune: 'a'})),
		row("memory.reject", "r", "reject", memCandidate, memCandidateWhy, pressing(KeyEvent{Type: KeyRune, Rune: 'r'})),
		row("memory.confirm", "a", "confirm", memAwaiting, reason("Select a record awaiting your confirmation first."), pressing(KeyEvent{Type: KeyRune, Rune: 'a'})),
		row("memory.evidence", "i", "evidence", mem, memWhy, pressing(KeyEvent{Type: KeyRune, Rune: 'i'})),
		row("memory.page", "PgDn", "scroll", mem, memWhy, pressing(KeyEvent{Type: KeyPgDn})),
		row("verify.return", "x", "return unsupported", func(w *Workspace) bool { return w.verView.Load() }, reason("Open the Verify view first."), pressing(KeyEvent{Type: KeyRune, Rune: 'x'})),
		row("security.allow", "a", "allow for run", sec, secWhy, pressing(KeyEvent{Type: KeyRune, Rune: 'a'})),
		row("security.deny", "d", "deny", sec, secWhy, pressing(KeyEvent{Type: KeyRune, Rune: 'd'})),
		row("plan.open", "Enter", "inspect", func(w *Workspace) bool { return w.planView.Load() }, reason("Open the Plan view first."), pressing(KeyEvent{Type: KeyEnter})),
		// The Blocked screen's r and its [r] button.
		row("launch.retry", "r", "retry", (*Workspace).launchBlocked, reason("Nothing is blocked."), pressing(KeyEvent{Type: KeyRune, Rune: 'r'})),
		row("launch.help", "?", "help", (*Workspace).launchBlocked, reason("Nothing is blocked."), pressing(KeyEvent{Type: KeyRune, Rune: '?'})),
	}
	// These actions dispatch directly from both the palette and clickable help.
	for i := range boardKeymap {
		switch boardKeymap[i].ID {
		case "command.line":
			boardKeymap[i].Run = pressing(KeyEvent{Type: KeyRune, Rune: '/'})
		case "view.verify":
			boardKeymap[i].Run = func(w *Workspace, _ context.Context) { w.openVerifyView() }
		case "view.security":
			boardKeymap[i].Run = func(w *Workspace, _ context.Context) { w.openSecurityView() }
		case "fkey.mcp":
			boardKeymap[i].Run = (*Workspace).showMCPFailure
		case "marshal.chat":
			boardKeymap[i].Run = pressing(KeyEvent{Type: KeyF11})
		case "palette":
			boardKeymap[i].Run = pressing(KeyEvent{Type: KeyCtrlK})
		}
	}
}

// hintGap is the cells between two hints of the footer.
const hintGap = 3

// hintItem is one hint of the bar as the footer writes it: the action's
// registry id, its key and its label.
type hintItem struct{ id, key, hint string }

// fitHints shortens the hint bar to fit w cells after used cells of note, by
// one rule: the state's lead actions, "space actions" and "? help" stay
// longest. It drops the tail's optional items (Marshal, chat) from the end
// first, then shortens every label to its first word ("say what to build"
// is "say"), then drops the lead's items from the end but its first and a
// view's "esc board", and only then "space actions", the first lead item
// and, last, "? help". Each hint takes its key, a space, its label and three
// cells after it.
func fitHints(items []hintItem, used, w int) []hintItem {
	fits := func(list []hintItem) bool {
		n := used
		for _, it := range list {
			n += VisibleLen(it.key) + 1 + VisibleLen(it.hint) + hintGap
		}
		return n <= w
	}
	out := slices.Clone(items)
	lead := slices.IndexFunc(out, func(it hintItem) bool { return it.id == "palette" })
	if lead < 0 {
		lead = len(out)
	}
	// drop removes, from the end, the items keep does not keep until the
	// bar fits.
	drop := func(keep func(i int, id string) bool) {
		for i := len(out) - 1; i >= 0 && !fits(out); i-- {
			if !keep(i, out[i].id) {
				out = slices.Delete(out, i, i+1)
				if i < lead {
					lead--
				}
			}
		}
	}
	// 1: the tail's optional items, from the end.
	drop(func(i int, id string) bool { return i < lead || id == "palette" || id == "help" })
	// 2: every label to its first word.
	if !fits(out) {
		for i := range out {
			out[i].hint, _, _ = strings.Cut(out[i].hint, " ")
		}
	}
	// 3: the lead's items from the end, its first and the way out kept.
	drop(func(i int, id string) bool { return i == 0 || i >= lead || id == "view.leave" })
	// 4: "space actions", then the first lead item; "? help" goes last.
	drop(func(_ int, id string) bool { return id != "palette" })
	drop(func(_ int, id string) bool { return id == "help" })
	return out
}

// memSelection reports whether the Memory view's selection is a candidate
// waiting review or a record awaiting the owner's confirmation.
func (w *Workspace) memSelection() (candidate, awaiting bool) {
	w.mem.mu.Lock()
	defer w.mem.mu.Unlock()
	if w.mem.selected == "" {
		return false, false
	}
	o := w.mem.snap.Overview
	if slices.ContainsFunc(o.ReviewQueue, func(it viewdata.MemoryReviewQueueItem) bool { return it.ID == w.mem.selected }) {
		return true, false
	}
	_, awaiting = memoryConfirmItem(o, w.mem.selected)
	return false, awaiting
}
