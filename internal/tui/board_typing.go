package tui

import (
	"context"
	"strings"
	"time"
	"unicode"
)

// Typed text on the Board. The Board's keys are single letters, so a
// sentence typed while the line to the Marshal is closed would otherwise run
// letter by letter as Board shortcuts.
// Only a deliberate single key press acts on the Board:
//
//   - A letter that came in one read with another letter or Enter (Burst),
//     except a / that starts it (it opens the command line, which the rest
//     is typed into),
//     a different letter close behind another (typingGap), a Space close
//     behind a letter (typingSpaceGap), an Enter close behind a letter the
//     Board took (typingSpaceGap: the Enter that ends a typed word, even one
//     whose o focused a card), a letter close behind the o that focused a
//     card (typingSpaceGap: "ok", "on it", which also closes that focus
//     again, as any typed text right after the o does), a paste, and every
//     key while typing was just
//     seen (typingHold, which each further typed letter extends) are typed
//     text: they are dropped, cancel anything armed, and the footer says so.
//     A letter no key takes starts that hold too (strayBoardKey).
//   - j and k are navigation: one right behind another is not typing, nor
//     is an Enter right behind them while no card has the focus (a key the
//     Board did not take is no navigation), and one dropped inside the
//     hold does not extend it, so moving fast through a list never locks
//     the Board's keys. A Space right behind them is still typing: it
//     would open the palette for the rest of a sentence ("kk now").
//   - Every letter and digit on the bare Board (no card in focus, no
//     question or line open) waits keySettle before it acts (holdBoardKey),
//     as do the keys that act at once elsewhere (y, q, a, w, m, t, g, an ask
//     letter, x on a hold): a letter in that time is typing, and the key
//     does nothing. Any other key, a click or a change of what the Board
//     shows in that time also cancels it; Esc or Backspace takes it back and
//     says so. Not held: j and k (navigation), o (it only focuses the
//     waiting card) and s (it opens the line to the Marshal; a sentence
//     typed straight after it keeps its s there).
//   - Every stop and every Accept asks first, and only Enter answers it, at
//     least confirmPause after it was asked, with no key in between
//     (deliberateConfirm): a burst of letters, or a sentence that ends in
//     Enter, never confirms one. An Enter that came too soon is refused
//     and the footer says so (tooSoonEnter).
//
// Only keys read from the terminal carry an arrival time (KeyEvent.At); a key
// Marshal makes itself (a click's key, a test) is a deliberate press.

const (
	// typingGap: a different letter this soon after the last one is typed.
	typingGap = 150 * time.Millisecond
	// typingSpaceGap: a Space this soon after a letter separates words; it
	// never opens the palette.
	typingSpaceGap = time.Second
	// typingHold: once text was typed, every key until this long after the
	// last typed one is typed too.
	typingHold = time.Second
	// keySettle: y and q act only when no letter follows this soon.
	keySettle = 400 * time.Millisecond
	// confirmPause: the Enter that confirms a stop or an Accept counts only
	// this long after the question was asked.
	confirmPause = 800 * time.Millisecond
	// yesPause: y already waited out keySettle and still requires a separate
	// Enter, so that Enter counts this soon after y settled, in Manual and
	// Auto alike: Enter a second after y does the step.
	yesPause = 250 * time.Millisecond
)

// boardCard is what one key answers on the Board: the decision or pause card,
// or the step on the From-you line.
type boardCard struct {
	decision, pause, delivery string
	manual                    manualTurn
}

// cardPainted notes the card of the frame that is drawn, the zero card for none.
func (w *Workspace) cardPainted(card boardCard) {
	if ui := &w.boardUI; card != ui.card {
		ui.card, ui.cardAt = card, time.Now()
	}
}

// cardTooNew reports a key from the terminal that came before its card was on the
// screen for handCardSettles. One card can take the place of another at any
// moment, and the key was meant for what was there before.
func (w *Workspace) cardTooNew(event KeyEvent) bool {
	return !event.At.IsZero() && w.keyDownAt(event).Sub(w.boardUI.cardAt) < handCardSettles
}

