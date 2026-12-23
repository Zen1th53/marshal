package tui

import (
	"context"
	"strings"
)

// The Marshal's chat ends and starts again when the work mode or the provider
// changes, on whichever surface it was changed. The owner may be typing in it at
// that moment. What they typed, and the place they type in, is kept: the Board's
// line to the Marshal has both until the new chat is there, and then the chat.

// leftTyping is the input of a chat that closed while it had the keyboard.
type leftTyping struct {
	text  string
	caret int
}

// followTypingSoon runs followTyping on the terminal loop. It never waits for the
// loop here: the caller may hold a lock that the loop wants.
func (w *Workspace) followTypingSoon() {
	if w.uiEvents == nil {
		w.followTyping()
		return
	}
	w.startBackground(w.workers.context(), func(ctx context.Context) { w.postUI(ctx, w.followTyping) })
}

// followLeftTyping follows at once when a key comes before the loop was told
// that the chat closed, so that an Enter finds the text it belongs to.
func (w *Workspace) followLeftTyping() {
	w.chat.mu.Lock()
	left := w.chat.left != nil
	w.chat.mu.Unlock()
	if left {
		w.followTyping()
	}
}

// followTyping moves the owner's typing to where the Marshal is now. It runs on
// the terminal loop.
func (w *Workspace) followTyping() {
	w.chat.mu.Lock()
	left, live := w.chat.left, w.chat.tr != nil
	w.chat.left = nil
	w.chat.mu.Unlock()
	if w.composer == nil {
		return
	}
	if left != nil {
		w.typing.fromChat = true
		if c := w.mountedConsole(); c != nil && c.focus != nil && c.focus.keys {
			w.consoleType(c) // the chat had the keys, not KEYS
		}
		if typed := w.composer.Text(); left.text != "" {
			// Letters that came after the chat had closed go behind it.
			w.composer.SetText(left.text + typed)
			if typed == "" {
				w.composer.SetCursor(left.caret)
			}
		}
		w.openSay()
	}
	if !w.typing.fromChat || !live || w.completionOpen {
		w.requestRepaint()
		return
	}
	w.typing.fromChat = false
	text, caret := w.composer.Text(), w.composer.CursorPos()
	// Stay where the owner is when they have left the line, begun a command or
	// pasted something that only this line can hold.
	c := w.mountedConsole()
	here := w.say.open.Load() || c != nil && c.focus != nil && !c.focus.keys
	if !here || strings.HasPrefix(text, "/") || len(w.composer.pastes) != 0 || !w.nativeChatShown() {
		w.requestRepaint()
		return
	}
	w.composer.SetText("")
	w.say.open.Store(false)
	w.chat.mu.Lock()
	w.chat.view.SetDraft(text, caret)
	w.chat.mu.Unlock()
	w.focusNativeChat(true)
}
