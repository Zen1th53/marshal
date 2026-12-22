package tui

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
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

// sendOwnerChat sends what the owner typed in the chat. A message that was
// certainly not sent goes back into the chat's own input. One that may have
// arrived is shown as unconfirmed and is not sent again.
func (w *Workspace) sendOwnerChat(ctx context.Context, tr chattransport.Transport, text string) {
	turn := chattransport.NewTurn(text)
	turn.Owner = true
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