// boardTypedNote is the footer while typed text is dropped.
const boardTypedNote = "Typing does nothing on the Board: press s, then type to the Marshal. Nothing was done."

// boardTyping is what the Board knows of recent keys; the input loop alone
// reads and writes it.
type boardTyping struct {
	// keys counts every key the loop handled (not mouse reports).
	keys uint64
	// down is the key that is held, or was pressed last (keyDownAt).
	down heldKey
	// fromChat is set while the line to the Marshal stands in for the input of
	// a chat that is being replaced.
	fromChat bool
	// lastAt and lastRune are the last letter read from the terminal;
	// lastOff marks that it went to a text field, not to the Board, and
	// lastNav that it was j or k moving through a list (navigationKey).
	lastAt   time.Time
	lastRune rune
	lastOff  bool
	lastNav  bool
	// word is the letters typed close behind one another up to now, those a
	// key of the Board took among them (console_type.go).
	word []rune
	// boxAt is when typed letters opened the Console's message box.
	boxAt time.Time
	// holdUntil ends the typing hold.
	holdUntil time.Time
	// text: the last thing done on the Board was typing, however long ago. An
	// Enter alone may be the end of it and answers no card (typedEnter).
	text bool
	// settle is the y or q waiting out keySettle.
	settle *settledKey
	// ask is a step a single key asked about (y): only a deliberate Enter
	// does it.
	ask            *keyAsk
	confirmEnterAt time.Time
	// fromYou is the From-you line the Board last showed (noteFromYou).
	fromYou string
	// Two runs can offer identical words. Bind y to the painted turn.
	manualShown manualTurn
	deliveryRev string
	// focusAt is when an o read from the terminal put the focus on the
	// waiting card (focusedByKey), until a key shows it was pressed on
	// its own: a letter right behind it makes the o the first letter of
	// a typed word, and the focus it opened closes again.
	focusAt time.Time
}

// focusedByKey notes that event, an o read from the terminal, put the focus
// on the waiting card.
func (w *Workspace) focusedByKey(event KeyEvent) {
	w.typing.focusAt = event.At
}

// closeTypedFocus closes the focus the first letter of typed text opened
// ("ok go on", "open the plan"): the rest of the text is dropped, and an
// Enter after it must not reach a card the owner never meant to open.
func (w *Workspace) closeTypedFocus() {
	g := &w.typing
	if g.focusAt.IsZero() {
		return
	}
	g.focusAt = time.Time{}
	if w.boardUI.decisionFocus != "" {
		w.closeDecisionFocus()
	}
}

// keyAsk is the step a key asked about: when, what the question named, and
// what a deliberate Enter does.
type keyAsk struct {
	arm   keyArm
	fromY bool
	// A paused-card question checks its own revision when answered.
	pauseBound bool
	pause      time.Duration
	label      string
	act        func()
	prompt     string
}

// settledKey is a key that acts once keySettle passed with no letter: the
// key count and the place it was pressed on, both unchanged when it acts.
type settledKey struct {
	at    time.Time
	keys  uint64
	place boardPlace
}

// boardPlace is what the Board shows: a settled key acts only where it was
// pressed.
type boardPlace struct {
	visible, composing, palette, picker, marshalPicker, inbox, diff bool
	host, mem, prov, ver, sec, plan, arch                           bool
	homePage, decisionFocus, decisionRev                            string
}

// boardPlaceNow is what the Board shows now.
func (w *Workspace) boardPlaceNow() boardPlace {
	return boardPlace{
		visible: w.boardVisible(), composing: w.composing(), palette: w.palette.IsOpen(),
		picker: w.pickerOpen(), marshalPicker: w.marshalPickerOpen(),
		inbox: w.inboxView.Confirming(), diff: w.diffViewer.IsOpen(),
		host: w.hostView.Load(), mem: w.memView.Load(), prov: w.provView.Load(),
		ver: w.verView.Load(), sec: w.secView.Load(), plan: w.planView.Load(), arch: w.archView.Load(),
		homePage: w.boardUI.homePage, decisionFocus: w.boardUI.decisionFocus, decisionRev: w.boardUI.decisionRev,
	}
}

