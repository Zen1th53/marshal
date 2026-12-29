package marshal

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// breaking is an engine that loses its stream in the middle of a sentence and writes it anew.
type breaking struct{ *playedEngine }

func (b breaking) Send(ctx context.Context, to engines.Session, m engines.Message) <-chan engines.Event {
	out := make(chan engines.Event)
	go func() {
		defer close(out)
		out <- engines.Event{Kind: engines.KindText, Text: "The page is rea"}
		if m.Anew {
			out <- engines.Event{Kind: engines.KindAnew, Anew: "The page is rea"}
		}
		out <- engines.Event{Kind: engines.KindText, Text: "The page is ready. "}
		for e := range b.playedEngine.Send(ctx, to, m) {
			out <- e
		}
	}()
	return out
}

// It is read once: on the page, in the terminal window and after a restart.
func TestWrittenAnewIsReadOnce(t *testing.T) {
	alone(t)
	folder, state := t.TempDir(), t.TempDir()
	engine := breaking{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}}
	r := beginWith(t, engine, folder, state)
	p, f := startPage(t, r)
	p.say(f, "Begin")
	f = p.until("the reply", complete)
	if got := said(f); strings.Count(got, "The page is") != 1 {
		t.Errorf("on the page: %q", got)
	}

	var text, id string
	for e := range r.needsOfTerminal(nil).Send(t.Context(), terminal.Message{Text: "Again"}) {
		id = e.Conversation
		switch e.Kind {
		case terminal.TextPiece:
			text += e.Text
		case terminal.WrittenAnew:
			text = strings.TrimSuffix(text, e.Text)
		}
	}
	if strings.Count(text, "The page is") != 1 {
		t.Errorf("in the terminal window: %q", text)
	}
	r.close()

	r = beginWith(t, engine, folder, state)
	defer r.close()
	past, err := r.needsOfTerminal(nil).OpenConversation(t.Context(), id)
	if err != nil || len(past) == 0 {
		t.Fatalf("not the conversation: %+v %v", past, err)
	}
	text = ""
	for _, piece := range past[len(past)-1].Pieces {
		text += piece.Text
	}
	if strings.Count(text, "The page is") != 1 {
		t.Errorf("after a restart: %q", text)
	}
}
