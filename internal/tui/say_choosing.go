package tui

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// A window that asked the host for another conversation still draws the old one
// for a moment. A message entered in that moment is meant for the conversation
// that opens: it is saved, waits for it and goes there. When none opens, the
// text goes back to the line with the reason, never to the old conversation.

// sayChoosingNote answers a message that waits for the chosen conversation.
const sayChoosingNote = "Opening the conversation: your message goes to it as soon as it is open."

// sayWhenChosen keeps text for the conversation that is being opened. False
// means that none is.
func (w *Workspace) sayWhenChosen(text string) bool {
	text = strings.TrimSpace(cleanBoard(text))
	w.chat.mu.Lock()
	choosing := w.say.switching > 0
	w.chat.mu.Unlock()
	if !choosing || text == "" {
		return false
	}
	turn := chattransport.NewTurn(text)
	turn.Owner = true
	path, err := savePasteIntent(w.providerRoot(), turn)
	if err != nil {
		w.returnToLine(text)
		w.memoryAnswer("Not sent: your message could not be saved: "+err.Error()+". Your text is back in the line.", true)
		return true
	}
	item := sayItem{messageID: turn.ID, turn: turn, outboxPath: path}
	w.chat.mu.Lock()
	waits := w.say.switching > 0
	if waits {
		w.say.choosing = append(w.say.choosing, item)
	}
	opened := w.chat.tr != nil
	w.chat.mu.Unlock()
	if !waits { // it opened while the text was saved
		w.sayChosen([]sayItem{item}, opened)
		return true
	}
	w.memoryAnswer(sayChoosingNote, false)
	return true
}

// sayChosen sends what waited for the conversation, in its order, or gives it
// back. It runs on the terminal loop.
func (w *Workspace) sayChosen(items []sayItem, opened bool) {
	w.clearAnswerIf(sayChoosingNote)
	var back []string
	for _, item := range items {
		// It is saved again as it is sent, or it is back in the line.
		if err := completePasteIntent(item); err != nil {
			w.logTUIError("message for the conversation", err)
		}
		if opened {
			w.sayToMarshal(w.workers.context(), item.turn.Text)
			continue
		}
		back = append(back, item.turn.Text)
	}
	if len(back) > 0 {
		w.returnToLine(strings.Join(back, " "))
		w.memoryAnswer("Not sent: the other conversation did not open. Your text is back in the line.", true)
	}
}

// returnToLine puts text back where the owner types, before what they have
// typed since.
func (w *Workspace) returnToLine(text string) {
	if w.nativeChatShown() && w.nativeChatFocused() {
		w.chat.mu.Lock()
		if typed := w.chat.view.Text(); typed != "" {
			text += " " + typed
		}
		w.chat.view.SetDraft(text, len([]rune(text)))
		w.chat.mu.Unlock()
		return
	}
	if typed := w.composer.Text(); strings.TrimSpace(typed) != "" {
		text += " " + typed
	}
	w.composer.SetText(text)
	w.say.open.Store(true)
}
