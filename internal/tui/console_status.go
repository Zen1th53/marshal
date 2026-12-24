package tui

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/board/setup"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/rivo/uniseg"
)

// consoleStatus is owned by the terminal loop. The opt-in shell supplies
// the authenticated actor at attachment and the current focus and draft.
type consoleStatus struct {
	focus      *consoleFocus
	thread     *consoleThread
	firstUse   *consoleFirstUse
	firstView  console.FirstUseView
	panels     *consolePanels
	panelHint  string
	attention  consoleAttention
	delivery   consoleDelivery
	focused    bool
	loaded     console.AttentionID
	looked     time.Time  // when evidence was last looked for
	listHits   []boardHit // rows of the open Functions list
	editor     console.StatusEditor
	keys       bool
	draft      string // before the caret
	after      string // behind it
	completing bool   // the list of "/" has its rows in the frame
	drawn      bool   // in the frame that is being made

	firstTargets []console.FirstUseTarget
	plannerHits  []boardHit

	actor, path string
	revision    int64
	file        os.FileInfo
	notice      string
	readable    bool
	local       bool
}

func newConsoleStatus(actor string) *consoleStatus {
	c := &consoleStatus{actor: actor}
	c.reload()
	return c
}

// homeConsoleStatus is the Console while it may take a key. An open question
// has the keyboard to itself.
func (w *Workspace) homeConsoleStatus() *consoleStatus {
	if w.consoleAsking() {
		return nil
	}
	return w.mountedConsole()
}

// mountedConsole is the Console on screen. It stays while a stop or leave
// question is asked, which is drawn inside it.
func (w *Workspace) mountedConsole() *consoleStatus {
	if w.palette == nil || w.boardUI.homePage != "" || w.boardUI.decisionFocus != "" {
		return nil
	}
	return w.palette.consoleStatus
}

func (w *Workspace) consoleAsking() bool {
	return w.stopAsk.Load() || w.interruptArmed || w.consoleQuestionOpen()
}

// The shell may replace the attachment when the actor changes. Never
// transfer a painted request, an answer or evidence between sessions.
func (w *Workspace) mountConsole(c *consoleStatus) {
	if old := w.consoleMount; old != c {
		if old != nil {
			old.closeFirstUse()
			old.closePanels()
			old.attention.dispose()
			old.focused, old.loaded = false, console.AttentionID{}
		}
		w.consoleMount = c
		if c != nil {
			c.attention.w = w
		}
	}
}

func (c *consoleStatus) closeFirstUse() {
	if c.firstUse != nil && c.firstView.Cols != 0 {
		c.firstUse.Close()
		c.firstView = console.FirstUseView{}
		c.firstTargets = nil
	}
}

// Terminal Home gets its state from flowTop. Screen is set separately for
// the Web Board. Onboarding questions do not determine program readiness.
// The notice that a program is missing says what the card says, so on its own
// it does not hide the card.
func (w *Workspace) firstUseSlot(b vm.Board) (targets []console.FirstUseTarget, show bool) {
	n := b.NowLine
	waits := max(b.Inbox.Count, b.Top.Inbox)
	ready := b.Top.State == "READY" && waits == 0 ||
		b.Inbox.Setup && waits == 1 && (b.Top.State == "READY" || b.Top.State == "YOUR TURN")
	if !ready || b.Top.Run != "" || b.LastRun || n.ManualDelivered ||
		b.ManualAttemptRunning || w.manualStage.Load() != nil ||
		b.Decision != nil || b.Paused != nil || b.Waiting != nil || len(b.Approvals) != 0 ||
		n.ChatPrompt != "" || n.ChatStartup != "" || n.ChatQueued || n.ChatAsked || b.MarshalSays.Text != "" || b.Chat.Error != "" {
		return nil, false
	}
	// Only use facts already available. The adapter may check PATH on paint.
	data := vm.ProjectFirstUse(b.Limits, setup.Current())
	for _, row := range data.Engines {
		if row.State == vm.EngineMissing {
			return console.FirstUseTargets(data), true
		}
	}
	return nil, false
}

