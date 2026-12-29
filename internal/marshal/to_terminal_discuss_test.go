package marshal

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/terminal"
)

func TestDiscussAndHeldPassBetweenTerminalAndConversation(t *testing.T) {
	if m := fromTerminalMessage(terminal.Message{Discuss: true}); !m.Discuss {
		t.Fatal("the click is lost")
	}
	if m := fromTerminalMessage(terminal.Message{}); m.Discuss {
		t.Fatal("asked for by nobody")
	}
	if e := toTerminalEvent(conversation.Event{Kind: conversation.Failed, Held: true}); !e.Held {
		t.Fatal("the event")
	}
	if f := toTerminalFacts(conversation.Facts{Duration: time.Minute, Worked: time.Second}); f.Took != time.Second {
		t.Fatalf("the time of one that discussed: %v", f.Took)
	}
	if f := toTerminalFacts(conversation.Facts{Duration: time.Minute}); f.Took != time.Minute {
		t.Fatalf("the time of one alone: %v", f.Took)
	}
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	past := r.toTerminalPast(conversation.Turn{State: conversation.TurnFailed, Failure: "x", Held: true,
		Second: &conversation.Voice{Engine: "codex"}, SecondReply: &conversation.SecondReply{State: conversation.TurnFailed, Failure: "x", Held: true, Limited: true, Facts: conversation.Facts{Model: "Deep"}}})
	if len(past) != 3 || !past[1].Held || !past[2].Held || !past[2].Limited || past[2].Answered != "Deep" || past[2].Facts != (terminal.Facts{}) {
		t.Fatalf("%+v", past)
	}
}
