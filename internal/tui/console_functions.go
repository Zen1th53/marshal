package tui

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// consoleListOwner is the Console while Actions (Ctrl+K) and Keys (?) belong
// in its own frame, a waiting card or not; nil leaves them to the Board.
func (w *Workspace) consoleListOwner() *consoleStatus {
	c := w.mountedConsole()
	if c == nil || c.focus == nil || !w.onBoardHome() || w.pickerOpen() || w.inboxView.Confirming() || w.launchBlocked() || w.openingAnimating() {
		return nil
	}
	return c
}

// consoleListOpen reports whether the Console draws an open list now. A
// command's own rows (/sessions) stay in the box they have.
func (w *Workspace) consoleListOpen() bool {
	if w.consoleListOwner() == nil {
		return false
	}
	return w.palette.IsOpen() && w.palette.list == nil || !w.palette.IsOpen() && w.boardHelp.Load()
}

// consoleFunctions are all actions of the Console in plain words: only what can
// run now, in the groups of action_menu.go. Typing searches every other action
// too.
func (w *Workspace) consoleFunctions(c *consoleStatus, all []PaletteAction) []PaletteAction {
	return w.boardFunctions(c, w.boardV2(), all)
}

func (w *Workspace) boardFunctions(c *consoleStatus, b vm.Board, all []PaletteAction) []PaletteAction {
	var rows []PaletteAction
	group := groupChange
	add := func(a PaletteAction, title, hint string) {
		a.Title, a.Shortcut, a.Core, a.group = title, hint, false, group
		rows = append(rows, a)
	}
	find := func(id string) (PaletteAction, bool) {
		i := slices.IndexFunc(all, func(a PaletteAction) bool { return a.ID == id && !a.Disabled })
		if i < 0 {
			return PaletteAction{}, false
		}
		return all[i], true
	}
	if c.actor == "owner" {
		add(PaletteAction{ID: "console.settings", Command: "/marshal settings"}, "Settings", "")
		group = groupOpen
		add(PaletteAction{ID: "console.sessions", Command: "/sessions"}, "Conversations", "")
		add(PaletteAction{ID: "console.new", Command: "/sessions new"}, "Start a new conversation", "")
	}
	group = groupNow
	if task := consoleStepTask(all); task != "" {
		for _, step := range []struct{ id, title string }{
			{"build", "Build task "}, {"review", "Review task "}, {"merge", "Merge task "}, {"return", "Return task "},
		} {
			if a, ok := find("manual." + step.id + "/" + task); ok {
				title := step.title + task
				if step.id == "return" {
					title += " with a note"
				}
				add(a, title, a.Description)
			}
		}
	}
	auto := b.Top.WorkMode == "auto"
	if b.Paused != nil {
		if a, ok := find("run.resume"); ok {
			add(a, "Continue", "")
		}
	} else if b.ManualAttemptRunning || b.Top.Workers+b.Top.Reviewing > 0 || oneOf(b.Top.State, "RUNNING", "PLANNING") {
		if a, ok := find("workers.stop"); ok {
			add(a, "Stop", "Ctrl+X twice")
		}
	}
	group = groupChange
	if w.boardWorkModeChosen() && c.actor == "owner" {
		mode := "Auto"
		if auto {
			mode = "Manual"
		}
		title := "Switch to " + mode
		if !auto && marshal.AutoLocked() {
			title = lockedAutoLabel
		}
		add(PaletteAction{ID: "console.mode", Run: func(w *Workspace, ctx context.Context) { w.consoleSwitchMode(ctx) }}, title, "m")
	}
	group = groupOpen
	panel := func(id, title, key string) {
		if c.panels == nil || id != "advanced" && !c.panelsBeside() {
			return // a page would cover the decision that waits
		}
		add(PaletteAction{ID: "console." + id, Run: func(w *Workspace, ctx context.Context) {
			if w.mountedConsole() != c || c.panels == nil || c.actor != "owner" {
				return
			}
			w.consoleTakeKeys(ctx, c)
			if b := w.boardV2(); id != "advanced" && (b.Decision != nil || b.Paused != nil) {
				// The painter keeps the card in sight and closes a page at once.
				w.setOutput(panelWaits, false)
				return
			}
			_, hint := c.panels.Key(ctx, true, KeyEvent{Type: KeyRune, Rune: []rune(key)[0]})
			c.panelHint = hint
		}}, title, key)
	}
	if auto {
		panel("runs", "Open tasks", "r")
	} else {
		panel("runs", "Open runs", "r")
	}
	if c.attention.dock.HasDiff() {
		add(PaletteAction{ID: "console.card-diff", Run: func(w *Workspace, ctx context.Context) {
			w.consoleTakeKeys(ctx, c)
			c.attention.dock.OpenDiff()
		}}, "Open diff", "d")
	} else if a, ok := find("task.diff"); ok {
		add(a, "Open diff", "d")
	}
	group = groupChange
	if w.boardWorkModeChosen() {
		add(PaletteAction{ID: "console.engine", Run: func(w *Workspace, ctx context.Context) { w.openMarshalPicker(ctx) }},
			changeEngine, cmp.Or(b.Marshal.Provider, "p"))
	}
	add(PaletteAction{ID: "console.status", Run: func(w *Workspace, ctx context.Context) {
		w.consoleTakeKeys(ctx, c)
		c.handleKey(KeyEvent{Type: KeyRune, Rune: 'S'})
	}}, "Edit the status line", "S")
	if c.panels != nil {
		title := "Turn Advanced on"
		if c.editor.Preference.Advanced {
			title = "Turn Advanced off"
		}
		panel("advanced", title, "A")
		if c.editor.Preference.Advanced {
			for _, item := range c.panelItems(true, "") {
				if item.Focusable() && slices.Contains([]string{"o", "L", "t", "h"}, item.Key) {
					panel("panel-"+item.Key, item.Label, item.Key)
				}
			}
		}
	}
	group = groupHelp
	add(PaletteAction{ID: "console.keys", Run: func(w *Workspace, _ context.Context) { w.openBoardHelp() }}, "Help and keys", "?")
	if c.actor != "owner" {
		slices.SortStableFunc(rows, func(x, y PaletteAction) int { return cmp.Compare(x.group, y.group) })
		return rows
	}
	for _, extra := range []struct{ id, title string }{{"app.doctor", "Check the setup again"}, {"fkey.update", "Check for updates"}, {"report.problem", "Report a problem"}} {
		if a, ok := find(extra.id); ok {
			add(a, extra.title, "")
		}
	}
	group = groupOpen
	for _, a := range all {
		if strings.HasPrefix(a.ID, "worker.pane/") && !a.Disabled {
			add(a, a.Title, a.Description)
		}
	}
	if a, ok := find("architecture.browse"); ok {
		add(a, "Architecture of the project", "")
	}
	panel("limits", "Limits and host", "l")
	add(PaletteAction{ID: "console.web", Command: "/marshal web"}, webPageTitle, "w")
	group = groupNow
	if p := w.marshalPanel(); p != nil && p.finalCheckOpen() {
		add(PaletteAction{ID: finalCheckRow, Command: "/marshal check"}, "Run the final check", "")
		add(PaletteAction{ID: finishRunRow, Command: "/marshal close"}, "Finish the run", "to your branch")
	}
	group = groupHelp
	add(PaletteAction{ID: "console.quit", Run: func(w *Workspace, ctx context.Context) { w.requestQuit(ctx) }}, "Leave this terminal", "q")
	slices.SortStableFunc(rows, func(x, y PaletteAction) int { return cmp.Compare(x.group, y.group) })
	return rows
}

