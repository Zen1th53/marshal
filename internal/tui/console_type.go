package tui

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// The Console has one message box, and the owner should not have to know
// whether the keyboard is in it. In KEYS a letter pressed on its own is a key;
// a letter no key takes, or a word, goes into the box with all its letters.

const consoleEarlyEnterNote = "That Enter came too soon, so nothing was done. Press the key again, then Enter a moment later."

// chatOpenHint says how to talk to the open conversation in the view on screen.
func (w *Workspace) chatOpenHint() string {
	if w.palette != nil && w.palette.consoleStatus != nil {
		return "Type your message and press Enter."
	}
	return "F11 goes to it; Esc returns to the Board."
}

// noteWord keeps the letters of the word being typed. j or k pressed again and
// again moves through a list and counts once.
func (g *boardTyping) noteWord(event KeyEvent) {
	switch event.Type {
	case KeyMouse, KeyUnknown:
		return
	case KeyRune:
	default:
		g.word = nil
		return
	}
	gap := event.At.Sub(g.lastAt)
	if event.At.IsZero() || g.lastAt.IsZero() || g.lastOff || gap < 0 || gap >= typingSpaceGap {
		g.word = nil
	}
	if n := len(g.word); n > 0 && g.word[n-1] == event.Rune && navigationKey(event.Rune) {
		return
	}
	g.word = append(g.word, event.Rune)
}

// typingLetter reports a letter that may start a message when no key takes it.
// y and n may be a late answer to a card that has just gone, and j and k move.
func typingLetter(r rune) bool {
	return unicode.IsLetter(r) && !navigationKey(r) && r != 'y' && r != 'n'
}

// typeFromKeys moves the keyboard from the Console's keys to its message box
// and puts what was typed there. A question the letters interrupted is not
// answered, and nothing is sent.
func (w *Workspace) typeFromKeys(event KeyEvent) bool {
	c := w.mountedConsole()
	if c == nil || c != w.consoleMount || c.focus == nil || !c.focus.keys || c.editor.Open ||
		c.delivery.open || c.delivery.editor != nil || w.boardUI.paletteKey || w.composing() ||
		w.palette.IsOpen() || w.boardHelp.Load() || !w.consoleBehindMenu() ||
		!w.nativeChatShown() || w.consoleThreadCurrent() == nil {
		return false
	}
	word := slices.Clone(w.typing.word)
	switch event.Type {
	case KeyPaste:
	case KeyRune:
		if !slices.ContainsFunc(word, unicode.IsLetter) {
			return false
		}
	default:
		return false
	}
	w.cancelKeyQuestions()
	g := &w.typing
	g.settle, g.word, g.holdUntil, g.boxAt = nil, nil, time.Time{}, event.At
	w.consoleType(c)
	if !w.composing() {
		w.focusNativeChat(true)
	}
	ctx := w.workers.context()
	if event.Type == KeyPaste {
		w.handleTerminalKey(ctx, event)
		return true
	}
	for _, r := range word {
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: r, Raw: []byte(string(r)), At: event.At})
	}
	return true
}

// consoleCardAsks reports that a card in the Console asked for an Enter.
func (w *Workspace) consoleCardAsks() bool {
	c := w.mountedConsole()
	return c != nil && c == w.consoleMount && c.focused && c.attention.arm.armed && c.attention.dock.Asks()
}

// cardTakesNumber reports a number the focused card offers, pressed on its own.
// Text typed a moment ago does not take it away from the card.
func (w *Workspace) cardTakesNumber(event KeyEvent, pending bool) bool {
	if event.Type != KeyRune || event.Burst || pending || event.At.Sub(w.typing.lastAt) < typingGap {
		return false
	}
	c := w.mountedConsole()
	return c != nil && c == w.consoleMount && c.focused && c.attention.dock.Numbered(string(event.Rune))
}

// tooEarly reports an Enter that comes too soon after the card's question. The
// next one may answer it, but not one that a held key repeats.
func (a *consoleAttention) tooEarly(event KeyEvent) bool {
	w := a.w
	if event.Type != KeyEnter || event.At.IsZero() || !a.arm.armed || w.typing.keys-a.arm.keys > 1 {
		return false
	}
	if !event.Burst && event.At.Sub(a.arm.at) >= a.pause() && (a.early.IsZero() || event.At.Sub(a.early) >= yesPause) {
		return false
	}
	a.early, a.arm.keys = event.At, w.typing.keys
	return true
}

// pause is how long after its question an Enter answers the card. Once the card
// has asked for the Enter once more, that one need not wait as long.
func (a *consoleAttention) pause() time.Duration {
	if a.early.After(a.arm.at) {
		return yesPause
	}
	return confirmPause
}

// typedNumber is a number typed into the empty message box, and the card that
// was on screen then.
type typedNumber struct {
	card console.AttentionID
	key  string
	// early marks a number typed before a card had offered it long enough to be
	// read. It answers no card: it may be meant for the Marshal.
	early bool
}

// cardTooNew reports a key from the terminal that went down before the dock's
// card was on screen for handCardSettles, as Workspace.cardTooNew does on the Board.
func (a *consoleAttention) cardTooNew(event KeyEvent) bool {
	return !event.At.IsZero() && (a.dock.Target() != a.drawn || a.w.keyDownAt(event).Sub(a.drawnAt) < handCardSettles)
}

