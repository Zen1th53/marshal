package marshal

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// The two branches name the kinds and results in their own words; the strings are the same.
func TestExchangeReachesTheTerminal(t *testing.T) {
	for theirs, ours := range map[conversation.ExchangeKind]terminal.ExchangeKind{
		conversation.ExchangeGuidance: terminal.ExchangeGuidance, conversation.ExchangeToAdviser: terminal.ExchangeToAdviser,
		conversation.ExchangeAnswer: terminal.ExchangeAnswer, conversation.ExchangeLook: terminal.ExchangeLook,
		conversation.ExchangeRepair: terminal.ExchangeRepair, conversation.ExchangeSecondLook: terminal.ExchangeSecondLook,
	} {
		if string(theirs) != string(ours) {
			t.Errorf("kind %q is %q in the terminal", theirs, ours)
		}
	}
	for theirs, ours := range map[conversation.ExchangeResult]terminal.ExchangeResult{
		conversation.ExchangeGuided: terminal.ResultGiven, conversation.ExchangeNothing: terminal.ResultNothingToAdd,
		conversation.ExchangeAnswered: terminal.ResultAnswered, conversation.ExchangeAgreed: terminal.ResultAgreed,
		conversation.ExchangeObjected: terminal.ResultObjected, conversation.ExchangeNoVerdict: terminal.ResultNoVerdict,
		conversation.ExchangeNotReached: terminal.ResultNotReached, conversation.ExchangeStopped: terminal.ResultStopped,
		conversation.ExchangeAsked: terminal.ResultAsked, conversation.ExchangeWentOn: terminal.ResultWentOn,
	} {
		if string(theirs) != string(ours) {
			t.Errorf("result %q is %q in the terminal", theirs, ours)
		}
	}
	x := conversation.Exchange{Number: 5, Kind: conversation.ExchangeLook, Result: conversation.ExchangeNotReached, CutShort: true, Why: "Late."}
	want := terminal.Exchange{Number: 5, Kind: terminal.ExchangeLook, Result: terminal.ResultNotReached, CutShort: true, Why: "Late."}
	e := toTerminalEvent(conversation.Event{Kind: conversation.Exchanged, Exchange: &x, Voice: conversation.SeatSecond})
	p := toTerminalPiece(conversation.Part{Exchange: &x})
	if e.Kind != terminal.Exchanged || !e.Second || e.Exchange != want || p.Exchange == nil || *p.Exchange != want {
		t.Fatalf("%+v %+v", e, p)
	}
}