// keyArm is a question a key asked (stop the run, stop everything, accept):
// when and after which key.
type keyArm struct {
	armed bool
	at    time.Time
	keys  uint64
}

// keySettleAfter runs f after d; tests replace it.
var keySettleAfter = func(d time.Duration, f func()) { time.AfterFunc(d, f) }

// keyTime is when event arrived, or now for a key Marshal made itself.
func keyTime(event KeyEvent) time.Time {
	if !event.At.IsZero() {
		return event.At
	}
	return time.Now()
}

// A held key looks to a program like the same key pressed again and again: the
// first repeat comes after a longer pause, the others close behind one another.
const (
	// keyRepeatDelay is the longest usual pause before the first repeat.
	keyRepeatDelay = time.Second
	// keyRepeatGap is the longest usual pause between two repeats.
	keyRepeatGap = 300 * time.Millisecond
)

// heldKey is the last key read from the terminal and when it went down.
type heldKey struct {
	key      KeyType
	letter   rune
	at, down time.Time
}

// keyDownAt is when the key of event went down: event's own time, or for a
// repeat of a held key the time of the first press. A repeat never answers what
// was drawn after that. The same key pressed again within keyRepeatDelay counts
// as its repeat once; the next press after a pause is a new one. Asking twice
// about one event gives the same answer.
func (w *Workspace) keyDownAt(event KeyEvent) time.Time {
	last := &w.typing.down
	switch gap := event.At.Sub(last.at); {
	case event.At.IsZero():
		return time.Now()
	case event.Type == last.key && event.Rune == last.letter && gap >= 0 &&
		(gap < keyRepeatGap || gap < keyRepeatDelay && last.at.Equal(last.down)):
		last.at = event.At
	default:
		*last = heldKey{key: event.Type, letter: event.Rune, at: event.At, down: event.At}
	}
	return last.down
}

// countKey counts event as handled; a mouse press cancels a settling key.
// A key handed back by holdBoardKey was counted when it came.
func (w *Workspace) countKey(event KeyEvent) {
	if event.settled {
		return
	}
	if event.Type == KeyMouse && !event.MouseRelease && event.MouseButton&32 == 0 {
		w.typing.settle, w.typing.text = nil, false
	}
	if event.Type == KeyMouse || event.Type == KeyUnknown {
		return
	}
	w.typing.keys++
	w.keyDownAt(event)
}

// armKey records a question event asked.
func (w *Workspace) armKey(event KeyEvent) keyArm {
	return keyArm{armed: true, at: keyTime(event), keys: w.typing.keys}
}

// deliberateConfirm reports whether event answers the question armed by a:
// Enter, the very next key after the question, not part of typed text and,
// for a key read from the terminal, at least confirmPause after it.
func (w *Workspace) deliberateConfirm(a keyArm, event KeyEvent) bool {
	return w.confirmAfter(a, event, confirmPause)
}

func (w *Workspace) confirmAfter(a keyArm, event KeyEvent, pause time.Duration) bool {
	// The loop counts each key before it is handled, so the answer is the
	// count after the question's; a key Marshal handed straight to the
	// Board (a click's key, a test) is not counted.
	if event.Type != KeyEnter || event.Burst || !a.armed || w.typing.keys-a.keys > 1 {
		return false
	}
	if event.At.IsZero() {
		return true
	}
	return event.At.Sub(a.at) >= pause
}

// tooSoonEnter reports whether event failed deliberateConfirm only because
// it came less than confirmPause after the question: the owner pressed the
// right key, too quickly, and the footer says so.
func (w *Workspace) tooSoonEnter(a keyArm, event KeyEvent) bool {
	return event.Type == KeyEnter && !event.Burst && a.armed && w.typing.keys-a.keys <= 1 &&
		!event.At.IsZero() && event.At.Sub(a.at) < confirmPause
}