// signInNote names the key that signs in to a provider, while it works.
func (c *consoleStatus) signInNote(b vm.Board) string {
	w := c.attention.w
	if w == nil || !homeKeyShown(b, homePrimaryOf(b, w.homeIn()), 'g') {
		return ""
	}
	if c.keys {
		return homeSignIn(b) + " is not signed in · g signs in here"
	}
	return homeSignIn(b) + " is not signed in · Tab, then g signs in here"
}

func (c *consoleStatus) renderFirstUse(home console.View, b vm.Board) []string {
	f := c.firstUse
	if f != nil && f.w.boardHelp.Load() && c.firstView.Cols != 0 {
		// Help covers the card for a moment; its check goes on.
		c.firstView.Focused = false
		return nil
	}
	if f == nil || c.editor.Open || f.w.palette.IsOpen() || !f.w.consoleShownFree() {
		c.closeFirstUse()
		return nil
	}
	targets, show := f.w.firstUseSlot(b)
	if !show {
		c.closeFirstUse()
		return nil
	}
	v := console.FirstUseView{Cols: home.Cols, Rows: home.Rows - 3, ASCII: home.ASCII,
		Light: home.Light, Plain: home.Plain, Focused: home.Keys && !f.w.consoleAsking() && !f.w.composing() && !f.w.nativeChatFocused()}
	// View can start a PATH check. Before the first paint, let the component
	// measure the Board rows alone so a hidden card never requests a check.
	if c.firstView.Cols == 0 {
		var preview console.FirstUseCard
		preview.Update(b, nil)
		if len(preview.Render(v, f.actions())) == 0 {
			return nil
		}
	}
	lines := f.View(v)
	v.Focused = v.Focused && len(lines) != 0
	c.firstView, c.firstTargets = v, targets
	return lines
}

func (c *consoleStatus) blurAttention() {
	c.focused = false
	c.attention.arm = keyArm{}
	c.attention.dock.Blur()
}

// consoleEvidenceRetry is the pause between two looks for a missing diff.
const consoleEvidenceRetry = 2 * time.Second

// evidenceDue reports that the diff of a card that was looked for in vain is to
// be looked for again. It waits while the owner is answering the card.
func (c *consoleStatus) evidenceDue(id console.AttentionID) bool {
	if id.Kind == decisionFinished {
		return false // a finished run gets no more hand-ins
	}
	ev := c.attention.evidence
	if ev.tree == id.Tree && ev.revision == id.Revision || c.attention.dock.Answering() || time.Since(c.looked) < consoleEvidenceRetry {
		return false
	}
	c.looked = time.Now()
	return true
}

// Sample the painted hand-in on the terminal beat, never during paint, until
// its diff is there. Attaching new files would invalidate an in-progress answer.
func (w *Workspace) sampleConsoleEvidence(ctx context.Context) bool {
	c := w.consoleMount
	if c == nil || c != w.palette.consoleStatus || c.attention.arm.armed || c.attention.dock.Editing() {
		return false
	}
	id := c.attention.dock.Target()
	if id.Tree == "" || id == c.loaded && !c.evidenceDue(id) {
		return false
	}
	c.loaded = id
	if id.Kind == waitsManual || id.Kind == waitsNotice || id.Kind == decisionFinished || id.Kind == decisionDelivery {
		load := w.loadManualEvidence
		if id.Kind == decisionFinished || id.Kind == decisionDelivery {
			load = w.loadRunEvidence
		}
		ev := load(ctx, id)
		if len(ev.files) == 0 {
			return false
		}
		c.attention.evidence = ev
		return true
	}
	item, ok := w.inboxItemFor(id.Revision)
	if !ok || permissionCardKey(item.Request) != id.Revision {
		return false
	}
	ev := w.loadAttentionEvidence(ctx, item.Request)
	if ev.tree != id.Tree || ev.revision != id.Revision || len(ev.files) == 0 {
		return false
	}
	c.attention.evidence = ev
	return true
}

