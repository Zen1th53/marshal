package tui

import (
	"context"
	"time"
	"unicode"
)

// Every letter on the Board is a key: q quits, y does the From-you step, m
// changes the Marshal, a starts the architecture, s opens the line to the
// Marshal. The owner also types sentences, often on the Board when they
// meant the chat (the focus moves with F11), and a sentence that starts with
// one of those letters used to act on its first letter: "qani natija?"
// quit Marshal, "make the architecture" changed the Marshal. The key loop
// therefore holds a letter typed on the bare Board for a moment. A second
// typed key inside that moment makes both part of a sentence: they open the
// line to the Marshal, which takes the rest of what is typed, and no Board
// key acts. With no second key, the held letter acts as its key.

// typedBurstWindow is how long the key loop holds a Board letter before it
// acts. Keys typed in a sentence arrive faster than that; a deliberate
// single key waits it out once.
const typedBurstWindow = 400 * time.Millisecond

// typedSentenceNote is the answer the Board gives when it moved typing into
// the line to the Marshal.
const typedSentenceNote = "That looked like a sentence, so it went to the line to the Marshal: Enter sends it, Esc drops it."

// typedHold is the Board letter (or digit) the key loop holds. Esc or
// Backspace inside the moment drops it. Only the loop goroutine
// reads or writes it: the timer only posts to the loop.
type typedHold struct {
	held   *KeyEvent
	seq    uint64
	timer  *time.Timer
	window time.Duration // a test seam; zero means typedBurstWindow
}

// routeTypedKey is the key loop's front for the Board's letter keys. It
// reports whether it took event (held it, or acted for it) and whether the
// workspace exits. An event it does not take goes on to handleTerminalKey.
func (w *Workspace) routeTypedKey(ctx context.Context, event KeyEvent) (took, exit bool) {
	if w.uiEvents == nil {
		// Without the loop's event channel nothing could release a held
		// key, so the keys act at once.
		return false, false
	}
	if held, ok := w.takeTypedHold(); ok {
		if event.Type == KeyEsc || event.Type == KeyBackspace {
			// The owner took the letter back before it acted.
			w.setOutput("Nothing was done.", false)
			return true, false
		}
		if typedTextKey(event) {
			// A sentence: the held letter starts the line to the Marshal and
			// this key, routed on, types into it.
			w.openSay()
			w.composer.SetText(string(held.Rune))
			w.setOutput(typedSentenceNote, false)
			return false, false
		}
		if w.handleTerminalKey(ctx, held) {
			return true, true
		}
	}
	if !w.holdsTypedKey(event) {
		return false, false
	}
	w.typed.seq++
	seq := w.typed.seq
	ev := event
	w.typed.held = &ev
	window := w.typed.window
	if window <= 0 {
		window = typedBurstWindow
	}
	post := w.uiEvents
	w.typed.timer = time.AfterFunc(window, func() {
		select {
		case post <- func() { w.releaseTypedHold(ctx, seq) }:
		case <-ctx.Done():
		}
	})
	return true, false
}

// takeTypedHold removes the held letter, if any.
func (w *Workspace) takeTypedHold() (KeyEvent, bool) {
	if w.typed.held == nil {
		return KeyEvent{}, false
	}
	held := *w.typed.held
	w.typed.held = nil
	if w.typed.timer != nil {
		w.typed.timer.Stop()
		w.typed.timer = nil
	}
	return held, true
}

// releaseTypedHold acts on the held letter seq once its moment passed with
// no other key: it was a key, not the start of a sentence.
func (w *Workspace) releaseTypedHold(ctx context.Context, seq uint64) {
	if w.typed.held == nil || w.typed.seq != seq {
		return
	}
	held, _ := w.takeTypedHold()
	w.handleTerminalKey(ctx, held)
}

// typedTextKey reports whether event is typing: a printable character or a
// paste.
func typedTextKey(event KeyEvent) bool {
	switch event.Type {
	case KeyRune:
		return unicode.IsPrint(event.Rune)
	case KeyPaste:
		return true
	}
	return false
}

// holdsTypedKey reports whether event is a letter the bare Board would take
// as a key: no line, menu, picker or question is open to take it as text or
// as an answer.
func (w *Workspace) holdsTypedKey(event KeyEvent) bool {
	if event.Type != KeyRune || !unicode.IsLetter(event.Rune) && !unicode.IsDigit(event.Rune) {
		return false
	}
	if !w.boardVisible() || w.composing() || w.completionOpen || w.palette.IsOpen() || w.diffViewer.IsOpen() {
		return false
	}
	if w.pickerOpen() || w.marshalPickerOpen() || w.boardHelp.Load() || w.inboxView.Confirming() || w.nativeChatFocused() {
		return false
	}
	if kind, _ := w.quitAsking(); kind != quitAskNone {
		return false
	}
	if c := w.currentReq(); c != nil && c.editing {
		return false
	}
	return true
}
