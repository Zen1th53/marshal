package architecture

import (
	"context"
	"slices"
	"testing"
)

func TestProgress(t *testing.T) {
	p := open(t, nil)
	var answer string
	p.converseWith = func(context.Context, Worker, string) (<-chan Event, func(string, string) error) {
		out := make(chan Event, 3)
		out <- Event{Kind: KindProgress, Text: "Installing the adapter."}
		out <- Event{Kind: KindText, Text: answer}
		out <- Event{Kind: KindFinished}
		close(out)
		return out, nil
	}
	// lines reads a stream to its end and returns its progress lines.
	lines := func(events <-chan Event) (out []string) {
		t.Helper()
		var last Event
		for last = range events {
			switch last.Kind {
			case KindProgress:
				out = append(out, last.Text)
			case KindText:
				t.Errorf("the user reads %q", last.Text)
			}
		}
		if last.Kind != KindFinished {
			t.Errorf("%+v", last)
		}
		return out
	}
	answer = `{"title":"Shop","parts":[{"id":"all","name":"All","files":["cmd/","internal/","web/"]}]}`
	if got := lines(p.CreateWith(t.Context(), "", Worker{})); len(got) != 4 || got[0] != "Reading the project's files." || got[2] != "Installing the adapter." {
		t.Errorf("%q", got)
	}
	answer = `{"functions":[{"name":"Add up","status":"works"}]}`
	if got := lines(p.ReadPartWith(t.Context(), "all", Worker{})); len(got) != 2 || !slices.Contains(got, "Installing the adapter.") {
		t.Errorf("%q", got)
	}
}