// tooSoonNote is the footer for an Enter that came too soon: what was not
// done, and how to do it.
func tooSoonNote(notDone, again string) string {
	return "That Enter came too soon, so " + notDone + ". " + again
}

// keyQuestionOpen reports whether a key asked a question that only a
// deliberate Enter answers: that Enter is judged by deliberateConfirm,
// which refuses one that came too soon and says so.
func (w *Workspace) keyQuestionOpen() bool {
	if w.consoleQuestionOpen() {
		return true
	}
	g := &w.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.armed
}

// consoleQuestionOpen is keyQuestionOpen without the changed-files undo,
// which the Console asks and answers on its own card.
func (w *Workspace) consoleQuestionOpen() bool {
	if kind, _ := w.quitAsking(); kind != quitAskNone {
		return true
	}
	if w.paletteStop.command != "" || w.boardUI.decisionStop || w.v2PlanArmed() != "" || w.typing.ask != nil {
		return true
	}
	return w.inboxView.Confirming() && !w.inboxView.WantsText()
}

// navigationKey reports whether r moves through a list: j and k.
func navigationKey(r rune) bool { return r == 'j' || r == 'k' }

// wordAfterS reports whether event goes on with a word that began with s. A
// lone s opens an empty line; it belongs to the text only when the first letter
// follows at typing speed, as in "salom".
func (g *boardTyping) wordAfterS(event KeyEvent) bool {
	gap := event.At.Sub(g.lastAt)
	return !g.lastOff && g.lastRune == 's' && !g.lastAt.IsZero() && gap >= 0 && gap < typingGap && unicode.IsLetter(event.Rune)
}

// boardTypingApplies reports whether Board keys have the keyboard: the line
// to the Marshal is closed and no palette or text field is open. The
// pickers take single keys too (a digit or Enter chooses), so typed text
// there is judged as on the Board: it chooses nothing.
func (w *Workspace) boardTypingApplies() bool {
	if !w.boardVisible() || w.composing() || w.completionOpen || w.palette.IsOpen() {
		return false
	}
	return !(w.inboxView.Confirming() && w.inboxView.WantsText())
}

