package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
)

type commandFailure struct {
	sequence uint64
	text     string
}

func (w *Workspace) boardCommandFailure() commandFailure {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.commandFailure
}

// setCommandFailureLocked keeps a command's reason through run refreshes
// and other answers. The caller holds w.mu.
func (w *Workspace) setCommandFailureLocked(text string) {
	text = redaction.Private(RedactContent(text, w.state.KnownSecrets))
	text = strings.TrimSpace(ownerWords(text))
	w.commandFailure.sequence++
	w.commandFailure.text = firstNonEmpty(text, "The Board could not complete the command.")
	if w.hostFailure != nil {
		w.hostFailure.enqueue(app.CommandFailureUpdate{Text: w.commandFailure.text})
	}
}

func (w *Workspace) recordBoardCommandFailure(reason string) uint64 {
	return w.OperatorBoardFailure(&app.CommandFailureUpdate{Text: firstNonEmpty(reason, "The Board could not complete the command.")}).Sequence
}

// clearCommandFailure acknowledges the status from the terminal input loop.
func (w *Workspace) clearCommandFailure() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.commandFailure.text == "" {
		return false
	}
	if host := w.hostFailure; host != nil {
		seq := w.commandFailure.sequence
		if len(host.pending) > 0 {
			// A preceding local report is still waiting for its host sequence.
			seq = 0
		}
		host.enqueue(app.CommandFailureUpdate{DismissSequence: seq})
	}
	w.ackCommandFailureLocked()
	return true
}

func (w *Workspace) ackCommandFailureLocked() {
	w.commandFailure.text = ""
	if w.answerIsError || w.lastRefusal != nil {
		w.commandFailureAck = w.outputSeq.Load()
	}
}

// OperatorBoardFailure is used by the local owner transport and browser
// dismissal. Both compare against the status the owner saw.
func (w *Workspace) OperatorBoardFailure(update *app.CommandFailureUpdate) app.CommandFailureState {
	w.mu.Lock()
	var receipt app.CommandFailureReceipt
	var report string
	var changed bool
	if update != nil {
		receipt = w.hostFailureReceipts[update.TerminalID]
		// Apply and remember the update under the same lock. A timed-out
		// request can arrive again after a dismissal or a newer report.
		if update.TerminalID == "" || update.UpdateNumber > receipt.UpdateNumber {
			receipt = app.CommandFailureReceipt{UpdateNumber: update.UpdateNumber}
			if update.Text != "" {
				w.setCommandFailureLocked(update.Text)
				report = w.commandFailure.text
				w.state.LastOutput = activityTail(strings.TrimSpace(w.state.LastOutput + "\n" + report))
				receipt.ReportSequence = w.commandFailure.sequence
				changed = true
			} else if w.commandFailure.text != "" && w.commandFailure.sequence == update.DismissSequence {
				w.ackCommandFailureLocked()
				changed = true
			}
			if update.TerminalID != "" {
				if w.hostFailureReceipts == nil {
					w.hostFailureReceipts = make(map[string]app.CommandFailureReceipt)
				}
				w.hostFailureReceipts[update.TerminalID] = receipt
			}
		}
	}
	f := w.commandFailure
	w.mu.Unlock()
	if report != "" {
		w.addNote(report, true)
	}
	if changed {
		w.requestRepaint()
	}
	return app.CommandFailureState{Sequence: f.sequence, Text: f.text, Receipt: receipt}
}

// The Board's footer has room for one line, so a command answer of several
// lines (/status, /goal, /tasks, a usage text) opens in an overlay over the
// Board instead of showing only its last line. Like the help it scrolls
// with j/k and the page keys, and Esc or Enter closes it. Any other key
// closes it and goes on to do what it does, so a Board key acts and a
// command started with / is typed whole. A click or a newer run note
// closes ordinary answers. Background messages never open it: they are
// Activity lines (board_notes.go).

// answerHits are the places of the open answer box, drawn at x and y: a click on
// "Esc closes" or outside the box closes it.
func (w *Workspace) answerHits(box []string, x, y, cols, rows int) []boardHit {
	to := func(_ context.Context, key KeyEvent) { clickCall.answer(w, key) }
	esc := KeyEvent{Type: KeyEsc}
	hits := wordHits(box, []clickWord{
		{text: "Esc closes", id: "answer", key: esc, to: to},
		{text: "j/k scroll", id: "answer:scroll", key: KeyEvent{Type: KeyPgDn}, to: to, free: true},
		{text: "c copy link", id: "answer:copy", key: KeyEvent{Type: KeyRune, Rune: 'c'}, to: to, free: true},
	})
	for i := range hits {
		hits[i].row, hits[i].x0, hits[i].x1 = hits[i].row+y, hits[i].x0+x, hits[i].x1+x
	}
	outside := func(row, x0, x1 int) {
		if x1 > x0 {
			hits = append(hits, boardHit{kind: hitKey, row: row, x0: x0, x1: x1, id: "answer", key: esc, to: to})
		}
	}
	for row := range rows {
		if row < y || row >= y+len(box) {
			outside(row, 0, cols)
			continue
		}
		outside(row, 0, x)
		outside(row, x+VisibleLen(box[row-y]), cols)
	}
	return hits
}

