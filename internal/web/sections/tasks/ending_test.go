package tasks

import (
	"context"
	"encoding/json"
	"testing"
)

// A run can be over in the list before the last event of its worker came. Go on is refused
// until then, so its button is off.
func TestButtonsWaitForTheEndOfAWorker(t *testing.T) {
	p := New(Needs{}, func() With { return With{} })
	busy := func() bool {
		return p.Frame().(map[string]any)["runs"].([]any)[0].(map[string]any)["busy"].(bool)
	}
	for name, j := range map[string]*job{
		"its own worker":           {id: "job", kind: "build", state: "running", run: "r1"},
		"one that goes on from it": {id: "job", kind: "build", state: "running", from: "r1"},
	} {
		p.jobs, p.runs = []*job{j}, []Run{{ID: "r1", State: RunStopped}}
		if !busy() || !p.underway("build", "r1") {
			t.Errorf("%s: a click would be refused, and the button is there", name)
		}
		p.runs[0].State = RunRunning
		if busy() {
			t.Errorf("%s: the buttons of running work are off", name)
		}
		p.runs[0].State, j.state = RunStopped, "done"
		if busy() {
			t.Errorf("%s: the button stays off after the end", name)
		}
	}
}

// The buttons are off exactly while the click that they offer would be refused: from the word
// of the list that the run is over until the last event of its worker, also after Stop, and
// while the next worker waits for a limit to be over. They come back with that event, before
// the channel is closed.
func TestButtonsComeBackWithTheLastEvent(t *testing.T) {
	const why = "A worker is building this already."
	for name, c := range map[string]struct {
		from, state string
		stop        bool
	}{
		"stopped":                  {state: RunStopped},
		"finished":                 {state: RunFinished},
		"stopped by the user":      {state: RunStopped, stop: true},
		"waits for a limit to end": {from: "r1", state: RunFailed},
	} {
		events := make(chan Event)
		p := New(Needs{GoOn: func(context.Context, string, string, With) <-chan Event {
			over := make(chan Event)
			close(over)
			return over
		}}, func() With { return With{Engine: "claude"} })
		p.ctx = context.Background()
		drawn := make(chan bool, 16) // what each redraw says of the buttons
		busy := func() bool {
			return p.Frame().(map[string]any)["runs"].([]any)[0].(map[string]any)["busy"].(bool)
		}
		p.runs = []Run{{ID: "r1", State: c.state, AtLimit: c.from != ""}}
		p.changed = func() { drawn <- busy() }
		j := &job{kind: "build", from: c.from}
		if c.from == "" {
			j.run = "r1"
		}
		p.start(j, func(context.Context) <-chan Event { return events })
		if c.stop {
			p.stop(j.id)
		}
		press := func() any {
			return p.Do("goon", json.RawMessage(`{"id":"r1"}`)).(map[string]any)["text"]
		}
		if !<-drawn || press() != why {
			t.Errorf("%s: a click is refused while the button is there", name)
		}
		events <- Event{Kind: Finished, Stopped: c.stop}
		if <-drawn {
			t.Errorf("%s: the button stays off after the last event", name)
		}
		if got := press(); got == why {
			t.Errorf("%s: the button is there and the click is still refused", name)
		}
		close(events)
		p.Wait()
	}
}

// Only the worker of this run, or the one that goes on from it, turns its buttons off. A
// review, the tests or a connection of it do not, and neither does the worker that does the
// same task anew beside an earlier try, which can still be accepted or declined.
func TestOtherWorkLeavesTheButtons(t *testing.T) {
	p := New(Needs{}, func() With { return With{} })
	p.runs = []Run{{ID: "r1", State: RunStopped, Task: Task{ID: "t1"}}}
	for name, j := range map[string]*job{
		"a review":              {kind: "review", run: "r1"},
		"the tests":             {kind: "check", run: "r1", task: "r1"},
		"a connection":          {kind: "join", run: "r1"},
		"the same task anew":    {kind: "build", run: "r2", task: "t1"},
		"one not yet of a run":  {kind: "build", task: "t1"},
		"one that goes on else": {kind: "build", run: "r3", from: "r2"},
	} {
		j.id, j.state = "job", "running"
		p.jobs = []*job{j}
		if p.Frame().(map[string]any)["runs"].([]any)[0].(map[string]any)["busy"].(bool) {
			t.Errorf("%s: the buttons are off", name)
		}
	}
}

func TestWorkingCountsOnlyActiveWorkers(t *testing.T) {
	p := New(Needs{}, func() With { return With{} })
	p.jobs = []*job{
		{kind: "check", state: "running"},
		{kind: "review", state: "running"},
		{kind: "build", state: "running", run: "later"},
	}
	p.runs = []Run{{ID: "later", Waits: "Waits for a place."}}
	if got := p.Working(); got != 1 {
		t.Errorf("counted %d workers for one review, a test command and a waiting build", got)
	}
}