// boardTypingKey takes event when it is typed text on the Board (see the
// top of this file); it reports whether it took it.
func (w *Workspace) boardTypingKey(event KeyEvent) bool {
	if event.settled {
		// Judged when it came; it waited out keySettle since.
		return false
	}
	g := &w.typing
	printable := event.Type == KeyRune || event.Type == KeyEnter || event.Type == KeyPaste
	pending := g.settle
	if printable {
		// A letter while y or q waits out keySettle: they were typed.
		g.settle = nil
	}
	if pending != nil && (event.Type == KeyEsc || event.Type == KeyBackspace) {
		// The owner took back the key that waits: nothing acts, and the
		// Esc itself closes nothing.
		g.settle = nil
		w.setOutput(boardTakenBackNote, false)
		return true
	}
	if !printable && event.Type != KeyMouse && event.Type != KeyUnknown || !w.boardTypingApplies() {
		g.text = false
	}
	if !w.boardTypingApplies() {
		if event.Type == KeyRune {
			if g.wordAfterS(event) && w.say.open.Load() && w.composer.Text() == "" {
				w.composer.SetText("s")
			}
			g.lastAt, g.lastRune, g.lastOff = event.At, event.Rune, true
		}
		return false
	}
	now := event.At
	stamped := !now.IsZero()
	g.noteWord(event)
	if w.cardTakesNumber(event, pending != nil) {
		// The number is the card's: it neither ends nor begins a word.
		g.holdUntil, g.word, g.text = time.Time{}, nil, false
	}
	held := stamped && now.Before(g.holdUntil)
	// typed: the key itself is typed text; held: it only falls in the hold.
	typed := false
	switch event.Type {
	case KeyPaste:
		typed = true
	case KeyRune:
		if event.Rune == '/' {
			// / opens the command line, where the text after it goes: a
			// command typed in one go, or right after text written to the
			// Marshal, reaches it. Close behind a key the Board took (j/quit)
			// or inside text typed on the Board (the hold) it is typed.
			typed = pending != nil || held ||
				stamped && !g.lastOff && !g.lastAt.IsZero() && now.Sub(g.lastAt) < typingGap
			g.lastAt, g.lastRune, g.lastOff, g.lastNav = event.At, event.Rune, false, false
			break
		}
		gap := time.Duration(-1)
		if stamped && !g.lastAt.IsZero() {
			gap = now.Sub(g.lastAt)
		}
		// A letter right behind the o that focused a card: "ok", "on it".
		// The o was the first letter of a word, at any ordinary typing
		// pace, and this letter is no key of the card it opened.
		afterFocus := !g.focusAt.IsZero() && g.lastAt.Equal(g.focusAt) && gap >= 0 && gap < typingSpaceGap
		// j or k right behind j or k (or alone) moves through a list.
		nav := navigationKey(event.Rune) && (g.lastNav || g.lastOff || gap < 0 || gap >= typingSpaceGap)
		typed = event.Burst || pending != nil || afterFocus
		if afterFocus {
			nav = false
		}
		if gap >= 0 && !nav {
			if event.Rune == ' ' && gap < typingSpaceGap || event.Rune != g.lastRune && gap < typingGap {
				typed = true
			}
		}
		if held && !typed && !navigationKey(event.Rune) {
			// A letter inside the hold is more of the text: it keeps the
			// hold; j or k there is dropped without extending it.
			typed = true
		}
		g.lastAt, g.lastRune, g.lastOff, g.lastNav = event.At, event.Rune, false, nav
	case KeyEnter:
		if w.consoleCardAsks() {
			// The card judges it, and says so when it came too soon.
			break
		}
		typed = event.Burst || pending != nil
		// The Enter that ends a word typed on the Board: close behind a
		// letter the Board took, not j or k moving through a list (on a
		// focused card they move nothing: "jk" then Enter is a word). While
		// a key's question is open, deliberateConfirm judges it instead
		// and says why it was refused. In a picker, Enter chooses: j or k
		// right before it are letters too ("ok⏎" chose a Marshal); the
		// arrows move it at once.
		nav := g.lastNav && w.boardUI.decisionFocus == "" && !w.pickerOpen() && !w.marshalPickerOpen()
		if stamped && !g.lastOff && !nav && !g.lastAt.IsZero() && now.Sub(g.lastAt) < typingSpaceGap &&
			!w.keyQuestionOpen() {
			typed = true
		}
	}
	if !typed && !held && w.typedEnter(event) {
		w.setOutput(boardTypedEnterNote, false)
		return true
	}
	if !typed && !held {
		if printable && stamped && !now.Equal(g.focusAt) {
			// A key pressed on its own after the o: the focus stays.
			g.focusAt = time.Time{}
		}
		return false
	}
	if typed && w.typeFromKeys(event) {
		return true
	}
	// Typed text: a focus its first letter opened closes with it.
	w.closeTypedFocus()
	if typed && event.Type == KeyEnter && w.mountedConsole() != nil {
		w.typedOnBoard(keyTime(event))
		w.setOutput(consoleEarlyEnterNote, false)
	} else if typed {
		w.typedOnBoard(keyTime(event))
	} else {
		// j, k or an Enter inside the hold: dropped, the hold not
		// extended.
		w.droppedOnBoard()
	}
	return true
}

// typedEnter reports an Enter that would answer the card on the Board although
// text was typed there before it. The card's own key, then Enter, answers it.
func (w *Workspace) typedEnter(event KeyEvent) bool {
	ui := &w.boardUI
	return event.Type == KeyEnter && !event.At.IsZero() && w.typing.text && !w.consoleCardAsks() && !w.keyQuestionOpen() &&
		(ui.decisionRev != "" || ui.homePauseRev != "" || ui.decisionFocus != "")
}

const boardTypedEnterNote = "You typed text on the Board, so Enter alone answers nothing. Press the card's own key, then Enter."