// boardAnswerText is an unread multiline answer or refusal.
// Only an answer to the operator's own command counts: a background
// message (RecordActivity) changes neither the answer nor its number.
func (w *Workspace) boardAnswerText() string {
	w.mu.RLock()
	out, isError := w.answer, w.answerIsError
	seq, dismissed := w.outputSeq.Load(), w.commandFailureAck
	w.mu.RUnlock()
	if seq == w.boardUI.ackSeq || seq == dismissed {
		return ""
	}
	if w.stepAnswer(out, isError) {
		return ""
	}
	return boardAnswerOverlayText(out, isError)
}

// stepAnswer reports the short answer to a step of Manual. The Console says it
// above the prompt, where it covers no card and takes no click away.
func (w *Workspace) stepAnswer(out string, isError bool) bool {
	if isError || len(out) > 400 || strings.Count(strings.TrimSpace(out), "\n") > 2 || w.mountedConsole() == nil || !w.onBoardHome() {
		return false
	}
	words := strings.Fields(w.GetUIState().LastCommand)
	return len(words) > 1 && words[0] == "/marshal" && oneOf(words[1], "build", "review", "merge", "return", "check", "close", "drop")
}

func boardAnswerOverlayText(out string, isError bool) string {
	if !isError && !multiLine(out) {
		return ""
	}
	if isError && !multiLine(out) && strings.HasSuffix(out, "The details are in .marshal/logs/tui-errors.log.") {
		out = strings.TrimSpace(strings.TrimSuffix(out, "The details are in .marshal/logs/tui-errors.log."))
		out += "\nOpen Ctrl+K for Board actions or type /help."
	}
	return out
}

func multiLine(s string) bool {
	return strings.Contains(strings.TrimSpace(s), "\n")
}

// closeBoardAnswer marks the open answer overlay as read, as Esc does; F11
// uses it so the popup does not stay over the chat it opens.
func (w *Workspace) closeBoardAnswer() {
	if out := w.boardAnswerText(); out != "" {
		w.boardUI.ack, w.boardUI.ackSeq, w.boardUI.answerScroll = out, w.outputSeq.Load(), 0
	}
}

// handleBoardAnswerKey is the answer overlay's keys while it is open.
func (w *Workspace) handleBoardAnswerKey(event KeyEvent) bool {
	if !w.boardVisible() || w.diffViewer.IsOpen() || w.palette.IsOpen() || w.composing() || w.inboxView.Confirming() {
		return false
	}
	seq := w.outputSeq.Load()
	out := w.boardAnswerText()
	if out == "" {
		return false
	}
	if event.Type == KeyRune && event.Rune == 'c' {
		if isWebLinkReply(out) {
			link := w.answerDestination(out, seq)
			if link == "" {
				return false
			}
			sure, err := w.copyBoardLink(link)
			note := "Clipboard: link copied."
			if err != nil {
				note = "Clipboard unavailable. Select the link above."
				w.recordBoardCommandFailure(note)
			} else if !sure {
				note = "Clipboard: link sent to the terminal. Check that it pastes."
			}
			base, _, _ := strings.Cut(out, "\nClipboard")
			w.setOutput(base+"\n"+note, false)
			return true
		}
	}
	ui := &w.boardUI
	switch {
	case isRune(event, 'D') && ui.taskDropTarget != "" && out == ui.taskDropCard:
		target := ui.taskDropTarget
		_, task, _ := strings.Cut(target, "/")
		w.askKeyStep(event, "drop "+task+" and keep its branch", func() {
			w.runCommand(w.workers.context(), "/marshal drop "+target)
		})
	case event.Type == KeyDown || event.Type == KeyRune && event.Rune == 'j':
		ui.answerScroll = min(ui.answerMax, ui.answerScroll+1)
	case event.Type == KeyUp || event.Type == KeyRune && event.Rune == 'k':
		ui.answerScroll = max(0, ui.answerScroll-1)
	case event.Type == KeyPgDn:
		ui.answerScroll = min(ui.answerMax, ui.answerScroll+10)
	case event.Type == KeyPgUp:
		ui.answerScroll = max(0, ui.answerScroll-10)
	case event.Type == KeyHome:
		ui.answerScroll = 0
	case event.Type == KeyEnd:
		ui.answerScroll = ui.answerMax
	case event.Type == KeyEsc || event.Type == KeyEnter:
		w.clearCommandFailure()
		ui.ack, ui.ackSeq, ui.answerScroll = out, w.outputSeq.Load(), 0
	case w.answersCoveredCard(event):
		// The card under the box was not read: this key only uncovers it, and
		// it counts as new on the screen (cardTooNew).
		ui.ack, ui.ackSeq, ui.answerScroll = out, seq, 0
		w.cardPainted(boardCard{})
		w.setOutput(coveredCardNote, false)
	default:
		// Any other key closes the answer and still does what it does:
		// a Board key acts, and a command starts with its /.
		ui.ack, ui.ackSeq, ui.answerScroll = out, w.outputSeq.Load(), 0
		return false
	}
	return true
}