// consoleBoxText is what the message box holds, whichever editor has it.
func (w *Workspace) consoleBoxText() string {
	if w.nativeChatShown() && w.nativeChatFocused() {
		text, _, _ := w.composerDraft()
		return text
	}
	return w.composer.Text()
}

// consoleBoxKey answers a numbered card from the message box: the number alone,
// then Enter. It binds the number to the card that was on screen when it was
// typed, and only when that card had been there for a moment; any longer text
// stays a message.
func (w *Workspace) consoleBoxKey(event KeyEvent) bool {
	if event.Type == KeyEnter && event.Burst && !w.typing.boxAt.IsZero() && event.At.Sub(w.typing.boxAt) < typingGap {
		// It came in one piece with the letters that opened the box. The
		// owner sees them there first.
		w.setOutput("Your text is in the message box. Press Enter to send it.", false)
		return true
	}
	c := w.homeConsoleStatus()
	if c == nil || c != w.consoleMount || c.focus == nil || c.focus.keys || w.palette.IsOpen() ||
		w.boardHelp.Load() || !w.consoleShownFree() {
		return false
	}
	a := &c.attention
	switch event.Type {
	case KeyLeft, KeyRight:
		// Keep cursor movement in drafts and searches.
		return !w.composer.IsSearchMode() && w.consoleBoxText() == "" && a.dock.Page(a.drawn.Revision, event.Type == KeyRight)
	case KeyRune:
		a.number = nil
		if key := string(event.Rune); event.Rune >= '1' && event.Rune <= '9' && w.consoleBoxText() == "" {
			a.number = &typedNumber{a.dock.Target(), key, !a.dock.Numbered(key) || a.cardTooNew(event)}
		}
		return false
	case KeyEnter:
	default:
		return false
	}
	n := a.number
	if n == nil || strings.TrimSpace(w.consoleBoxText()) != n.key {
		return false
	}
	if n.early {
		a.number = nil
		if !a.dock.Numbered(n.key) {
			return false // a message
		}
		// Not sent either: the Marshal would read it as the answer to its question.
		w.clearConsoleBox()
		w.setOutput("This question came just as you typed. Nothing was sent; read it, then type the number again.", false)
		return true
	}
	if event.Burst {
		w.setOutput("That Enter came too soon. Press Enter once more.", false)
		return true
	}
	a.number = nil
	a.sync(false, event)
	if !a.dock.Choose(n.card, n.key) {
		// No error: that would cover the question, and the number typed again would
		// go to the Marshal. The box is empty for it.
		w.clearConsoleBox()
		w.setOutput("The question on screen has changed. Nothing was sent; read it, then type the number again.", false)
		return true
	}
	w.clearConsoleBox()
	return true
}

// clickConsoleCard is a click on the Console's card: the sign that shows the
// next waiting card, or one of the answers. An answer counts only on a card
// that has been on screen for a moment, so the second click of a double-click
// never answers the card that took the first one's place.
func (w *Workspace) clickConsoleCard(h boardHit, event KeyEvent) {
	c := w.homeConsoleStatus()
	if c == nil || c != w.consoleMount || c.actor != "owner" || !w.consoleShownFree() || w.inboxView.Confirming() {
		return
	}
	a := &c.attention
	if h.kind == hitConsoleNext {
		if a.dock.Page(h.id, true) {
			a.arm, a.number = keyArm{}, nil
		}
	} else if event.At.IsZero() || a.dock.Target() == a.drawn && event.At.Sub(a.drawnAt) >= handCardSettles && event.At.Sub(h.since) >= handCardSettles {
		a.event = KeyEvent{} // a click waits no further
		if a.dock.Click(h.id, string(h.action)) {
			w.consoleTakeKeys(w.workers.context(), c)
			c.focused = true
		}
	}
	w.requestRepaint()
}

// cardSpots records the clickable words of the card, or of the diff beside it,
// whose first cell is at row, col.
func (w *Workspace) cardSpots(v boardVisual, card console.AttentionID, spots []console.Spot, row, col int) {
	for _, s := range spots {
		v.hit(boardHit{kind: hitKey, row: row + s.Row, x0: col + s.From, x1: col + s.To, id: card.Revision + ":" + s.Key, free: !s.Decides(),
			to: func(ctx context.Context, _ KeyEvent) { w.pressCardSpot(ctx, card, s.Key) }})
	}
}

func (w *Workspace) pressCardSpot(ctx context.Context, card console.AttentionID, key string) {
	c := w.homeConsoleStatus()
	if c == nil || c != w.consoleMount || c.actor != "owner" || !w.consoleShownFree() || w.inboxView.Confirming() {
		return
	}
	a := &c.attention
	switch key {
	case console.SpotEdit:
		if a.dock.Editing() {
			w.consoleTakeKeys(ctx, c)
			c.focused = true
		}
	case console.SpotCorrect:
		if c.keys {
			w.consoleType(c)
		}
		if !w.composing() {
			w.focusNativeChat(true)
		}
		w.setOutput("Type the correction in the message box, then press Enter.", false)
	default:
		a.event = KeyEvent{}
		a.dock.Press(card, key)
	}
}

func (w *Workspace) clearConsoleBox() {
	if w.nativeChatShown() && w.nativeChatFocused() {
		w.chat.mu.Lock()
		w.chat.view.SetDraft("", 0)
		w.chat.mu.Unlock()
		return
	}
	w.composer.SetText("")
	w.say.open.Store(false)
}
