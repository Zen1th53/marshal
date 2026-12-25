package architecture

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWhoWorks(t *testing.T) {
	p := open(t, nil)
	if last := lastOf(p.CreateWith(t.Context(), "", Worker{Engine: "a"})); last.Kind != KindFailed {
		t.Errorf("drawn without an engine: %+v", last)
	}

	small := Worker{Engine: "a", Model: "small", Effort: "low", EngineName: "Engine A", ModelName: "Small"}
	usual := small
	p.who = func() Worker { return usual }
	var asked []Worker
	var answers []string
	p.converseWith = func(_ context.Context, who Worker, _ string) (<-chan Event, func(string, string) error) {
		answer := answers[len(asked)%len(answers)]
		asked = append(asked, who)
		usual = Worker{Engine: "b"} // the user chooses another one meanwhile
		out := make(chan Event, 4)
		out <- Event{Kind: KindProgress, Text: "Installing the adapter."}
		out <- Event{Kind: KindProgress}
		out <- Event{Kind: KindText, Text: answer}
		out <- Event{Kind: KindFinished, Finished: Finished{Engine: "Engine A", Model: "Middle"}} // it took another model
		close(out)
		return out, nil
	}

	answers = []string{"no map", `{"title":"Shop","parts":[{"id":"all","name":"All","files":["cmd/","internal/","web/"]}]}`}
	var said []string
	var last Event
	for last = range p.CreateWith(t.Context(), "", Worker{}) {
		if last.Kind == KindProgress {
			said = append(said, last.Text)
		}
	}
	if last.Kind != KindFinished || !slices.Equal(asked, []Worker{small, small}) {
		t.Fatalf("%+v, asked %+v", last, asked)
	}
	// After the installation the line with the name comes back.
	if len(said) < 4 || !strings.HasSuffix(said[1], "Engine A / Small divides them into parts.") || said[3] != said[1] {
		t.Errorf("%q", said)
	}
	middle := DrawnBy{Engine: "Engine A", Model: "Middle"}
	if h := must(p.History()); h[0].DrawnBy != middle {
		t.Errorf("%+v", h)
	}

	asked, answers = nil, []string{"nothing", `{"functions":[{"name":"Add up","status":"works"}]}`}
	other := Worker{Engine: "c", Model: "large"}
	if last = lastOf(p.ReadPartWith(t.Context(), "all", other)); last.Kind != KindFinished || !slices.Equal(asked, []Worker{other, other}) {
		t.Errorf("%+v, asked %+v", last, asked)
	}

	// A map that no engine drew says so; one that is returned to keeps who drew it.
	save(t, p, sample(t), 1, "by hand")
	if h := must(p.History()); h[0].DrawnBy != (DrawnBy{}) {
		t.Errorf("%+v", h)
	}
	if data, err := os.ReadFile(filepath.Join(p.keep, "map", "000002.json")); err != nil || strings.Contains(string(data), `"by"`) {
		t.Errorf("a revision without it no longer looks as before: %v", err)
	}
	if err := p.Restore(1); err != nil || must(p.History())[0].DrawnBy != middle {
		t.Errorf("%v %+v", err, must(p.History()))
	}
}

func lastOf(events <-chan Event) (last Event) {
	for last = range events {
	}
	return last
}