// boardTakenBackNote is the footer when Esc or Backspace took back a key
// that waited out keySettle.
const boardTakenBackNote = "Nothing was done."

// holdBoardKey holds a letter or digit for the bare Board until keySettle
// passed with no key after it, then hands it back to the Board, which acts
// on it at once: the first letter of a typed word never acts (a digit
// opened a view, r, i and c a page, d the diff, M chose Manual mode). On a
// focused card a letter is not held: there every key that changes anything
// asks first and takes a deliberate Enter. It reports whether it held
// event.
func (w *Workspace) holdBoardKey(ctx context.Context, event KeyEvent) bool {
	if event.settled || event.At.IsZero() || event.Type != KeyRune {
		return false
	}
	r := event.Rune
	// A Space that would open the palette waits too: a sentence that starts
	// with a Space ("  merge it") typed its words into the palette, and its
	// Enter ran the entry they matched. Ctrl+K opens the palette at once.
	space := r == ' ' && !w.pickerOpen() && !w.marshalPickerOpen()
	if !space && (!unicode.IsLetter(r) && !unicode.IsDigit(r) || navigationKey(r) || r == 'o' || r == 's') {
		return false
	}
	// In a picker every letter and digit waits too: a digit chooses a row.
	if !w.boardTypingApplies() || w.keyQuestionOpen() || w.stopAsk.Load() || w.boardHelp.Load() ||
		w.inboxView.Confirming() || w.diffViewer.IsOpen() || w.nativeChatFocused() || w.boardUI.decisionFocus != "" {
		return false
	}
	back := event
	back.settled = true
	w.settleKey(event, func() {
		if w.handleTerminalKey(ctx, back) {
			w.requestExit()
		}
	})
	return true
}

// typedOnBoard drops typed text: it holds the Board's keys off for
// typingHold, cancels every question a key asked, and says so.
func (w *Workspace) typedOnBoard(at time.Time) {
	w.typing.holdUntil, w.typing.text = at.Add(typingHold), true
	w.droppedOnBoard()
}

// droppedOnBoard drops a key inside the hold: it cancels every question a
// key asked, and says so.
func (w *Workspace) droppedOnBoard() {
	w.typing.settle = nil
	w.cancelKeyQuestions()
	w.setOutput(boardTypedNote, false)
}

// cancelKeyQuestions cancels what a key armed and still waits for its
// answer: the quit question, the Stop confirmation, a
// plan reply or Accept, and a permission decision that reads no text.
func (w *Workspace) cancelKeyQuestions() {
	if kind, _ := w.quitAsking(); kind != quitAskNone {
		w.closeQuitAsk()
	}
	w.typing.ask = nil
	if w.marshalPickerOpen() {
		// Typed text chooses no Marshal: the picker closes, nothing changed.
		w.closeMarshalPicker()
	}
	w.stopAsk.Store(false)
	w.paletteStop = paletteStop{}
	w.boardUI.decisionStop = false
	s := w.v2CardState()
	s.mu.Lock()
	s.planArmed, s.planArm = "", keyArm{}
	s.mu.Unlock()
	if w.inboxView.Confirming() && !w.inboxView.WantsText() {
		w.inboxView.Cancel()
	}
}

// settleKey runs act for event once keySettle passed with no letter after
// it, on the input loop; a key Marshal made itself acts at once. Any other
// key (Esc, an arrow, Tab), a click, or a change of what the Board shows in
// that time cancels it: the key acts only where it was pressed.
func (w *Workspace) settleKey(event KeyEvent, act func()) {
	if event.At.IsZero() || event.settled {
		act()
		return
	}
	p := &settledKey{at: event.At, keys: w.typing.keys, place: w.boardPlaceNow()}
	w.typing.settle = p
	manual, delivery := w.typing.manualShown, w.typing.deliveryRev
	keySettleAfter(keySettle, func() {
		w.postUI(w.workers.context(), func() {
			if w.typing.settle != p {
				return
			}
			w.typing.settle = nil
			if w.typing.keys != p.keys || w.boardPlaceNow() != p.place {
				return
			}
			if isRune(event, 'y') && (manual != w.typing.manualShown || delivery != w.typing.deliveryRev) {
				return
			}
			act()
		})
	})
}

