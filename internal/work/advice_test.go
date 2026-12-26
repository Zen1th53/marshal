//go:build external

package work

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The advice goes by the runs of this project and changes nothing.
func TestAdviceOfRuns(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.says(func(folder string, _ EngineChoice) []Event {
		put(t, folder, "a.txt", "two\n")
		return []Event{{Kind: Finished, Facts: Facts{Engine: "Played", Duration: 20 * time.Minute}}}
	})
	for range 5 {
		b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "One"}}))
	}
	a, err := b.Advice()
	if err != nil || a.Minutes != 30 || a.Engine != "" || a.EngineWhy == "" || !strings.Contains(a.MinutesWhy, "last 5 workers") {
		t.Errorf("%+v %v", a, err)
	}
}

// Neither a used-up limit nor a repair counts in the comparison of engines.
func TestAdviceIsFair(t *testing.T) {
	b := newBench(t)
	add := func(engine string, n int, r Run) {
		for range n {
			r.ID, r.Branch, r.Ordered.Engine, r.Started = newID(), "b", engine, time.Now()
			b.save(kept{Run: r, Choice: r.Ordered})
		}
	}
	add("good", 5, Run{State: RunAccepted, Through: true})
	add("good", 5, Run{State: RunAccepted, Next: "x", Limit: &Limit{}}) // merged with what went on from it
	add("good", 5, Run{State: RunAccepted, From: "x", Through: true})
	add("bad", 5, Run{State: RunDeclined, Through: true})
	if a, err := b.Advice(); err != nil || a.Engine != "good" || !strings.Contains(a.EngineWhy, "5 times out of 5") {
		t.Errorf("%+v %v", a, err)
	}
}