// finalCheckRow and finishRunRow ask before they start, as the other steps of Manual do.
const (
	finalCheckRow = "manual.check"
	finishRunRow  = "manual.close"
)

// finalCheckOpen reports whether /marshal check would be taken now: every task
// is merged into the run and the run is not delivered.
func (p *MarshalPanel) finalCheckOpen() bool {
	run := p.run
	return run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && run.Operation == nil &&
		(run.State == marshal.Verifying || run.State == marshal.AwaitingUser && run.Pause != nil && run.Pause.ResumeState == marshal.Verifying)
}

// consoleStepTask is the task whose steps the short list names: the one handed
// in last, else the first a step can start. The rest are found by typing.
func consoleStepTask(all []PaletteAction) string {
	first, handedIn := "", ""
	for _, a := range all {
		step, task, ok := strings.Cut(a.ID, "/")
		// A task of an earlier run is named with its run.
		if !ok || !strings.HasPrefix(step, "manual.") || strings.Contains(task, "/") {
			continue
		}
		first = cmp.Or(first, task)
		if step == "manual.review" || step == "manual.merge" {
			handedIn = task
		}
	}
	return cmp.Or(handedIn, first)
}

func (w *Workspace) consoleSwitchMode(ctx context.Context) {
	mode := "auto"
	if w.boardV2().Top.WorkMode == "auto" {
		mode = "manual"
	}
	w.saveWorkMode(ctx, mode, false)
}

