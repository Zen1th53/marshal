package tui

import (
	"context"
	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The Marshal picker (m) changes which model plans. Unlike the launch picker
// (board_picker.go) it is drawn mid-run as an overlay over the Board, the way
// help is: every installed provider with its live limit and whether it is busy,
// Enter to keep, ↑↓ or a click to change. Choosing a new Marshal never acts
// inside a step: it switches now when nothing is running, else it is queued and
// takes over when the step finishes (commands_marshal.go).

// pickerFor is the one overlay's configuration: the title it draws, the
// candidate rows (read once when it opened, never on the paint path), the
// provider marked "now" and the one marked "next", and what applies a choice.
// The Marshal picker (m) and the task-model picker (w, board_task_model.go)
// both fill it, so there is one overlay, one key handler and one mouse path.
// apply is called with the chosen provider, or "" when the picker is kept or
// cancelled (Esc, m); an out-of-limit row never reaches it.
type pickerFor struct {
	title   string
	cands   []pickerCand
	current string
	next    string
	apply   func(ctx context.Context, choice string)
	// own is the Marshal's own model and effort (marshal_own_model.go);
	// nil for a picker that has none (the task-model picker).
	own *pickerOwn
}

// marshalPickerState is the mid-run picker's state: the configuration read once
// when it opened and the cursor over its rows.
type marshalPickerState struct {
	mu     sync.Mutex
	open   bool
	cursor int
	cfg    pickerFor
	// note is the overlay's own line saying why the last choice was
	// refused; it is drawn inside the overlay, where the person looks.
	note string
}

// marshalPickerView is a frame's copy of the picker, read under the lock once
// and painted without it.
type marshalPickerView struct {
	open    bool
	cursor  int
	title   string
	cands   []pickerCand
	current string
	next    string
	note    string
	// own is a copy of the Marshal's own model and effort lines; nil when
	// the picker has none.
	own *pickerOwn
}

// boardMarshalCandidates reads the installed Marshal providers' limits when the
// picker opens. Tests replace it to inject a fixed candidate list.
var boardMarshalCandidates = (*Workspace).marshalCandidates

// boardRunCommand runs a command the way a Board key does. Tests replace it to
// record the one switch command the picker and the queue drain issue. It is
// assigned in init so its default does not form a package initialization cycle
// with runCommand.
var boardRunCommand func(w *Workspace, ctx context.Context, cmd string)

func init() {
	boardRunCommand = func(w *Workspace, ctx context.Context, cmd string) { w.runCommand(ctx, cmd) }
}

// marshalDisplayName is a provider's name as the picker and every switch
// message show it; the person works with the Marshal, not the CLI's id.
func marshalDisplayName(provider string) string {
	switch provider {
	case "codex":
		return "Codex"
	case "claude":
		return "Claude Code"
	case "agy":
		return "Antigravity"
	case "opencode":
		return "OpenCode"
	}
	return provider
}

// currentMarshalProvider is the provider the Marshal runs now: the session's
// when it has one, else the project's saved default.
func (w *Workspace) currentMarshalProvider() string {
	m := w.marshalSession()
	m.mu.Lock()
	p := m.provider
	m.mu.Unlock()
	if p == "" {
		p = project.SavedPlanner(w.providerRoot())
	}
	if !providerspec.CanBeMarshal(p) {
		return ""
	}
	return p
}

// queuedMarshalProvider is the provider waiting to take over when the current
// step finishes, or "" when none is queued.
func (w *Workspace) queuedMarshalProvider() string {
	m := w.marshalSession()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nextProvider
}

// clearQueuedMarshal cancels a queued switch; choosing the current Marshal does
// this.
func (w *Workspace) clearQueuedMarshal() {
	m := w.marshalSession()
	m.mu.Lock()
	m.nextProvider = ""
	m.mu.Unlock()
}

func (w *Workspace) marshalPickerOpen() bool {
	w.marshalPicker.mu.Lock()
	defer w.marshalPicker.mu.Unlock()
	return w.marshalPicker.open
}

func (w *Workspace) marshalPickerPaint() marshalPickerView {
	w.marshalPicker.mu.Lock()
	defer w.marshalPicker.mu.Unlock()
	cfg := w.marshalPicker.cfg
	var own *pickerOwn
	if cfg.own != nil {
		cp := *cfg.own
		own = &cp
	}
	return marshalPickerView{
		own:     own,
		open:    w.marshalPicker.open,
		cursor:  w.marshalPicker.cursor,
		title:   cfg.title,
		cands:   append([]pickerCand(nil), cfg.cands...),
		current: cfg.current,
		next:    cfg.next,
		note:    w.marshalPicker.note,
	}
}

// openPickerFor opens the overlay with cfg over the Board, the cursor on the
// row marked "now" when it is a candidate. The Marshal picker and the
// task-model picker both call it.
func (w *Workspace) openPickerFor(cfg pickerFor) {
	cursor := 0
	if cfg.current != "" {
		for i, c := range cfg.cands {
			if c.provider == cfg.current {
				cursor = i
				break
			}
		}
	}
	w.marshalPicker.mu.Lock()
	w.marshalPicker.open, w.marshalPicker.cfg, w.marshalPicker.cursor, w.marshalPicker.note = true, cfg, cursor, ""
	w.marshalPicker.mu.Unlock()
	w.requestRepaint()
}

// openMarshalPicker reads the installed providers and opens the picker over the
// Board. With a single installed provider there is nothing to change, so it
// says so instead; with none it says so too.
func (w *Workspace) openMarshalPicker(ctx context.Context) {
	if w.marshalMCPLaunchFailure() != "" {
		w.openChatFromBoard(ctx)
		return
	}
	cands := boardMarshalCandidates(w, ctx)
	switch len(cands) {
	case 0:
		if _, err := project.FindBinary("opencode"); err == nil {
			w.setOutput(providerspec.OpenCodeWorkerOnly, true)
			return
		}
		w.setOutput("No coding agent is installed.", true)
		return
	case 1:
		candidate := cands[0]
		if w.marshalOwn(ctx, candidate.provider).notApplicable == "" && candidate.provider == w.currentMarshalProvider() {
			// Nothing to change about who plans, but its own model and
			// effort are chosen here.
			break
		}
		w.setOutput(marshalDisplayName(candidate.provider)+" is the only installed provider that can be the Marshal. OpenCode is worker only.", true)
		return
	}
	w.openPickerFor(w.marshalPickerConfig(ctx, cands))
}

// marshalPickerConfig is the Marshal picker over cands: who plans, and the
// current Marshal's own model and effort.
func (w *Workspace) marshalPickerConfig(ctx context.Context, cands []pickerCand) pickerFor {
	own := w.newPickerOwn(ctx)
	return pickerFor{
		title:   " WHO PLANS? · OpenCode is worker only ",
		cands:   cands,
		current: w.currentMarshalProvider(),
		next:    w.queuedMarshalProvider(),
		apply:   func(ctx context.Context, choice string) { w.applyMarshalChoiceOwn(ctx, choice, own) },
		own:     own,
	}
}

func (w *Workspace) closeMarshalPicker() {
	w.marshalPicker.mu.Lock()
	w.marshalPicker.open, w.marshalPicker.cfg, w.marshalPicker.cursor, w.marshalPicker.note = false, pickerFor{}, 0, ""
	w.marshalPicker.mu.Unlock()
	w.requestRepaint()
}

// moveMarshalPicker moves the cursor and wraps at the ends.
func (w *Workspace) moveMarshalPicker(delta int) {
	w.marshalPicker.mu.Lock()
	if n := len(w.marshalPicker.cfg.cands); n > 0 {
		w.marshalPicker.cursor = ((w.marshalPicker.cursor+delta)%n + n) % n
	}
	w.marshalPicker.mu.Unlock()
	w.requestRepaint()
}

// handleMarshalPickerKey answers the Marshal picker while it is open: the
// arrows and j/k move the cursor, Enter applies the cursor row (or keeps on the
// current), 1..n move to the nth row (a click's or Marshal's own digit
// picks it at once), Esc and m keep the current
// Marshal. Other single keys are swallowed so the picker stays modal; function
// keys and Ctrl chords pass on.
func (w *Workspace) handleMarshalPickerKey(ctx context.Context, ev KeyEvent) bool {
	w.marshalPicker.mu.Lock()
	open, n, cur := w.marshalPicker.open, len(w.marshalPicker.cfg.cands), w.marshalPicker.cursor
	own := w.marshalPicker.cfg.own != nil
	w.marshalPicker.mu.Unlock()
	if !open {
		return false
	}
	switch {
	case ev.Type == KeyUp || ev.Type == KeyLeft || ev.Type == KeyRune && ev.Rune == 'k':
		w.moveMarshalPicker(-1)
		return true
	case ev.Type == KeyDown || ev.Type == KeyRight || ev.Type == KeyRune && ev.Rune == 'j':
		w.moveMarshalPicker(1)
		return true
	case ev.Type == KeyEsc, ev.Type == KeyRune && ev.Rune == 'm':
		w.keepPicker(ctx)
		return true
	case own && isRune(ev, 'r') && !ev.Burst:
		w.saveAndRestartPicker(ctx)
		return true
	case ev.Type == KeyEnter:
		w.applyPickerChoice(ctx, cur)
		return true
	case own && ev.Type == KeyRune && (ev.Rune == 'o' || ev.Rune == 'e'):
		// o and e stage the Marshal's own model and effort; Enter on the
		// current Marshal saves them.
		w.cycleMarshalOwn(ctx, ev.Rune == 'e')
		return true
	case ev.Type == KeyRune && ev.Rune >= '1' && ev.Rune <= '9':
		if i := int(ev.Rune - '1'); i < n {
			if !ev.At.IsZero() {
				// A digit read from the terminal only moves to its row:
				// Enter chooses, so "2 ta" typed here changes nothing.
				w.moveMarshalPicker(i - cur)
				return true
			}
			w.applyPickerChoice(ctx, i)
		}
		return true
	}
	return ev.Type == KeyRune
}

// keepPicker closes the picker without choosing a row (Esc, m) and lets its
// apply settle: the Marshal picker says it stays and cancels a queued switch,
// the task-model picker does nothing.
func (w *Workspace) keepPicker(ctx context.Context) {
	w.marshalPicker.mu.Lock()
	apply := w.marshalPicker.cfg.apply
	w.marshalPicker.mu.Unlock()
	w.closeMarshalPicker()
	if apply != nil {
		apply(ctx, "")
	}
}

// applyMarshalChoice is the Marshal picker's apply: keeping (or choosing the
// current Marshal) cancels a queued switch and says it stays, any other
// provider switches through pickMarshal.
func (w *Workspace) applyMarshalChoice(ctx context.Context, choice string) {
	if choice == "" || choice == w.currentMarshalProvider() {
		name := marshalDisplayName(w.currentMarshalProvider())
		if name == "" {
			name = "the current one"
		}
		w.clearQueuedMarshal()
		w.setOutput("The Marshal stays "+name+".", false)
		return
	}
	w.pickMarshal(ctx, choice)
}

// applyPickerChoice answers the ith row: an out-of-limit row cannot be chosen
// (the picker stays open), any other row closes the picker and settles through
// the configured apply.
func (w *Workspace) applyPickerChoice(ctx context.Context, i int) {
	w.marshalPicker.mu.Lock()
	if !w.marshalPicker.open || i < 0 || i >= len(w.marshalPicker.cfg.cands) {
		w.marshalPicker.mu.Unlock()
		return
	}
	cand := w.marshalPicker.cfg.cands[i]
	apply := w.marshalPicker.cfg.apply
	// Enter on the current Marshal with a staged model or effort saves
	// them and changes nothing about who plans, so its limit does not
	// stand in the way: the choice is for the next chat start.
	own := w.marshalPicker.cfg.own
	savesOwn := own != nil && own.changed() && cand.provider == w.marshalPicker.cfg.current
	if cand.out && !savesOwn {
		// The overlay stays open and says why on its own line; the footer
		// line under it is not where the person looks.
		w.marshalPicker.cursor = i
		w.marshalPicker.note = strings.TrimSpace(pickerRefusal(cand, time.Now()))
		w.marshalPicker.mu.Unlock()
		w.setOutput(w.marshalPickerNote(), true)
		w.requestRepaint()
		return
	}
	w.marshalPicker.mu.Unlock()
	w.closeMarshalPicker()
	if apply != nil {
		apply(ctx, cand.provider)
	}
}

// marshalPickerNote is the overlay's refusal line, "" when none.
func (w *Workspace) marshalPickerNote() string {
	w.marshalPicker.mu.Lock()
	defer w.marshalPicker.mu.Unlock()
	return w.marshalPicker.note
}

const restartPickerRow = "save-and-restart"

func (w *Workspace) saveAndRestartPicker(ctx context.Context) {
	w.marshalPicker.mu.Lock()
	cfg, i := w.marshalPicker.cfg, w.marshalPicker.cursor
	if !w.marshalPicker.open || cfg.own == nil || cfg.own.restartTarget == "" || i < 0 || i >= len(cfg.cands) || cfg.cands[i].provider != cfg.current {
		w.marshalPicker.mu.Unlock()
		return
	}
	if !cfg.own.changed() {
		provider, target := cfg.current, cfg.own.restartTarget
		w.marshalPicker.mu.Unlock()
		w.closeMarshalPicker()
		w.setOutput(w.restartForModel(ctx, provider, target), false)
		return
	}
	cfg.own.restart = true
	w.marshalPicker.mu.Unlock()
	w.applyPickerChoice(ctx, i)
}

// clickMarshalPicker applies the row a click reached, named by its provider.
func (w *Workspace) clickMarshalPicker(ctx context.Context, provider string) {
	if provider == restartPickerRow {
		w.saveAndRestartPicker(ctx)
		return
	}
	w.marshalPicker.mu.Lock()
	idx := -1
	for i, c := range w.marshalPicker.cfg.cands {
		if c.provider == provider {
			idx = i
			break
		}
	}
	w.marshalPicker.mu.Unlock()
	if idx >= 0 {
		w.applyPickerChoice(ctx, idx)
	}
}

// pickMarshal applies a chosen provider: it refuses one that is not installed,
// queues the switch while a step is running, and otherwise runs the one switch
// command.
func (w *Workspace) pickMarshal(ctx context.Context, provider string) {
	if provider == "opencode" {
		w.setOutput(providerspec.OpenCodeWorkerOnly, true)
		return
	}
	name := marshalDisplayName(provider)
	if _, err := project.FindBinary(provider); err != nil {
		w.setOutput(name+" is not installed. Install it, then choose Change the Marshal from Ctrl+K.", true)
		return
	}
	m := w.marshalSession()
	m.mu.Lock()
	busy := m.marshalStepLocked()
	if busy {
		m.nextProvider = provider
	}
	m.mu.Unlock()
	if busy {
		w.setOutput("The Marshal is in the middle of a step. "+name+" takes over when it finishes.", false)
		return
	}
	boardRunCommand(w, ctx, "/marshal model "+provider)
}

// applyQueuedMarshal drains a switch queued while a step was running. It runs
// after the step finishes (finishWithNativeTurn); if a new step has started it
// puts the choice back and waits for the next idle. An ordinary command still
// running would refuse the switch, so the choice also waits for that command
// to finish (runCommandFunc drains it again then).
func (w *Workspace) applyQueuedMarshal(ctx context.Context) {
	m := w.marshalSession()
	m.mu.Lock()
	p := m.nextProvider
	m.nextProvider = ""
	if (m.marshalStepLocked() || w.commandBusy.Load()) && p != "" {
		m.nextProvider = p
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	if p == "" {
		return
	}
	boardRunCommand(w, ctx, "/marshal model "+p)
}

// marshalPickerOverlay draws the picker in the overlay rect r, registering a
// click region over each row (id: provider). It mirrors help's box so the two
// overlays read the same.
func (v boardVisual) marshalPickerOverlay(r layout.Rect, view marshalPickerView) []string {
	w, h := r.W, r.H
	in := boxInset(w)
	inner := max(1, w-4-in)
	arrows := "↑↓"
	if !v.unicode() {
		arrows = "Up/Down"
	}
	var body []string
	for i, c := range view.cands {
		marker := "  "
		if i == view.cursor {
			marker = "▸ "
			if !v.unicode() {
				marker = "> "
			}
		}
		glyph := ""
		if g := v.pickerGlyph(c.provider); g != "" {
			glyph = g + " "
		}
		mark := ""
		switch c.provider {
		case view.current:
			mark = "now"
		case view.next:
			mark = "next"
		}
		figure := ""
		colour := ""
		switch {
		case c.out:
			figure = outFigure(c, v.now)
			colour = "failed"
		case c.provider == "opencode":
			figure = usage.LimitsNotReported
		case !c.known:
			// The launch picker's and vitals' word: the provider may still
			// be usable, so it is never "unavailable".
			figure = limitUnknown
		default:
			figure = pickerFigure(c)
			if c.age != "" {
				// An old reading is dimmed and dated, as vitals shows it.
				colour = "dim"
			}
		}
		row := marker + glyph + PadRight(marshalDisplayName(c.provider), 13) + " " + PadRight(mark, 4) + " " + figure
		busy := "   free"
		if c.busy {
			busy = "   busy"
		}
		// A model note that does not fit the row goes on rows of its own under
		// it, wrapped, so "/model select opencode <model>" is read whole.
		var noteRows []string
		if note := openCodeModelNote(c); note != "" {
			if VisibleLen(row+note+busy) <= inner {
				row += note
			} else {
				for _, p := range wrapWords(strings.TrimPrefix(note, " · "), max(1, inner-4)) {
					noteRows = append(noteRows, strings.Repeat(" ", 4)+p)
				}
			}
		}
		// Every row says whether a lane is running on it.
		row += busy
		coloured := row
		if colour != "" {
			coloured = v.fg(colour, row)
		}
		if i == view.cursor {
			coloured = v.bg("sel", coloured)
		}
		// The whole row is a click region that picks-and-applies it.
		v.hit(boardHit{row: r.Y + 1 + len(body), x0: r.X + 1 + in, x1: r.X + 1 + in + inner, kind: hitPicker, id: c.provider})
		body = append(body, coloured)
		for _, n := range noteRows {
			if colour != "" {
				n = v.fg(colour, n)
			}
			body = append(body, n)
		}
	}

	title := view.title
	if title == "" {
		title = " WHO PLANS? "
	}
	if view.note != "" {
		// Why the last choice was refused, inside the overlay.
		body = append(body, "", v.fg("failed", view.note))
	}
	if view.own != nil {
		lines := view.own.lines(view.onCurrent())
		if view.own.own.blocked() == "" {
			for i, key := range "oe" {
				y := 3 + len(body) + i
				if y < r.H {
					v.hit(boardHit{row: r.Y + y, x0: r.X + 1 + in, x1: r.X + w - 1, kind: hitPicker, id: view.current, action: key})
				}
			}
		}
		body = append(body, lines...)
		if view.onCurrent() && view.own.own.blocked() == "" && view.own.restartTarget != "" && len(body) < h-2 {
			v.hit(boardHit{row: r.Y + 1 + len(body), x0: r.X + 1 + in, x1: r.X + 1 + in + inner, kind: hitPicker, id: restartPickerRow})
			label := "  [r] Restart chat now with saved settings"
			if view.own.changed() {
				label = "  [r] Save and restart chat now"
			}
			body = append(body, label)
		}
	}
	return v.box(title, body, nil, view.hint(arrows), w, h)
}

// onCurrent reports whether the cursor is on the current Marshal's row.
func (view marshalPickerView) onCurrent() bool {
	return view.cursor >= 0 && view.cursor < len(view.cands) && view.cands[view.cursor].provider == view.current
}

// hint is the overlay's key line. It promises of Enter only what Enter does
// on the cursor's row (applyPickerChoice): on the current Marshal with a
// staged model or effort it saves them, whatever that row's limit; on any
// other row that is out of limit it does nothing, so it is not named.
func (view marshalPickerView) hint(arrows string) string {
	ownHint := ""
	savesOwn := false
	if view.own != nil {
		savesOwn = view.onCurrent() && view.own.changed()
		if view.own.own.blocked() == "" {
			ownHint = " · o model · e effort"
		}
	}
	rest := arrows + " or click change · 1-" + strconv.Itoa(len(view.cands)) + " pick · Esc keep" + ownHint
	switch {
	case savesOwn:
		return "Enter save model and effort · " + rest
	case view.cursor >= 0 && view.cursor < len(view.cands) && view.cands[view.cursor].out:
		// Enter cannot take a row that is out of limit: the hint never
		// promises it.
		return rest
	}
	return "Enter keep · " + rest
}

// A click on the model or the effort shows the values first: a second click there
// saves one. Keyboard changes still stage both fields until Enter.
func (w *Workspace) clickPickerSetting(ctx context.Context, h boardHit) {
	if h.id == "" || w.currentMarshalProvider() != h.id {
		return
	}
	effort := h.action == 'e'
	provider := marshalOwnProvider(h.id)
	own := w.marshalOwn(ctx, provider)
	if why := own.blocked(); why != "" {
		w.recordBoardCommandFailure("The Marshal's model and effort are unavailable: " + why)
		return
	}
	w.closeMarshalPicker()
	what := "model"
	if effort {
		what = "effort"
	}
	list := paletteList{title: own.name + " as the Marshal · " + what + " · next chat start", hint: "Click or Enter to save", empty: "no matching " + what}
	w.palette.OpenList(list, []PaletteAction{{Title: "Looking up models…", Disabled: true}})
	w.syncMouseMode()
	loading := w.palette.list
	load := func(ctx context.Context) {
		offer, err := askMarshalOffer(ctx, provider)
		values, now, def := offer.models, own.model, own.modelDefault
		if effort {
			values, now, def = offer.effortsFor(firstNonEmpty(own.model, own.prefModel)), own.effort, own.effortDefault
		}
		row := func(value, title string) PaletteAction {
			a := PaletteAction{ID: "own/" + what + "/" + value, Title: title}
			if value == now {
				a.Shortcut = "current"
			}
			a.Run = func(w *Workspace, ctx context.Context) {
				change := marshalOwnChange{model: &value, offer: &offer, bindProvider: true}
				if effort {
					change = marshalOwnChange{effort: &value, offer: &offer, bindProvider: true}
				}
				reply, _, err := w.commitMarshalOwn(ctx, provider, change)
				w.recordCommandResult("/marshal model", reply, err)
			}
			return a
		}
		rows := []PaletteAction{row("", "default: "+def)}
		for _, value := range values {
			rows = append(rows, row(value, value))
		}
		if err != nil {
			rows = []PaletteAction{{Title: err.Error(), Disabled: true}}
		}
		w.postUI(ctx, func() {
			if w.palette.list == loading {
				w.palette.SetActions(rows)
				w.requestRepaint()
			}
		})
	}
	if w.uiEvents == nil {
		load(ctx)
	} else {
		w.startBackground(ctx, load)
	}
}
