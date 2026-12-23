package tui

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

var errChatClosed = errors.New("the Marshal chat is not running")

// sendMarshalChat is the one way this window sends a message to the Marshal:
// a typed message to the provider's process, answered with a receipt. No
// message is ever typed into another program's screen.
func (w *Workspace) sendMarshalChat(ctx context.Context, tr chattransport.Transport, turn chattransport.Turn) app.ChatDeliveryReceipt {
	w.chat.mu.Lock()
	current := tr != nil && w.chat.tr == tr
	w.chat.mu.Unlock()
	if !current {
		return app.ChatDeliveryReceipt{TurnID: turn.ID, State: app.ChatRefused, Err: errChatClosed}
	}
	receipt := app.DeliverChatTurn(ctx, turn, func(ctx context.Context, turn chattransport.Turn) error {
		return w.sendNativeTurn(ctx, tr, turn)
	})
	if receipt.State != app.ChatAccepted {
		w.nativeChatSendFailed(tr)
	}
	return receipt
}

// modeChangeOver returns once no work mode is being saved and the chat has
// started again for the last one. It reports whether there was anything to wait
// for: then the chat that the caller knows may be closed.
func (w *Workspace) modeChangeOver(ctx context.Context) (waited bool) {
	for w.chatBinding.modeChanging() && ctx.Err() == nil {
		waited = true
		time.Sleep(sayPoll / 4)
	}
	return waited
}

// chatNow is the chat that is open, or nil.
func (w *Workspace) chatNow() chattransport.Transport {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.tr
}

// sendOwnerChat sends what the owner typed in the chat. A message that was
// certainly not sent goes back into the chat's own input. One that may have
// arrived is shown as unconfirmed and is not sent again.
func (w *Workspace) sendOwnerChat(ctx context.Context, tr chattransport.Transport, text string) {
	turn := chattransport.NewTurn(text)
	turn.Owner = true
	// A chat that closes for a new work mode takes no message: when it is
	// replaced meanwhile, the words go back into the input.
	w.modeChangeOver(ctx)
	receipt := w.sendMarshalChat(ctx, tr, turn)
	if receipt.State == app.ChatAccepted {
		return
	}
	reason := providerDiagnostic(receipt.Err.Error(), w.GetUIState().KnownSecrets)
	if receipt.State == app.ChatUncertain {
		w.restoreStructuredTurn(turn, reason)
		w.chatNote(chat.Error, reason)
		return
	}
	w.chat.mu.Lock()
	note := "Not sent: " + reason + "."
	if w.chat.view.Text() == "" {
		w.chat.view.InsertPaste(text)
		note += " Your message is back in the input."
	}
	w.chat.view.Append(chat.Entry{Role: chat.Error, At: time.Now(), Text: note})
	w.chat.mu.Unlock()
	w.requestRepaint()
}

const (
	arrivalLook  = 200 * time.Millisecond
	arrivalLooks = 150 // without the message being listed as lost
)

// dropDraftOnArrival takes the draft of a lost message back when the owner says
// that the message arrived, so that Enter does not send it a second time. The
// answer can be given in this window, on the Web or in another terminal, so the
// host is asked what became of the message. A draft that was changed stays.
func (w *Workspace) dropDraftOnArrival(turn chattransport.Turn) {
	w.chat.mu.Lock()
	hosted, ok := w.chat.tr.(hostedChat)
	w.chat.mu.Unlock()
	if !ok || hosted.ConversationID() == "" {
		return
	}
	conversation := hosted.ConversationID()
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		var lost control.Ref
		for looks := 0; ; {
			reply, err := w.conversationOperation(ctx, conversation, "", control.ListQueue{})
			if err == nil && reply.Queue != nil {
				at := slices.IndexFunc(reply.Queue.Messages, func(m control.QueuedMessage) bool {
					return m.State == "uncertain" && consoleTurnMessage(turn.ID, string(m.ID))
				})
				if at >= 0 {
					lost = reply.Queue.Messages[at].ID
				} else if lost != "" {
					break
				}
			}
			if lost == "" {
				if looks++; looks == arrivalLooks {
					return
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(arrivalLook):
			}
		}
		// The message was lost and is settled now, so this changes nothing: the
		// host takes it only when the answer was "it arrived", not "send again".
		if _, err := w.settleConversation(ctx, conversation, control.MessageArrived{Message: lost}); err != nil {
			return
		}
		w.postUI(ctx, func() {
			if w.composer == nil {
				return
			}
			// While the Board's keys are in use, the Console parks the draft.
			var parked *consoleFocus
			if w.palette != nil && w.palette.consoleStatus != nil {
				parked = w.palette.consoleStatus.focus
			}
			switch {
			case parked != nil && parked.keys && parked.text == turn.Text:
				parked.text, parked.cursor = "", 0
			case w.composer.Text() == turn.Text:
				w.composer.SetText("")
			default:
				return
			}
			w.requestRepaint()
		})
	})
}