const coveredCardNote = "That key answered nothing: a card waits here. Read it, then press its key."

// answersCoveredCard reports a key that would answer the card of the Board
// while a box lies over it.
func (w *Workspace) answersCoveredCard(event KeyEvent) bool {
	if event.Type != KeyRune || w.boardUI.decisionRev == "" || w.nativeChatFocused() || w.anyBodyView() {
		return false
	}
	if event.Rune == 'y' || event.Rune == 'n' {
		return true
	}
	now := time.Now()
	d, ok := w.v2HomeDecisionNow(now)
	if w.boardUI.decisionFocus == focusDecision {
		d, ok = w.focusedDecisionNow(now)
	}
	return ok && slices.ContainsFunc(d.card.Actions, func(k vm.Key) bool { return k.Key == string(event.Rune) })
}

// boxOverBoard reports that a box lies over the Board in the next frame.
func (w *Workspace) boxOverBoard() bool {
	return w.palette.IsOpen() || w.boardHelp.Load() || w.marshalPickerOpen() ||
		w.boardAnswerText() != "" && !w.composing() && !w.inboxView.Confirming()
}

// taskAnswer is an answer that describes one task ("Task order-2 · building",
// the title, "by codex · review", "files: calc.py +1"), taken apart so the
// overlay can be titled by the task and lay its facts out in columns.
type taskAnswer struct {
	id, state, title string
	facts            [][2]string // label, value
	rest             []string
}

// parseTaskAnswer reads the text pageRowDetails writes for a task; ok is
// false for any other answer.
func parseTaskAnswer(text string) (taskAnswer, bool) {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	head, ok := strings.CutPrefix(lines[0], "Task ")
	if !ok || len(lines) < 2 {
		return taskAnswer{}, false
	}
	id, state, _ := strings.Cut(head, " · ")
	if id == "" || strings.ContainsAny(id, " \t") {
		return taskAnswer{}, false
	}
	t := taskAnswer{id: id, state: strings.TrimSpace(state)}
	lines = lines[1:]
	if !strings.HasPrefix(lines[0], "by ") && !strings.HasPrefix(lines[0], "files: ") && !strings.HasPrefix(lines[0], "waits: ") && !strings.HasPrefix(lines[0], "waits for you: ") {
		t.title, lines = lines[0], lines[1:]
	}
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "by "):
			who, review, _ := strings.Cut(strings.TrimPrefix(l, "by "), " · review")
			if who = strings.TrimSpace(who); who == "" {
				who = "—"
			}
			if review = strings.TrimSpace(review); review == "" {
				review = "—"
			}
			t.facts = append(t.facts, [2]string{"worker", who}, [2]string{"review", review})
		case strings.HasPrefix(l, "files: "):
			t.facts = append(t.facts, [2]string{"files", strings.TrimPrefix(l, "files: ")})
		case strings.HasPrefix(l, "waits for you: "):
			t.rest = append(t.rest, l)
		case strings.HasPrefix(l, "waits: "):
			t.facts = append(t.facts, [2]string{"waits", strings.TrimPrefix(l, "waits: ")})
		default:
			t.rest = append(t.rest, l)
		}
	}
	return t, true
}

