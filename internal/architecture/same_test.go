package architecture

import (
	"context"
	"strings"
	"testing"
)

func TestSameMapAgain(t *testing.T) {
	const drawn = `{"title":"Shop","parts":[{"id":"all","name":"All","files":["cmd/","internal/","web/"]}]}`
	answer := drawn
	p := open(t, func(context.Context, string) <-chan Event {
		out := make(chan Event, 2)
		out <- Event{Kind: KindText, Text: answer}
		out <- Event{Kind: KindFinished, Finished: Finished{Engine: "Engine A", Model: "Small"}}
		close(out)
		return out
	})
	draw := func(revision int, says string) Event {
		t.Helper()
		last := lastOf(p.Create(t.Context(), "Split the largest part."))
		if last.Kind != KindFinished || last.Text != says || last.Finished.Revision != revision || len(must(p.History())) != revision {
			t.Errorf("%+v", last)
		}
		return last
	}
	first := draw(1, "")
	draw(1, "Engine A / Small drew the same map again, so there is no new revision. Revision 1 still waits for you to accept it.")
	if err := p.Accept(1, first.Finished.Digest); err != nil {
		t.Fatal(err)
	}
	draw(1, "Engine A / Small drew the same map again, so there is no new revision. Revision 1 stays accepted.")
	answer = strings.Replace(drawn, `"All"`, `"Everything"`, 1)
	draw(2, "")
}