func (c *consoleStatus) reload() {
	path, err := settingscatalog.PreferencesPath()
	var p settingscatalog.Preferences
	if err == nil {
		// Sample before reading. A concurrent atomic replacement will
		// then be noticed on the next refresh even if the read raced.
		c.file, _ = os.Stat(path)
		p, err = settingscatalog.ReadPreferences(path)
	}
	pref, decodeErr := settingscatalog.ConsolePreferenceFor(p)
	c.path, c.revision = path, p.Revision
	c.readable = err == nil && decodeErr == nil
	c.notice = ""
	if !c.readable {
		pref = settingscatalog.DefaultConsolePreference()
		c.notice = "Status settings unavailable. Changes cannot be saved."
	}
	// Keep focus on the same segment across a Web reorder.
	if i := c.editor.Selected; i < len(c.editor.Preference.Layout) {
		id := c.editor.Preference.Layout[i].ID
		for j, segment := range pref.Layout {
			if segment.ID == id {
				c.editor.Selected = j
				break
			}
		}
	}
	c.editor.Preference = pref
}

// Web commits request a repaint. Never rebase an open editor onto an
// unseen revision, or decode the preference history on every paint.
func (c *consoleStatus) refresh() {
	if c.editor.Open || c.local || c.path == "" {
		return
	}
	file, err := os.Stat(c.path)
	if os.IsNotExist(err) && c.file == nil {
		return
	}
	if err == nil && c.file != nil && os.SameFile(c.file, file) &&
		c.file.Size() == file.Size() && c.file.ModTime().Equal(file.ModTime()) {
		return
	}
	c.reload()
}

func (c *consoleStatus) handleKey(event KeyEvent) bool {
	if !c.keys || event.Burst {
		return false
	}
	key := consoleStatusKey(event)
	if key == "S" && !c.editor.Open && !c.local {
		c.reload()
	}
	next, handled, edited := c.editor.Update(c.keys, key)
	if !edited {
		c.editor = next
		return handled
	}
	if !c.readable {
		return true
	}
	// A read-only visitor can preview a layout for this attachment.
	if c.actor == "visitor" {
		c.local, c.editor, c.notice = true, next, "Status changes apply only to this session."
		return true
	}
	saved, err := settingscatalog.ApplyConsolePreference(c.path, next.Preference, c.actor, c.revision)
	if err != nil {
		c.reload()
		if c.readable {
			c.notice = "Status not saved. Review the current settings."
		}
		return true
	}
	c.editor, c.revision, c.notice = next, saved.Revision, ""
	return true
}

// Keep both editors intact. Only the focused one owns the prompt, and
// the controller can return a failed send to the Board editor at any time.
func (c *consoleStatus) threadFeedback(w *Workspace, v boardVisual, home *console.View) []string {
	secrets := w.consoleThreadSecrets()
	other := redactChatText(w.consoleThreadDraft(), secrets)
	home.Draft, home.After = draftAtCaret(home.Draft+home.After, len(home.Draft), secrets)
	if w.nativeChatFocused() {
		c.keys, home.Keys = false, false
		other = home.Draft + home.After
		text, at := w.consoleThreadCaret()
		home.Draft, home.After = draftAtCaret(text, at, secrets)
	}
	var lines []string
	add := func(text, tone string) {
		lines = append(lines, v.wrapRows(cleanBoard(text), tone, home.Cols, home.Rows)...)
	}
	n := c.thread.notice()
	tone := ""
	if n.Failed {
		tone = "failed"
	}
	if n.Text != "" && !consoleOpening(n.Text) && !c.cardSays(n.Text) {
		add(w.sayPlain(n.Text), tone)
	}
	if n.Unsent != "" {
		add("Not sent: "+n.Unsent, "failed")
	}
	// A failure stands above the prompt, never over the text it speaks of.
	if v.failure != "" && !c.cardSays(v.failure) {
		add(w.sayPlain(redactChatText(v.failure, secrets)), "failed")
	}
	if v.status != "" && !v.statusInput && !v.failureSaid() && v.status != consoleViewNote && !consoleOpening(StripANSI(v.status)) && !c.cardSays(StripANSI(v.status)) {
		add(w.sayPlain(redactChatText(StripANSI(v.status), secrets)), v.statusTone)
	}
	lines = append(lines, c.quitRows(v, *home)...)
	if other != "" && other != home.Draft+home.After {
		add("Draft: "+other, "dim")
	}
	// Leave room for the transcript, rule, prompt and status.
	return lines[:min(len(lines), max(0, home.Rows-4))]
}

// draftAtCaret is a draft as it is shown, before and behind the caret. A secret
// the caret stands in is never shown as two parts that would pass as text.
func draftAtCaret(text string, at int, secrets []string) (before, after string) {
	whole := redactChatText(text, secrets)
	before, after = redactChatText(text[:at], secrets), redactChatText(text[at:], secrets)
	if before+after != whole {
		return whole, ""
	}
	return before, after
}

