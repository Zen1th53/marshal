package app

import (
	"context"
	"errors"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// ChatDelivery is what is known about one message sent to the Marshal.
type ChatDelivery string

const (
	// ChatAccepted: the provider has the message.
	ChatAccepted ChatDelivery = "accepted"
	// ChatRefused: nothing reached the provider, so the same message may be
	// sent again.
	ChatRefused ChatDelivery = "refused"
	// ChatUncertain: the message may have reached the provider. It is never
	// sent again by itself; the person decides after a look at the
	// conversation.
	ChatUncertain ChatDelivery = "uncertain"
)

// ChatDeliveryReceipt is the outcome of one send.
type ChatDeliveryReceipt struct {
	TurnID string
	State  ChatDelivery
	Err    error
}

// DeliverChatTurn sends turn once through send and says what became of it. A
// failure counts as refused only when it is known that nothing was sent; any
// other failure is uncertain.
func DeliverChatTurn(ctx context.Context, turn chattransport.Turn, send func(context.Context, chattransport.Turn) error) ChatDeliveryReceipt {
	receipt := ChatDeliveryReceipt{TurnID: turn.ID, State: ChatRefused}
	switch {
	case send == nil:
		receipt.Err = errors.New("the Marshal chat is not running")
	case turn.ID == "":
		receipt.Err = errors.New("the message has no ID")
	case strings.TrimSpace(turn.Text) == "":
		receipt.Err = errors.New("the message is empty")
	default:
		receipt.Err = ctx.Err()
	}
	if receipt.Err != nil {
		return receipt
	}
	receipt.Err = send(ctx, turn)
	switch {
	case receipt.Err == nil:
		receipt.State = ChatAccepted
	case !errors.Is(receipt.Err, chattransport.ErrRefused) && !errors.Is(receipt.Err, chattransport.ErrTurnBusy):
		receipt.State = ChatUncertain
	}
	return receipt
}
