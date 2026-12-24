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
	if _, known := p.Who(); known {
		t.Error("nobody can be known without the needs")
	}
	if last := lastOf(p.CreateWith(t.Context(), "", Worker{Engine: "a"})); last.Kind != KindFailed {
		t.Errorf("the choice was dropped without a word: %+v", last)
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
	if who, known := p.Who(); !known || who != small {
		t.Errorf("%+v", who)
	}
	var said []string
	var last Event
	for last = range p.Create(t.Context(), "") {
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
	if d, h := must(p.Show(Look{})), must(p.History()); d.DrawnBy != middle || h[0].DrawnBy != middle || must(p.Map()).DrawnBy != middle {
		t.Errorf("%+v %+v", d.DrawnBy, h)
	}

	asked, answers = nil, []string{"nothing", `{"functions":[{"name":"Add up","status":"works"}]}`}
	other := Worker{Engine: "c", Model: "large"}
	if last = lastOf(p.ReadPartWith(t.Context(), "all", other)); last.Kind != KindFinished || !slices.Equal(asked, []Worker{other, other}) {
		t.Errorf("%+v, asked %+v", last, asked)
	}
	if in, _, err := p.Inside("all"); err != nil || in.ReadBy != middle {
		t.Errorf("%+v %v", in, err)
	}

	// A map changed by hand was not drawn by an engine; one that is returned to was.
	m := must(p.Map())
	m.Title = "Another shop"
	if m = must(p.Save(t.Context(), m, "renamed")); m.DrawnBy != (DrawnBy{}) {
		t.Errorf("%+v", m.DrawnBy)
	}
	if data, err := os.ReadFile(filepath.Join(p.keep, "map", "000002.json")); err != nil || strings.Contains(string(data), `"by"`) {
		t.Errorf("a revision without it no longer looks as before: %v", err)
	}
	if err := p.Restore(1); err != nil || must(p.Map()).DrawnBy != middle {
		t.Errorf("%v %+v", err, must(p.Map()).DrawnBy)
	}
}

func lastOf(events <-chan Event) (last Event) {
	for last = range events {
	}
	return last
}