// cardSays reports the line about a built order while its card asks for the merge.
func (c *consoleStatus) cardSays(text string) bool {
	return strings.HasPrefix(text, "Task ") && strings.Contains(text, " is built") && strings.Contains(text, "Merge it with /marshal merge") &&
		c.attention.dock.Holds(func(kind string) bool { return kind == waitsManual })
}

// consoleOpening is what the Marshal's conversation says as it opens. The
// Console is that conversation, and it needs no word for it.
func consoleOpening(text string) bool {
	text = strings.TrimSpace(text)
	return text == "Session opened." || strings.HasPrefix(text, "The Marshal's conversation is open.") ||
		strings.HasPrefix(text, "Marshal chat: native, docked")
}

// afterConversation puts card right after the last line of the conversation,
// one empty line between them, and the free rows under it. The last three lines
// stay the rule, the prompt and the status.
func afterConversation(lines, card []string) []string {
	if len(card) == 0 || len(lines) < 3 {
		return lines
	}
	return slices.Insert(lines, conversationEnd(lines), card...)
}

func conversationEnd(lines []string) int {
	end := len(lines) - 3
	at := end
	for at > 0 && strings.TrimSpace(StripANSI(lines[at-1])) == "" {
		at--
	}
	if at < end && at > 0 {
		at++
	}
	return at
}

func renderConsoleBody(home console.View, body vm.Board, thread *consoleThread) []string {
	if thread != nil && thread.quiet() {
		thread = nil
	}
	if thread == nil || home.Rows <= 3 {
		return home.Render(body)
	}
	footer := home
	footer.Rows = 3
	var header []string
	if body.Top.WorkMode == "auto" && !body.Top.ChooseWorkMode {
		// Retain Home's pinned goal and stages without painting a
		// second copy of the latest reply from the Board snapshot.
		top := home
		top.Rows = min(6, home.Rows-1)
		head := vm.Board{Top: body.Top, Plan: body.Plan, LastRun: body.LastRun, Screen: body.Screen}
		head.NowLine.Work, head.NowLine.Marshal = body.NowLine.Work, body.NowLine.Marshal
		for _, line := range top.Render(head)[:top.Rows-3] {
			if strings.TrimSpace(StripANSI(line)) == "" {
				break
			}
			header = append(header, line)
		}
	}
	lines := append(header, thread.view(home.Cols, home.Rows-3-len(header))...)
	return append(lines, footer.Render(body)...)
}