// taskStateMark is a task state word as the Board's rows say it ("building",
// "review", "merged", "waiting", "cancelled") with its mark and colour, "" for
// a word it does not know.
func (v boardVisual) taskStateMark(word string) (mark, color string) {
	st := model.TaskState("")
	switch word {
	case "building":
		st = model.TaskWorking
	case "review":
		st = model.TaskReview
	case "merged":
		st = model.TaskMerged
	case "waiting":
		st = model.TaskQueued
	case "cancelled", "dropped":
		st = model.TaskCancelled
	default:
		return "", ""
	}
	mark = v.glyph(st)
	if st == model.TaskWorking && v.unicode() {
		mark = "●"
	}
	return mark, boardStateColor(st)
}

// answerTaskDropped reports whether an answer that describes one task was
// written while the task lived and the task is dropped (cancelled) now.
func answerTaskDropped(text string, b model.Board) bool {
	id := ""
	if t, ok := parseTaskAnswer(text); ok && t.state != "cancelled" && t.state != "dropped" {
		id = t.id
	} else if rest, found := strings.CutPrefix(doesNotCompileReason(text), "does not compile: "); found {
		// A refusal that names the task: "... (/marshal drop order-3)".
		if _, after, ok := strings.Cut(rest, "/marshal drop "); ok {
			id, _, _ = strings.Cut(after, ")")
		}
	}
	if id == "" {
		return false
	}
	for _, row := range b.Tasks {
		if row.ID == id {
			return row.State == model.TaskCancelled
		}
	}
	return false
}

// answerOverlay boxes a command answer w cells wide, at most h rows high and
// as tall as its text needs, scrolled down by scroll lines, and returns how
// far it can scroll. A blank row sits above and below the text. An answer
// about a task is titled by the task and puts its state first, then its
// facts in columns.
func (v boardVisual) answerOverlay(text string, isError bool, w, h, scroll int) ([]string, int) {
	inner := max(1, w-4-boxInset(w))
	title := " ANSWER "
	if name, output, ok := strings.Cut(text, "\n"); ok && strings.HasPrefix(name, workerTranscriptTitle) {
		title, text = " "+strings.TrimPrefix(name, workerTranscriptTitle)+" ", output
	}
	privateLink := isWebLinkReply(text)
	if privateLink {
		title = " WEB BOARD LINK "
		text = strings.TrimPrefix(text, webLinkHeading+"\n")
	}
	var lines []string
	if t, ok := parseTaskAnswer(text); ok && !isError {
		title = " " + t.id
		if t.title != "" {
			title += " · " + t.title
		}
		title += " "
		state := t.state
		if mark, color := v.taskStateMark(t.state); mark != "" {
			state = v.fg(color, mark+" "+t.state)
		}
		lines = append(lines, " "+state, "")
		labelW := 0
		for _, f := range t.facts {
			labelW = max(labelW, VisibleLen(f[0]))
		}
		for _, f := range t.facts {
			lines = append(lines, " "+v.fg("dim", PadRight(f[0], labelW))+"  "+f[1])
		}
		for _, l := range t.rest {
			l = cleanBoard(strings.ReplaceAll(l, "\t", "    "))
			if slices.Contains(taskDetailHeadings, l) {
				lines = append(lines, " "+v.fg("dim", strings.ToUpper(l)))
				continue
			}
			if VisibleLen(l)+1 > inner {
				for _, line := range wrapBoardDetail(l, max(1, inner-1)) {
					lines = append(lines, " "+line)
				}
				continue
			}
			lines = append(lines, " "+l)
		}
	} else {
		for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
			l = cleanBoard(strings.ReplaceAll(l, "\t", "    "))
			if VisibleLen(l)+1 > inner {
				for _, line := range wrapBoardDetail(l, max(1, inner-1)) {
					lines = append(lines, " "+line)
				}
				continue
			}
			lines = append(lines, " "+l)
		}
		if isError {
			title = v.fg("failed", title)
		}
	}
	var body []string
	for _, l := range lines {
		for VisibleLen(l) > inner {
			body = append(body, cellRange(l, 0, inner))
			l = cellRange(l, inner, VisibleLen(l))
		}
		body = append(body, l)
	}
	rows := max(1, h-4)
	maxScroll := max(0, len(body)-rows)
	scroll = min(max(0, scroll), maxScroll)
	body = body[scroll:min(len(body), scroll+rows)]
	hint := "Esc closes"
	if maxScroll > 0 {
		hint = "j/k scroll · " + count(maxScroll-scroll, "more line", "more lines") + " · Esc closes"
	}
	if privateLink {
		hint = "c copy link · " + hint
	}
	body = append(append([]string{""}, body...), "")
	return v.box(title, body, nil, hint, w, len(body)+2), maxScroll
}
