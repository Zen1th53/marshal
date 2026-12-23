package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// focusNativeChat moves the keyboard to (or away from) the chat composer.
func (w *Workspace) focusNativeChat(on bool) {
	w.chat.mu.Lock()
	w.chat.view.SetFocused(on)
	w.chat.mu.Unlock()
	w.requestRepaint()
}

func (w *Workspace) nativeChatFocused() bool {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.tr != nil && w.chat.view.Focused()
}

// handleNativeChatKey owns the keyboard while the chat composer is focused.
// Keys it does not use (function keys, Ctrl+X, Ctrl+K) pass on.
func (w *Workspace) handleNativeChatKey(ctx context.Context, event KeyEvent) bool {
	if event.PasteCut {
		w.notePasteCut(event.Paste)
	}
	if w.handleSplitKey(ctx, event) {
		return true
	}
	if !w.nativeChatShown() || !w.nativeChatFocused() {
		return false
	}
	if (event.Type == KeyEsc || event.Type == KeyF11) && w.boardVisible() && w.boardAnswerText() != "" {
		// An open ANSWER popup closes first, as the chat's own focus would
		// otherwise swallow the key and leave the popup over the Board.
		w.closeBoardAnswer()
		return true
	}
	if len(event.Raw) == 2 && event.Raw[0] == 0x1b && w.boardVisible() && w.boardAnswerText() != "" &&
		(event.Type == KeyWordLeft || event.Type == KeyWordRight || event.Type == KeyWordDeleteAfter || event.Type == KeyAltM || event.Type == KeyAltP) {
		// Esc closing the ANSWER popup, then a letter typed at once, reach us
		// as one Alt+letter key: close the popup and keep the letter.
		w.closeBoardAnswer()
		w.chat.mu.Lock()
		w.chat.view.Insert(string(rune(event.Raw[1])))
		w.chat.mu.Unlock()
		return true
	}
	if w.composerKey(ctx, event) {
		return true
	}
	if event.Type == KeyEnter {
		if text, _, _ := w.composerDraft(); credentialRevokeCommand(text) == "" {
			w.composerSaid(text)
		}
	}
	w.chat.mu.Lock()
	v := &w.chat.view
	tr := w.chat.tr
	handled := true
	var send, command, copied string
	switch event.Type {
	case KeyCtrlC:
		if v.Text() == "" {
			handled = false
		}
		v.Clear()
	case KeyEsc, KeyF11:
		v.SetFocused(false)
	case KeyEnter:
		text := v.Take()
		if revoke := credentialRevokeCommand(text); revoke != "" {
			text = revoke
		}
		switch {
		case text == "":
		case !strings.ContainsAny(text, "\r\n") && strings.HasPrefix(text, "/"):
			command = text
		default:
			v.ScrollEnd()
			v.Append(chat.Entry{Role: chat.You, At: time.Now(), Text: text})
			v.SetThinking(true)
			send = text
		}
	case KeyRune:
		v.Insert(string(event.Rune))
	case KeyPaste:
		v.InsertPaste(event.Paste)
	case KeyBackspace:
		v.Backspace()
	case KeyDelete:
		v.Delete()
	case KeyLeft:
		v.Move(-1)
	case KeyRight:
		v.Move(1)
	case KeyHome, KeyCtrlA:
		v.Home()
	case KeyEnd, KeyCtrlE:
		if v.Scrolled() > 0 && v.Text() == "" {
			v.ScrollEnd()
		} else {
			v.End()
		}
	case KeyCtrlU:
		v.Clear()
	case KeyUp:
		v.Scroll(1)
	case KeyDown:
		v.Scroll(-1)
	case KeyPgUp:
		v.Scroll(10)
	case KeyPgDn:
		v.Scroll(-10)
	case KeyMouse:
		// The wheel scrolls the transcript; clicks stay with the Board.
		switch event.MouseButton {
		case 64:
			v.Scroll(3)
		case 65:
			v.Scroll(-3)
		default:
			handled = false
		}
	case KeyCtrlY:
		copied = v.LastReply()
	default:
		handled = false
	}
	w.chat.mu.Unlock()
	if send != "" && !strings.ContainsAny(send, "\r\n") {
		// A Manual step said in words: the typed command its button stands for.
		if reply, err, handled := w.terminalSentence(context.WithValue(ctx, chatTypedKey{}, true), send); handled {
			w.nativeChatSendFailed(tr)
			if err != nil {
				w.chatNote(chat.Note, providerDiagnostic(err.Error(), w.GetUIState().KnownSecrets))
			} else if reply != "" {
				w.chatNote(chat.Note, reply)
			}
			return true
		}
	}
	if send != "" && w.sayWhenChosen(send) {
		w.nativeChatSendFailed(tr) // nothing thinks about it yet
		return true
	}
	if send != "" && tr != nil {
		w.confirmRequirementsFromChat(send, time.Now())
		w.startBackground(ctx, func(ctx context.Context) {
			w.sendOwnerChat(ctx, tr, send)
		})
	}
	if command != "" {
		if strings.HasPrefix(command, "/marshal ") {
			w.focusNativeChat(false)
		}
		switch strings.Join(strings.Fields(command), " ") {
		case "/marshal web", "/marshal web copy":
			ctx = context.WithValue(ctx, chatTypedKey{}, true)
		}
		w.runCommand(ctx, command)
	}
	if event.Type == KeyCtrlY {
		w.copyChatReply(copied)
	}
	return handled
}

// copyChatReply sends the Marshal's last reply to the terminal's clipboard. No
// terminal says whether it took it, so the note does not say so either.
func (w *Workspace) copyChatReply(text string) {
	if strings.TrimSpace(text) == "" {
		w.chatNote(chat.Note, "Nothing to copy yet.")
		return
	}
	if err := w.terminal.SendCopy(text); err != nil {
		w.chatNote(chat.Note, "The last reply could not be sent to your terminal, so nothing was copied.")
		return
	}
	w.chatNote(chat.Note, fmt.Sprintf("Copy of the last reply sent to your terminal (%d characters).", len([]rune(text))))
}

// notePasteCut says that only the first part of a paste is in the input.
func (w *Workspace) notePasteCut(text string) {
	note := fmt.Sprintf("The paste arrived incomplete: only its first %d characters are here.", len([]rune(text)))
	// The Console's conversation shows no notes of the chat view.
	if w.nativeChatShown() && w.nativeChatFocused() && w.homeThread() == nil {
		w.chatNote(chat.Note, note)
		return
	}
	w.setOutput(note, true)
}