func (c *consoleStatus) render(v boardVisual, b vm.Board, cols, rows int) []string {
	c.refresh()
	c.drawn = true
	w := c.attention.w
	home := console.View{Cols: cols, Rows: rows, Keys: c.keys, Draft: c.draft, After: c.after,
		ASCII: !v.unicode()}
	if v.theme != nil {
		home.Light = v.theme.Mode == ThemeLight
		home.Plain = v.theme.Mode == ThemeNoColor || v.theme.Mode == ThemeMonochrome
	}
	var thread *consoleThread
	if c.thread != nil {
		if w := c.thread.workspace(); w != nil && w.homeThread() == c.thread {
			thread = c.thread
			if !thread.quiet() {
				c.closeFirstUse()
			}
		}
	}
	asking := v.quit != "" || w != nil && w.consoleAsking()
	var question []string
	if !asking {
		question = c.workModeQuestion(v, b, home, thread != nil)
	}
	home.Asking = asking || len(question) > 0
	home.Rows -= len(question)
	var feedback []string
	if thread != nil {
		feedback = c.threadFeedback(thread.workspace(), v, &home)
		feedback = append(feedback, c.deliveryRows(thread, v, home, len(feedback))...)
		if (b.LastRun || b.NowLine.ManualDelivered) && b.NowLine.SaysCheckNotRun() && home.Rows-len(feedback) > 8 {
			// The conversation holds no result line of its own.
			feedback = append(feedback, v.wrapRows(w.sayPlain(cleanBoard(b.NowLine.Work)), "dim", home.Cols, home.Rows)...)
		}
	} else if c.focus != nil {
		feedback = c.answerRows(v, home)
	}
	if !home.Asking {
		feedback = append(feedback, c.usageQuestion(v, b, home, len(feedback))...)
	}
	home.Rows -= len(feedback)
	var typing []string
	var menuHits []boardHit
	listing := w != nil && w.consoleListOpen()
	if thread != nil && !home.Asking && !listing {
		menuView := v
		menuView.hits = &menuHits
		typing = thread.workspace().composerRows(menuView, cols, min(12, home.Rows-6))
		home.Rows -= len(typing)
	}
	c.completing = false
	if w != nil && !home.Asking && !listing && w.completionOpen && len(w.completions) > 0 && !w.palette.IsOpen() {
		// The list of the "/" has rows of its own, so that it covers no card.
		if list := w.completionLines(cols); len(list) <= home.Rows-8 {
			for i := range min(maxPopupRows, len(w.completions)-w.completionFirst) {
				menuHits = append(menuHits, boardHit{kind: hitCompletionRow, row: len(typing) + 1 + i, x0: 2, x1: VisibleLen(strings.TrimRight(StripANSI(list[0]), " ")),
					index: w.completionFirst + i, id: w.completions[w.completionFirst+i]})
			}
			typing, c.completing = append(typing, list...), true
			home.Rows -= len(list)
		}
	}
	var chips []PaletteAction
	if w != nil && home.Rows >= 12 && c.chipsFree(w, b, home.Asking, listing) {
		if chips = w.actionChips(c, b); len(chips) > 0 {
			home.Rows--
		}
	}
	for _, h := range menuHits {
		h.row += rows - 3 - len(typing) - min(1, len(chips))
		v.hit(h)
	}
	status := console.StatusView{StatusEditor: c.editor, Keys: home.Keys,
		ASCII: home.ASCII, Light: home.Light, Plain: home.Plain}
	status.Open = status.Open && home.Keys
	if !asking && !status.Open && !listing && c.actor == "owner" {
		v.hit(boardHit{kind: hitConsoleStatus, row: rows - 1, x0: 0, x1: 6, id: "focus"})
		status.Cells = func(id string, start, end int) {
			v.hit(boardHit{kind: hitConsoleStatus, row: rows - 1, x0: 6 + start, x1: 6 + end, id: id})
		}
	}
	// The colored line owns the entire last row, including the focus
	// badge. Use the home callback directly for unstyled output.
	if home.Plain {
		home.Status = status.Line
	}
	var statusSpots []console.StatusSpot
	status.Spots = func(s console.StatusSpot) { statusSpots = append(statusSpots, s) }
	panel := status.Panel(b, cols, home.Rows-3)
	c.listHits = nil
	c.plannerHits = nil
	if listing {
		panel = c.listPanel(status, b, cols, home.Rows-3)
	} else if p := c.panels; p != nil && p.Open() {
		if !c.keys || status.Open || b.Decision != nil || b.Paused != nil || b.Top.ChooseWorkMode {
			c.closePanels()
		} else {
			if p.last.Advanced != status.Preference.Advanced || p.last.Host != (p.w.hostWatch.Load() != nil) {
				p.Controls(context.Background(), true)
			}
			panel = p.View(status, cols, home.Rows-3)
		}
	}
	var lines []string
	if len(panel) == 0 {
		a := &c.attention
		c.focused = c.keys && !asking && !status.Open && a.w != nil && a.w.consoleAttentionFree()
		before := a.dock.Target()
		view := console.ThreadView{Cols: cols, Rows: home.Rows - 3, ASCII: home.ASCII, Light: home.Light, Plain: home.Plain, Asking: asking}
		full, side := home, 0
		if a.dock.DiffOpen() && cols >= 100 && view.Rows >= 12 {
			// A wide window shows the diff beside the conversation.
			side = min(62, cols*48/100)
			view.Cols -= side
		}
		a.dock.Aside = side > 0
		card := a.render(view, c.focused, b)
		if side > 0 && (!a.dock.Aside || !a.dock.DiffOpen()) {
			view.Cols, side, a.dock.Aside = cols, 0, false
			card = a.render(view, c.focused, b)
		}
		home.Cols -= side
		if thread != nil {
			thread.mu.Lock()
			thread.carded = len(card) > 0
			thread.mu.Unlock()
		}
		c.focused = c.focused && len(card) > 0
		home.Rows -= len(a.warning)
		if !c.focused || before != a.dock.Target() {
			a.arm = keyArm{}
		} else if a.dock.Editing() && !a.arm.armed {
			// The keys are back at a reason that was left half written.
			a.arm = w.armKey(KeyEvent{})
		}
		if len(card) == 0 {
			if thread != nil && !thread.quiet() {
				// The conversation leaves out the Board's own card.
				waits := home
				waits.Rows = max(1, (home.Rows-3)/2)
				passive := waits.Attention(c.plainBody(b))
				if len(passive) > home.Rows-4 {
					passive = nil
				}
				home.Rows -= len(passive)
				lines = renderConsoleBody(home, c.plainBody(b), thread)
				lines = afterConversation(lines, passive)
			} else if first := c.renderFirstUse(home, b); len(first) == 0 {
				home.Note = c.signInNote(b)
				lines = renderConsoleBody(home, c.plainBody(b), thread)
			} else {
				if note := c.signInNote(b); note != "" {
					first = append(first, v.fg("dim", PadCell("   "+note, cols)))
				}
				// Keep the idle "Nothing waits on you" caption off the setup card.
				body := b
				body.NowLine.FromYouOK = false
				if b.Inbox.Setup {
					// The card replaces the notice. The status line keeps it.
					body.NowLine.FromYou = ""
					body.Inbox.Lines, body.Inbox.Count, body.Top.Inbox = nil, 0, 0
					if home.Plain {
						home.Status = func(_ vm.Board, room int) string { return status.Line(b, room) }
					}
				}
				home.Rows -= len(first)
				lines = renderConsoleBody(home, c.plainBody(body), thread)
				lines = afterConversation(lines, first)
			}
		} else {
			c.closeFirstUse()
			// Suppress the home summary only in the body copy. The
			// status line still uses the original snapshot and count.
			body := b
			body.Decision, body.Paused, body.Waiting = nil, nil, nil
			body.NowLine.FromYou, body.NowLine.FromYouOK = "", false
			body.Inbox.Lines, body.Inbox.Count, body.Top.Inbox = nil, 0, 0
			// The machine's warning is the last line of the conversation.
			card = append(slices.Clone(a.warning), card...)
			home.Rows -= len(card) - len(a.warning)
			if home.Plain {
				home.Status = func(_ vm.Board, room int) string { return status.Line(b, room) }
			}
			lines = renderConsoleBody(home, c.plainBody(body), thread)
			target := a.dock.Target()
			if !asking && c.actor == "owner" && len(lines) >= 3 {
				start := conversationEnd(lines) + len(a.warning)
				if pager := a.dock.Pager(); pager != "" {
					v.hit(boardHit{kind: hitConsoleNext, row: start, x0: 5, x1: min(view.Cols-2, 5+len(pager)), id: target.Revision})
				}
				a.dock.OptionRows(func(row, width int, key string) {
					if width <= view.Cols-6 && len(key) == 1 {
						v.hit(boardHit{kind: hitConsoleAnswer, row: start + row, x0: 4, x1: 4 + width, id: target.Revision, action: rune(key[0])})
					}
				})
				w.cardSpots(v, target, a.dock.Spots(), start, 0)
			}
			if row := a.dock.ReasonRow; row > 0 && !home.Asking && a.dock.Target().Kind == decisionInbox {
				v.hit(boardHit{kind: hitToolReason, id: a.dock.Target().Revision,
					row: conversationEnd(lines) + len(a.warning) + row - 1, x0: 4, x1: home.Cols - 2})
			}
			if len(lines) >= 3 {
				start := conversationEnd(lines) + len(a.warning)
				for row, key := range a.dock.PlannerRows() {
					c.plannerHits = append(c.plannerHits, boardHit{kind: hitPlanner, row: start + row, x0: 2, x1: cols - 2, id: key, planner: a.dock.Target().Revision})
				}
			}
			if !status.Open && !asking && len(lines) >= 3 {
				start := conversationEnd(lines) + len(a.warning)
				for _, hit := range a.dock.ReworkRows() {
					v.hit(boardHit{row: start + hit.Row, x0: 4, x1: 4 + hit.Width, kind: hitRework, id: a.drawn.Revision + ":" + hit.Key})
				}
			}
			if !home.Asking && len(lines) >= 3 && c.actor == "owner" {
				top := conversationEnd(lines) + len(a.warning)
				a.dock.ReviewButtons(func(row, width int, answer console.AttentionAnswer) {
					hit := answer
					if width <= view.Cols-6 {
						v.hit(boardHit{kind: hitReviewChoice, row: top + row, x0: 4, x1: 4 + width, review: &hit})
					}
				})
			}
			lines = afterConversation(lines, card)
		}
		if len(card) == 0 {
			lines = afterConversation(lines, a.warning)
		}
		if side > 0 {
			view.Cols, view.Rows = side, len(lines)-3
			for i, line := range a.dock.Diff(view) {
				lines[i] += a.w.redactedLabel(line)
			}
			if !asking && c.actor == "owner" {
				w.cardSpots(v, a.dock.Target(), a.dock.DiffSpots(), 0, home.Cols)
			}
			full.Rows = 3
			copy(lines[len(lines)-3:], full.Render(b))
			home.Cols = full.Cols
		}
	} else {
		c.blurAttention()
		c.closeFirstUse()
		// Reflow the conversation into the remaining cells. The rule,
		// prompt and status always span the full viewport.
		left := cols - uniseg.StringWidth(StripANSI(panel[0]))
		// What waits stays in sight beside Actions or above it.
		besides := func(home console.View) []string {
			var card []string
			if listing {
				view := console.ThreadView{Cols: home.Cols, Rows: home.Rows - 3, ASCII: home.ASCII, Light: home.Light, Plain: home.Plain}
				if card = c.attention.render(view, false, b); len(card) > home.Rows-4 {
					card = nil
				}
			}
			body := b
			if len(card) > 0 {
				body.Decision, body.Paused, body.Waiting = nil, nil, nil
				body.NowLine.FromYou, body.NowLine.FromYouOK = "", false
				body.Inbox.Lines, body.Inbox.Count, body.Top.Inbox = nil, 0, 0
			}
			home.Rows -= len(card)
			return afterConversation(renderConsoleBody(home, c.plainBody(body), thread), card)
		}
		if left > 0 {
			footer := home
			footer.Rows = 3
			home.Cols = left
			lines = besides(home)
			for i, line := range panel {
				lines[i] += line
			}
			c.statusPanelSpots(v, statusSpots, 0, left)
			copy(lines[home.Rows-3:], footer.Render(b))
		} else {
			home.Rows -= len(panel)
			lines = besides(home)
			c.statusPanelSpots(v, statusSpots, len(lines)-3, 0)
			lines = slices.Insert(lines, len(lines)-3, panel...)
		}
	}
	// The question keeps its place above the prompt when an answer comes.
	if feedback = append(feedback, question...); len(feedback) > 0 {
		if c.actor == "owner" && !listing {
			for i, line := range question {
				plain := StripANSI(line)
				// The locked Auto answers too: it says why it is locked.
				for label, key := range map[string]rune{"[a/A] Auto": 'a', lockedAutoLabel: 'a', "[m/M] Manual": 'm'} {
					if at := strings.Index(plain, label); at >= 0 {
						x := VisibleLen(plain[:at])
						v.hit(boardHit{kind: hitConsoleStatus, row: rows - 3 - len(question) + i, x0: x, x1: x + VisibleLen(label), id: "first", action: key})
					}
				}
			}
		}
		lines = slices.Insert(lines, len(lines)-3, feedback...)
	}
	if len(typing) > 0 {
		lines = slices.Insert(lines, len(lines)-3, typing...)
	}
	if len(chips) > 0 {
		row, hits := w.chipRow(v, c, besideCard(chips, c.attention.dock.Target()), cols)
		if len(panel) > 0 {
			row, hits = "", nil // a page of the Console is open
		}
		lines = slices.Insert(lines, len(lines)-3, PadCell(row, cols))
		for _, h := range hits {
			h.row = len(lines) - 4
			v.hit(h)
		}
	}
	if len(lines) > 0 && !home.Plain {
		lines[rows-1] = status.RenderLine(b, cols)
	}
	if rows >= 3 && status.Open && c.notice != "" {
		lines[rows-3] = PadCell(c.notice, cols)
	} else if rows >= 3 && !status.Open && c.keys && c.panelHint != "" {
		lines[rows-3] = PadCell(c.panelHint, cols)
	}
	return lines
}

