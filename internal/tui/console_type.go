package tui

import (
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

// typedNumber is a number typed into the empty message box while a card offered
// it as an answer.
type typedNumber struct {
	card console.AttentionID
	key  string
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
// typed; any longer text stays a message.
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
	case KeyRune:
		a.number = nil
		if key := string(event.Rune); w.consoleBoxText() == "" && a.dock.Numbered(key) {
			a.number = &typedNumber{a.dock.Target(), key}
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
	if event.Burst {
		w.setOutput("That Enter came too soon. Press Enter once more.", false)
		return true
	}
	a.number = nil
	a.sync(false, event)
	if !a.dock.Choose(n.card, n.key) {
		w.setOutput("The question on screen has changed. Nothing was sent; read it, then type the number again.", true)
		return true
	}
	if w.nativeChatShown() && w.nativeChatFocused() {
		w.chat.mu.Lock()
		w.chat.view.SetDraft("", 0)
		w.chat.mu.Unlock()
	} else {
		w.composer.SetText("")
		w.say.open.Store(false)
	}
	return true
}
