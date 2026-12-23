package tui

import (
	"context"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// A message typed while no Marshal chat is open opens the chat and goes to it,
// as on the Web Board: the owner's first sentence in a new project needs no
// /marshal chat before it. The text is saved while the chat opens. When the
// chat does not open, the text goes back to the line with the reason.

// sayOpeningNote answers a message that waits for the chat to open.
const sayOpeningNote = "Opening the Marshal chat: your message goes to it as soon as it is open."

// openChatToSay opens the chat; a test replaces it.
var openChatToSay = (*Workspace).ensureMarshalChat

// sayFromLine sends what the owner typed in the Board's line to the Marshal.
func (w *Workspace) sayFromLine(ctx context.Context, text string) int {
	text = strings.TrimSpace(cleanBoard(text))
	if w.sayWhenChosen(text) {
		return 0
	}
	w.chat.mu.Lock()
	open := w.chat.tr != nil
	w.chat.mu.Unlock()
	if open || text == "" || w.runtime == nil || w.uiEvents == nil || w.noCodingCLI() {
		return w.sayToMarshal(ctx, text)
	}
	turn := chattransport.NewTurn(text)
	turn.Owner = true
	path, err := savePasteIntent(w.providerRoot(), turn)
	if err != nil {
		return w.sayToMarshal(ctx, text)
	}
	w.say.mu.Lock()
	w.say.next++
	id := w.say.next
	w.say.opening = append(w.say.opening, sayItem{id: id, messageID: turn.ID, turn: turn, outboxPath: path})
	first := len(w.say.opening) == 1
	w.say.mu.Unlock()
	w.memoryAnswer(sayOpeningNote, false)
	if !first {
		return id // goes after the one that opens the chat
	}
	w.marshalStartWhy.Store(nil)
	if !w.startBackground(byOwner(w.workers.context()), func(ctx context.Context) {
		err := openChatToSay(w, ctx)
		if ctx.Err() == nil {
			w.postUI(ctx, func() { w.sayOpened(ctx, err) })
		}
	}) {
		w.sayOpened(ctx, context.Canceled)
	}
	return id
}

// sayOpened sends the messages that waited for the chat, in their order, or
// gives them back. It runs on the terminal loop.
func (w *Workspace) sayOpened(ctx context.Context, err error) {
	w.say.mu.Lock()
	items := w.say.opening
	w.say.opening = nil
	w.say.mu.Unlock()
	w.clearAnswerIf(sayOpeningNote)
	w.chat.mu.Lock()
	if err == nil && w.chat.tr == nil {
		err = errChatClosed // it opened and closed again
	}
	w.chat.mu.Unlock()
	var texts []string
	for _, item := range items {
		// From here the message is saved again as it is sent, or it is back
		// in the line.
		if done := completePasteIntent(item); done != nil {
			w.logTUIError("message for the Marshal chat", done)
		}
		if err == nil {
			w.sayToMarshal(ctx, item.turn.Text)
			continue
		}
		texts = append(texts, item.turn.Text)
	}
	if err == nil {
		return
	}
	if w.marshalStartWhy.Load() == nil {
		why := strings.TrimSuffix(err.Error(), ".")
		w.marshalStartWhy.Store(&why)
	}
	// What the owner typed meanwhile stays behind the messages.
	if typed := w.composer.Text(); strings.TrimSpace(typed) != "" {
		texts = append(texts, typed)
	}
	w.sayToMarshal(ctx, strings.Join(texts, " "))
}