// The first panel parks the underlying selection. Switching panels shares
// this restoration until the last one closes.
func (c *consoleStatus) capturePanels() func() {
	focus := *c.focus
	c.blurAttention()
	return func() {
		*c.focus, c.keys = focus, focus.keys
	}
}

func (c *consoleStatus) closePanels() {
	if c.panels != nil {
		c.panels.Close()
	}
	c.panelHint = ""
}

// panelsBeside reports whether what waits leaves the panel keys free: a
// decision does not, shown or not; a Manual step or a notice does.
func (c *consoleStatus) panelsBeside() bool {
	return !c.attention.dock.Holds(func(kind string) bool {
		return kind != waitsManual && kind != waitsNotice && kind != waitsWeb && kind != console.PlannerCard && !quietCard(kind)
	})
}

// panelWaits says why a page of the Console stays closed.
const panelWaits = "Answer what waits on you first. It stays in sight until then."

// consolePanelSession is the Console whose panel keys are free.
func (w *Workspace) consolePanelSession() *consoleStatus {
	if c := w.consoleKeysSession(); c != nil && c.panelsBeside() {
		return c
	}
	return nil
}

// consoleKeysSession is the Console in KEYS, whatever waits on the owner.
func (w *Workspace) consoleKeysSession() *consoleStatus {
	if c := w.homeConsoleStatus(); c != nil && w.consoleKeysHere(c) {
		return c
	}
	return nil
}

