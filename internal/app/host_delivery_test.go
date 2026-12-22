package app

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

func TestDeliverChatTurnOutcomes(t *testing.T) {
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	turn := chattransport.Turn{ID: "turn-1", Text: "hello"}
	for name, c := range map[string]struct {
		ctx   context.Context
		turn  chattransport.Turn
		err   error
		want  ChatDelivery
		calls int
	}{
		"accepted":           {t.Context(), turn, nil, ChatAccepted, 1},
		"provider refused":   {t.Context(), turn, chattransport.Refuse(errors.New("closed")), ChatRefused, 1},
		"another turn runs":  {t.Context(), turn, fmt.Errorf("%w: message x", chattransport.ErrTurnBusy), ChatRefused, 1},
		"write failed":       {t.Context(), turn, errors.New("broken pipe"), ChatUncertain, 1},
		"stopped while sent": {t.Context(), turn, context.Canceled, ChatUncertain, 1},
		"stopped before":     {ended, turn, nil, ChatRefused, 0},
		"no text":            {t.Context(), chattransport.Turn{ID: "turn-1", Text: " \n"}, nil, ChatRefused, 0},
		"no ID":              {t.Context(), chattransport.Turn{Text: "hello"}, nil, ChatRefused, 0},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			got := DeliverChatTurn(c.ctx, c.turn, func(context.Context, chattransport.Turn) error { calls++; return c.err })
			if got.State != c.want || calls != c.calls || got.TurnID != c.turn.ID {
				t.Fatalf("got %+v after %d sends, want %s after %d", got, calls, c.want, c.calls)
			}
			if (got.Err == nil) != (c.want == ChatAccepted) {
				t.Fatalf("error %v with state %s", got.Err, got.State)
			}
		})
	}
	if got := DeliverChatTurn(t.Context(), turn, nil); got.State != ChatRefused {
		t.Fatalf("no chat: %+v", got)
	}
}