// consoleTakeKeys leaves TYPE, as Tab does, for a function that works in KEYS.
func (w *Workspace) consoleTakeKeys(ctx context.Context, c *consoleStatus) {
	if c.focus.keys {
		c.keys = true
		return
	}
	if w.nativeChatFocused() {
		w.focusNativeChat(false)
		c.focus.chat = w.consoleThreadCurrent()
	}
	chat := c.focus.chat
	w.consoleFocusKey(ctx, KeyEvent{Type: KeyTab})
	c.focus.chat = chat
	c.focus.keys, c.keys = true, true
}

// consoleKeyRows are the keys of the Console, only those that do something.
func (w *Workspace) consoleKeyRows(c *consoleStatus, b vm.Board) []console.ListRow {
	advanced := c.editor.Preference.Advanced
	var rows []console.ListRow
	add := func(ok bool, key, does string) {
		if ok {
			rows = append(rows, console.ListRow{Text: key, Hint: does})
		}
	}
	owner := c.panels != nil
	add(true, "tab", "switch between typing and keys")
	add(true, "enter", "send the message")
	add(owner, "d", "diff")
	add(owner, "l", "limits and host")
	add(owner && b.Top.WorkMode == "auto", "r", "tasks")
	add(owner && b.Top.WorkMode != "auto", "r", "runs")
	add(owner, "t", "tasks")
	add(owner && !(advanced && c.panels.last.OpenArchitectureWeb != nil), "o", "open the tool output")
	add(owner, "p", "engine: claude, codex, agy")
	mode := "mode: auto or manual"
	if marshal.AutoLocked() {
		mode = "mode: manual · " + lockedAutoLabel
	}
	add(owner, "m", mode)
	add(true, "ctrl k", "actions: what you can do now")
	add(true, "left/right", "previous or next waiting card")
	add(true, "1-9", "answer what waits on you")
	add(true, "y enter", "approve what waits")
	add(owner && b.Top.WorkMode == "auto" && c.attention.dock.Target().Kind != decisionRequirements, "s", "stop or continue")
	add(true, "ctrl x", "twice: stop the work")
	add(owner, "j / k", "scroll")
	add(true, "esc", "close what is open")
	add(true, "w", "open the Web Board")
	add(true, "q", "leave the terminal")
	add(owner, "A", "advanced on or off")
	add(owner && advanced, "L t h", "logs, lanes, host")
	add(owner && advanced && c.panels.last.OpenArchitectureWeb != nil, "o", "architecture, in the Web")
	add(true, "S", "edit the status line")
	return rows
}

// listPanel is the open Functions or Keys list as lines of the panel's own
// width. top is the frame row its first line is drawn on, left its column:
// the rows it shows can be clicked there (listHits).
func (c *consoleStatus) listPanel(v console.StatusView, b vm.Board, cols, height int) []string {
	w := c.attention.w
	c.listHits = nil
	if w == nil || !w.consoleListOpen() {
		return nil
	}
	if !w.palette.IsOpen() {
		p := console.ListPanel{Title: "Keys", KeyList: true, Scroll: w.boardUI.helpScroll, Rows: w.consoleKeyRows(c, b),
			Foot: []string{"j/k", " scroll  ", "esc", " close"}}
		lines, place := p.Render(v, cols, height)
		w.boardUI.helpMax, w.boardUI.helpScroll = place.Most, min(place.Most, w.boardUI.helpScroll)
		return lines
	}
	cp := w.palette
	p := console.ListPanel{Title: "Actions", Query: string(cp.query), Selected: cp.selected, Empty: "nothing matches; try another word",
		Foot: []string{"j/k", " move  ", "enter", " run  ", "esc", " close  ", "type", " to search"}}
	if p.Query != "" {
		p.Foot[0] = v.Arrows()
	}
	for i, a := range cp.filtered {
		// A command is never the way to an action, so its name is not shown.
		row := console.ListRow{Text: upperFirst(a.Title), Hint: a.Shortcut, Off: a.Disabled}
		if p.Query == "" && (i == 0 || cp.filtered[i-1].group != a.group) {
			row.Group = a.group.name()
		}
		if i == cp.selected && a.Disabled {
			p.Note = a.Reason
		}
		p.Rows = append(p.Rows, row)
	}
	if cp.panelNotice != nil {
		p.Note = cp.panelNotice.Label
	}
	if cp.hovering {
		p.Scroll = cp.firstVisible
	}
	lines, place := p.Render(v, cols, height)
	cp.firstVisible = place.First
	x := cols - place.Width
	for i, line := range place.Lines {
		c.listHits = append(c.listHits, boardHit{row: height - len(lines) + line, x0: x, x1: cols,
			kind: hitPaletteRow, id: strconv.Itoa(place.First + i)})
	}
	return lines
}