// paletteStop is a stop or a Manual step the palette chose: its command, when
// it asked, the question, and the step's words ("merge T1"), empty for a stop.
type paletteStop struct {
	command string
	prompt  string
	arm     keyArm
	step    string
}

// paletteStops are the palette's commands that stop work; each asks first,
// as their keys do (q, s, Enter), so a filter typed into the palette and an
// Enter never stop anything. Ctrl+X asks too: a second Ctrl+X stops.
var paletteStops = map[string]string{
	"/stop": strings.Replace(stopRunAsk, "? ", "? "+yesNoWords+" ", 1),
}

// askPaletteStop asks before a stop or a Manual step chosen in the palette
// with event (its Enter); it reports whether a is one.
func (w *Workspace) askPaletteStop(event KeyEvent, a PaletteAction) bool {
	prompt, ok := paletteStops[strings.TrimSpace(a.Command)]
	step := ""
	if strings.HasPrefix(a.ID, "manual.") && !strings.HasPrefix(a.ID, "manual.return/") {
		// Their names are everyday words: " merge" typed as a sentence opens
		// the palette with its Space and finds the row.
		step = strings.TrimPrefix(a.Command, "/marshal ")
		switch a.ID {
		case finalCheckRow:
			step = "run the final check"
		case finishRunRow:
			step = "finish the run"
		}
		prompt, ok = keyStepAsk(step), true
	}
	if !ok || a.Inbox != "" || a.View || a.Key != nil {
		return false
	}
	w.paletteStop = paletteStop{command: a.Command, prompt: prompt, arm: w.armKey(event), step: step}
	w.setOutput(prompt, false)
	return true
}

// handlePaletteStopKey answers a stop the palette asked about: a deliberate
// Enter runs it, any other key cancels. It reports whether it took the key
// and whether the workspace exits.
func (w *Workspace) handlePaletteStopKey(ctx context.Context, event KeyEvent) (took, exit bool) {
	p := w.paletteStop
	if p.command == "" || event.Type == KeyMouse || event.Type == KeyUnknown {
		return false, false
	}
	w.paletteStop = paletteStop{}
	if !w.deliberateConfirm(p.arm, event) {
		nothing := "nothing was stopped"
		if p.step != "" {
			nothing = "nothing was done"
		}
		if w.tooSoonEnter(p.arm, event) {
			w.setOutput(tooSoonNote(nothing, "Choose it in the palette again, then press Enter a moment later."), true)
			return true, false
		}
		w.setOutput("N"+nothing[1:]+".", false)
		return true, false
	}
	w.runCommand(ctx, p.command)
	return true, w.commandExitRequested()
}

// holdAfterStray starts the typing hold after a letter no key took: the
// next letters of the word it began are typed too.
func (w *Workspace) holdAfterStray(event KeyEvent) {
	// A j or k no key took moved nothing: it is no navigation.
	w.typing.lastNav = false
	if event.At.IsZero() {
		return
	}
	w.typing.holdUntil, w.typing.text = event.At.Add(typingHold), true
}

// askKeyStep asks before act, the step a key read from the terminal named
// (label): the question shows once the key settled, and only Enter, pressed
// on its own a moment later, does it (handleKeyAsk). A key Marshal made
// itself (a click, a test) acts at once.
func (w *Workspace) askKeyStep(event KeyEvent, label string, act func()) {
	if event.At.IsZero() {
		act()
		return
	}
	if label == "" {
		label = "do the step From you names"
	}
	prompt := keyStepAsk(label)
	fromY := isRune(event, 'y')
	pause := confirmPause
	if fromY {
		prompt = strings.Replace(prompt, "any other key: nothing is done", "y keeps waiting · other keys cancel", 1)
		pause = yesPause
	}
	w.typing.ask = &keyAsk{arm: keyArm{armed: true, at: event.At.Add(keySettle), keys: w.typing.keys}, fromY: fromY, pause: pause, label: label, act: act, prompt: prompt}
	w.setOutput(prompt, false)
}

