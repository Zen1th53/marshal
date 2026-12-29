package marshal

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/web"
)

func TestExchangeReachesTheWeb(t *testing.T) {
	x := conversation.Exchange{Number: 5, From: conversation.SeatSecond, Kind: conversation.ExchangeLook, Result: conversation.ExchangeObjected, CutShort: true, Why: "It was late."}
	want := web.Exchange{Number: 5, Kind: web.ExchangeLook, Result: web.ResultObjected, CutShort: true, Why: "It was late."}
	if e := toWebEvent(conversation.Event{Kind: conversation.Exchanged, Exchange: &x, Voice: conversation.SeatSecond}); e.Kind != web.Exchanged || !e.Second || e.Exchange != want {
		t.Errorf("%+v", e)
	}
	if p := toWebPart(conversation.Part{Exchange: &x}); p.Exchange == nil || *p.Exchange != want {
		t.Errorf("%+v", p)
	}
	for one, same := range map[conversation.ExchangeKind]web.ExchangeKind{
		conversation.ExchangeGuidance: web.ExchangeGuidance, conversation.ExchangeToAdviser: web.ExchangeToAdviser, conversation.ExchangeAnswer: web.ExchangeAnswer,
		conversation.ExchangeRepair: web.ExchangeRepair, conversation.ExchangeSecondLook: web.ExchangeSecondLook,
	} {
		if got := toWebExchange(conversation.Exchange{Kind: one}).Kind; got != same {
			t.Errorf("%s is %s", one, got)
		}
	}
	for one, same := range map[conversation.ExchangeResult]web.ExchangeResult{
		conversation.ExchangeGuided: web.ResultGiven, conversation.ExchangeNothing: web.ResultNothingToAdd, conversation.ExchangeAnswered: web.ResultAnswered,
		conversation.ExchangeAgreed: web.ResultAgreed, conversation.ExchangeNoVerdict: web.ResultNoVerdict, conversation.ExchangeNotReached: web.ResultNotReached,
		conversation.ExchangeStopped: web.ResultStopped, conversation.ExchangeAsked: web.ResultAsked, conversation.ExchangeWentOn: web.ResultWentOn,
	} {
		if got := toWebExchange(conversation.Exchange{Result: one}).Result; got != same {
			t.Errorf("%s is %s", one, got)
		}
	}
}
