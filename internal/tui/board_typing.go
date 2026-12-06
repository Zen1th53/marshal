package tui

import (
	"context"
	"strings"
	"time"
)

// Typed text on the Board. The Board's keys are single letters, so a
// sentence typed while the line to the Marshal is closed would otherwise run
// letter by letter as keys: q quits, s then stops everything, x stops a run.
// Only a deliberate single key press acts on the Board:
//
//   - A letter that came in one read with another letter or Enter (Burst),
//     except a / that starts it (it opens the command line, which the rest
//     is typed into),
//     a different letter close behind another (typingGap), a Space close
//     behind a letter (typingSpaceGap), a paste, and every key while typing
//     was just seen (typingHold, which each such key extends) are typed
//     text: they are dropped, cancel anything armed, and the footer says so.
//     A letter no key takes starts that hold too (strayBoardKey).
//   - y and q, the keys that act at once, wait keySettle before acting; a
//     letter in that time is typing, and the key does nothing.
//   - Every stop and every Accept asks first, and only Enter answers it, at
//     least confirmPause after it was asked, with no key in between
//     (deliberateConfirm): a burst of letters, or a sentence that ends in
//     Enter, never confirms one.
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
)

// boardTypedNote is the footer while typed text is dropped.
const boardTypedNote = "Typing does nothing on the Board, and nothing was done: s opens the line to the Marshal, then type."

// boardTyping is what the Board knows of recent keys; the input loop alone
// reads and writes it.
type boardTyping struct {
	// keys counts every key the loop handled (not mouse reports).
	keys uint64
	// lastAt and lastRune are the last letter read from the terminal;
	// lastOff marks that it went to a text field, not to the Board.
	lastAt   time.Time
	lastRune rune
	lastOff  bool
	// holdUntil ends the typing hold.
	holdUntil time.Time
	// settle is the y or q waiting out keySettle.
	settle *settledKey
}