// consoleKey is a key of KEYS while no panel is open: diff, tool output, the
// engine, the mode, stop or continue in Auto, and the conversation's scroll.
func (w *Workspace) consoleKey(ctx context.Context, c *consoleStatus, event KeyEvent) bool {
	if event.Type == KeyUp || isRune(event, 'k') {
		return w.consoleScroll(c, -1)
	}
	if event.Type == KeyDown || isRune(event, 'j') {
		return w.consoleScroll(c, 1)
	}
	if event.Type != KeyRune {
		return false
	}
	switch event.Rune {
	case 'd':
		w.settleKey(event, func() { w.runCommand(ctx, "/diff") })
	case 'p':
		w.settleKey(event, func() { w.openMarshalPicker(ctx) })
	case 'm':
		w.settleKey(event, func() { w.consoleSwitchMode(ctx) })
	case 'o':
		if c.panels.Controls(ctx, true).OpenArchitectureWeb != nil && c.panels.last.Advanced || w.homeThread() == nil {
			return false
		}
		c.thread.toggleTools()
	default:
		return false
	}
	return true
}

// consoleStopKey is s in Auto: it stops the run, after a question, or
// continues what stands still, also while a card waits. It reports false when
// there is neither, and for the requirements, whose own s types a correction.
func (w *Workspace) consoleStopKey(c *consoleStatus, event KeyEvent) bool {
	card := c.attention.dock.Target()
	if c.actor != "owner" || !w.consoleKeysHere(c) || card.Kind == decisionRequirements {
		return false
	}
	b := w.boardV2()
	if b.Top.WorkMode != "auto" {
		return false
	}
	command := ""
	switch {
	case b.Paused != nil:
		command = "/continue"
	case b.Top.Workers+b.Top.Reviewing > 0 || oneOf(b.Top.State, "RUNNING", "PLANNING"):
		command = "/stop"
	default:
		return false
	}
	w.settleKey(event, func() {
		if command == "/stop" {
			w.askPaletteStop(event, PaletteAction{Command: command})
			return
		}
		if c.attention.dock.Holds(func(kind string) bool { return kind == waitsPause }) {
			// Going on is an answer to the pause's card, given as with its own key:
			// Enter confirms it. The key was meant for the card on screen then.
			if c.attention.dock.Target() != card {
				w.setOutput("The card on screen has changed. Nothing was done; read it, then press the key again.", false)
			} else if card.Kind == waitsPause && c.attention.dock.Offers("y") {
				event.Rune = 'y'
				c.attention.handleFocused(event)
			} else if card.Kind == waitsPause {
				w.setOutput("The run is paused. The waiting card says what it needs.", false)
			} else {
				w.setOutput("The run is paused. Press the right arrow until its card shows, then the key on it.", false)
			}
			return
		}
		for _, a := range w.registryPaletteActions() {
			if a.ID == "run.resume" && !a.Disabled {
				w.runPaletteAction(w.workers.context(), a)
			}
		}
	})
	return true
}

// consoleScroll moves the conversation by lines while KEYS has the keyboard.
func (w *Workspace) consoleScroll(c *consoleStatus, by int) bool {
	t := w.homeThread()
	if t == nil || t != c.thread {
		return false
	}
	t.mu.Lock()
	cols, rows := t.shown.cols, t.shown.rows
	t.mu.Unlock()
	if rows <= 0 {
		return false
	}
	layout := t.refresh(w, cols, rows)
	t.mu.Lock()
	t.scroll = layout.Scroll(t.scroll, by)
	t.mu.Unlock()
	w.requestRepaint()
	return true
}