// consoleKeysHere reports whether single keys go to c now, whatever card waits.
func (w *Workspace) consoleKeysHere(c *consoleStatus) bool {
	return c == w.homeConsoleStatus() && c == w.consoleMount && c.focus != nil && c.focus.keys && c.keys &&
		!c.editor.Open && !c.attention.arm.armed &&
		!w.composing() && w.consoleKeysFree() && w.consoleBehindMenu()
}

func (w *Workspace) consolePanelInput(ctx context.Context, event KeyEvent) bool {
	if w.consoleMount == nil || event.Burst || event.Paste != "" || w.palette.IsOpen() || w.boardHelp.Load() {
		return false
	}
	advanced, logs := isRune(event, 'A'), isRune(event, 'L')
	switch event.Type {
	case KeyRune:
		if event.Rune == 'a' {
			event.Rune = 'A'
		}
		if !strings.ContainsRune("AlLrthofvjkmpd", event.Rune) {
			return false
		}
	case KeyEsc, KeyUp, KeyDown, KeyEnter:
	default:
		return false
	}
	c := w.consolePanelSession()
	if k := w.consoleKeysSession(); c == nil && k != nil && k.actor == "owner" && k.panels != nil {
		// Advanced covers nothing, so it works beside a decision, which no
		// card answers with a capital letter. A page would cover the decision.
		switch {
		case advanced:
			c = k
		case logs && k.editor.Preference.Advanced:
			k.panelHint = panelWaits
			return true
		}
	}
	if c == nil || c.actor != "owner" || c.panels == nil {
		return false
	}
	if !c.panels.Open() && w.consoleKey(ctx, c, event) {
		return true
	}
	if !c.panels.Open() && (event.Type != KeyRune || !strings.ContainsRune("AlLrtho", event.Rune)) {
		return false
	}
	handled, hint := c.panels.Key(ctx, true, event)
	c.panelHint = hint
	return handled
}

// Keep the original item for Choose, including its internal key.
func consolePanelLine(item console.PanelItem, th *Theme, width int, selected bool) string {
	v := console.StatusView{ASCII: !th.Unicode, Light: th.Mode == ThemeLight,
		Plain: th.Mode == ThemeNoColor || th.Mode == ThemeMonochrome}
	return item.Line(v, width, selected)
}

func (c *consoleStatus) panelItems(palette bool, query string) []console.PanelItem {
	if c.actor != "owner" || c.panels == nil {
		// Read-only attachments still see the unavailable notice.
		c.refresh()
		return console.PanelControls{Advanced: c.editor.Preference.Advanced}.Items(palette, query)
	}
	return c.panels.Items(context.Background(), true, palette, query)
}