// settledKey is a key that acts once keySettle passed with no letter.
type settledKey struct {
	at time.Time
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

// countKey counts event as handled.
func (w *Workspace) countKey(event KeyEvent) {
	if event.Type == KeyMouse || event.Type == KeyUnknown {
		return
	}
	w.typing.keys++
}

// armKey records a question event asked.
func (w *Workspace) armKey(event KeyEvent) keyArm {
	return keyArm{armed: true, at: keyTime(event), keys: w.typing.keys}
}

// deliberateConfirm reports whether event answers the question armed by a:
// Enter, the very next key after the question, not part of typed text and,
// for a key read from the terminal, at least confirmPause after it.
func (w *Workspace) deliberateConfirm(a keyArm, event KeyEvent) bool {
	// The loop counts each key before it is handled, so the answer is the
	// count after the question's; a key Marshal handed straight to the
	// Board (a click's key, a test) is not counted.
	if event.Type != KeyEnter || event.Burst || !a.armed || w.typing.keys-a.keys > 1 {
		return false
	}
	if event.At.IsZero() {
		return true
	}
	return event.At.Sub(a.at) >= confirmPause
}

// boardTypingApplies reports whether Board keys have the keyboard: the line
// to the Marshal is closed and no picker, palette or text field is open.
func (w *Workspace) boardTypingApplies() bool {
	if !w.boardVisible() || w.composing() || w.completionOpen || w.palette.IsOpen() ||
		w.pickerOpen() || w.marshalPickerOpen() {
		return false
	}
	return !(w.inboxView.Confirming() && w.inboxView.WantsText())
}

// boardTypingKey takes event when it is typed text on the Board (see the
// top of this file); it reports whether it took it.
func (w *Workspace) boardTypingKey(event KeyEvent) bool {
	g := &w.typing
	printable := event.Type == KeyRune || event.Type == KeyEnter || event.Type == KeyPaste
	pending := g.settle
	if printable {
		// A letter while y or q waits out keySettle: they were typed.
		g.settle = nil
	}
	if !w.boardTypingApplies() {
		if event.Type == KeyRune {
			g.lastAt, g.lastRune, g.lastOff = event.At, event.Rune, true
		}
		return false
	}
	now := event.At
	stamped := !now.IsZero()
	typing := false
	switch event.Type {
	case KeyPaste:
		typing = true
	case KeyRune:
		if event.Rune == '/' {
			// / opens the command line, where the text after it goes: a
			// command typed in one go, or right after text written to the
			// Marshal, reaches it. Close behind a key the Board took (j/quit)
			// or inside text typed on the Board (the hold) it is typed.
			typing = pending != nil || stamped && now.Before(g.holdUntil) ||
				stamped && !g.lastOff && !g.lastAt.IsZero() && now.Sub(g.lastAt) < typingGap
			g.lastAt, g.lastRune, g.lastOff = event.At, event.Rune, false
			break
		}
		typing = event.Burst || pending != nil
		if stamped {
			if now.Before(g.holdUntil) {
				typing = true
			}
			if !g.lastAt.IsZero() {
				gap := now.Sub(g.lastAt)
				if event.Rune == ' ' && gap < typingSpaceGap || event.Rune != g.lastRune && gap < typingGap {
					typing = true
				}
			}
		}
		g.lastAt, g.lastRune, g.lastOff = event.At, event.Rune, false
	case KeyEnter:
		typing = event.Burst || pending != nil || stamped && now.Before(g.holdUntil)
	}
	if !typing {
		return false
	}
	w.typedOnBoard(keyTime(event))
	return true
}

// typedOnBoard drops typed text: it holds the Board's keys off for
// typingHold, cancels every question a key asked, and says so.
func (w *Workspace) typedOnBoard(at time.Time) {
	w.typing.holdUntil = at.Add(typingHold)
	w.typing.settle = nil
	w.cancelKeyQuestions()
	w.setOutput(boardTypedNote, false)
}

// cancelKeyQuestions cancels what a key armed and still waits for its
// answer: the quit question, the run's stop, a plan reply or Accept, and a
// permission decision that reads no text.
func (w *Workspace) cancelKeyQuestions() {
	if kind, _ := w.quitAsking(); kind != quitAskNone {
		w.closeQuitAsk()
	}
	w.paletteStop = paletteStop{}
	w.boardUI.decisionStop = false
	s := w.v2CardState()
	s.mu.Lock()
	s.planArmed, s.archArmed, s.planArm = "", nil, keyArm{}
	s.mu.Unlock()
	if w.inboxView.Confirming() && !w.inboxView.WantsText() {
		w.inboxView.Cancel()
	}
}

// settleKey runs act for event once keySettle passed with no letter after
// it, on the input loop; a key Marshal made itself acts at once.
func (w *Workspace) settleKey(event KeyEvent, act func()) {
	if event.At.IsZero() {
		act()
		return
	}
	p := &settledKey{at: event.At}
	w.typing.settle = p
	keySettleAfter(keySettle, func() {
		w.postUI(w.workers.context(), func() {
			if w.typing.settle != p {
				return
			}
			w.typing.settle = nil
			act()
		})
	})
}

// paletteStop is a stop the palette chose: its command and when it asked.
type paletteStop struct {
	command string
	arm     keyArm
}

// paletteStops are the palette's commands that stop work; each asks first,
// as their keys do (q, s, Enter), so a filter typed into the palette and an
// Enter never stop anything. Ctrl+X itself stays one key: no text types it.
var paletteStops = map[string]string{
	"/quit":     "Stop everything? The Marshal, its chat, every worker and the Web Board end. ⏎ stops everything · any other key stays",
	"/stop all": "Stop all workers? The Marshal, its chat and the run stay. ⏎ stops them · any other key keeps them",
}

// askPaletteStop asks before a stop chosen in the palette with event (its
// Enter); it reports whether a reports such a stop.
func (w *Workspace) askPaletteStop(event KeyEvent, a PaletteAction) bool {
	prompt, ok := paletteStops[strings.TrimSpace(a.Command)]
	if !ok || a.Inbox != "" || a.View || a.Key != nil {
		return false
	}
	w.paletteStop = paletteStop{command: a.Command, arm: w.armKey(event)}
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
		w.setOutput("Nothing was stopped.", false)
		return true, false
	}
	if p.command == "/quit" {
		w.requestExit()
		return true, true
	}
	w.runCommand(ctx, p.command)
	return true, w.commandExitRequested()
}

// holdAfterStray starts the typing hold after a letter no key took: the
// next letters of the word it began are typed too.
func (w *Workspace) holdAfterStray(event KeyEvent) {
	if event.At.IsZero() {
		return
	}
	w.typing.holdUntil = event.At.Add(typingHold)
}