// ignoreRepeatedYes keeps the original confirmation and its time guard.
func (w *Workspace) ignoreRepeatedYes(event KeyEvent) bool {
	ask := w.typing.ask
	if ask == nil || !ask.fromY || !isRune(event, 'y') {
		return false
	}
	if w.typing.keys-ask.arm.keys == 1 {
		ask.arm.keys++
	}
	return true
}

// keyStepAsk is the question before the step label names. The words to click and
// the key have to fit an 80-column pane, so a long label ("tell the Marshal what
// to change") is named only once, behind them.
func keyStepAsk(label string) string {
	ask := yesNoWords + " Wait a moment, then ⏎ to " + label
	if named := upperFirst(label) + "? " + ask; VisibleLen(named) <= 78 {
		ask = named
	}
	return ask + " · any other key: nothing is done"
}

// handleKeyAsk answers the step a key asked about: a deliberate Enter does
// it, any other key cancels. It reports whether it took the key.
func (w *Workspace) handleKeyAsk(event KeyEvent) bool {
	a := w.typing.ask
	if a == nil || event.Type == KeyMouse || event.Type == KeyUnknown {
		return false
	}
	w.typing.ask = nil
	if a.fromY && event.Type == KeyEnter {
		w.typing.confirmEnterAt = event.At
	}
	switch {
	case w.confirmAfter(a.arm, event, a.pause):
		// The question is answered: its prompt leaves the footer. A step
		// that says nothing itself (confirm all) left "Wait a moment,
		// then ⏎ to confirm all" there after the requirements were
		// confirmed.
		w.retireFooterPrompt(a.prompt)
		w.typing.text = false
		a.act()
	case event.Type == KeyEnter && !event.Burst && !event.At.IsZero() && event.At.Sub(a.arm.at) < a.pause:
		w.setOutput(tooSoonNote("nothing was done", "Press y, then Enter a moment later."), true)
	default:
		w.setOutput(boardTakenBackNote, false)
	}
	return true
}

// retireFooterPrompt takes prompt out of the footer while it is still the
// last thing said there; a newer answer stays.
func (w *Workspace) retireFooterPrompt(prompt string) {
	w.mu.RLock()
	last := w.state.LastOutput
	w.mu.RUnlock()
	if last != prompt {
		return
	}
	w.boardUI.ack, w.boardUI.ackSeq = last, w.outputSeq.Load()
}

// noteFromYou follows the From-you line, the step that waits for the owner.
// When it changes, a question y asked about the old step goes, and with it
// its prompt in the footer while nothing newer was said: Enter would
// otherwise answer a question about a step that is no longer there. Every
// other footer line stays. It reports whether it cleared the footer.
func (w *Workspace) noteFromYou(line string) bool {
	g := &w.typing
	changed := g.fromYou != "" && line != g.fromYou
	g.fromYou = line
	if !changed || g.ask == nil || g.ask.pauseBound {
		return false
	}
	prompt := g.ask.prompt
	g.ask = nil
	w.mu.RLock()
	last := w.state.LastOutput
	w.mu.RUnlock()
	seq := w.outputSeq.Load()
	if last != prompt || seq == w.boardUI.ackSeq {
		// This paint still shows the question; the next one shows the answer
		// that came while it waited.
		w.requestRepaint()
		return false
	}
	w.boardUI.ack, w.boardUI.ackSeq = last, seq
	return true
}

// footerShowsAnswer reports whether the footer line shows the last answer:
// no line, question or armed key takes it (board_live.go's status order).
func (w *Workspace) footerShowsAnswer() bool {
	if w.composer.Text() != "" || w.say.open.Load() || w.interruptArmed {
		return false
	}
	kind, _ := w.quitAsking()
	return kind == quitAskNone
}
