package tasks

import (
	"context"
	"testing"
)

func TestRetryReplacesOnlyTheChosenOrder(t *testing.T) {
	var got Task
	p := New(Needs{Build: func(ctx context.Context, task Task, with With) <-chan Event {
		got = task
		out := make(chan Event, 2)
		out <- Event{Kind: Asked, Job: "new", Question: Question{ID: "place-new", Text: "Grow the branch pond?"}}
		out <- Event{Kind: Finished, Job: "new", Stopped: true}
		close(out)
		return out
	}}, func() With { return With{Engine: "claude"} })
	p.Begin(t.Context(), func() {})
	for _, id := range []string{"first", "second"} {
		j := &job{id: id, kind: "build", order: "Dig a pond", retry: "build", state: "running"}
		j.take(Event{Kind: Asked, Job: id, Question: Question{ID: "place-" + id, Text: "Grow the branch pond?"}}, "card")
		j.take(Event{Kind: Failed, Job: id, Stopped: true, Text: "You stopped this order, so nothing was started."}, "")
		p.jobs = append(p.jobs, j)
	}
	p.Do("build", []byte(`{"previous":"second","text":"Dig a pond"}`))
	p.Wait()
	if len(p.jobs) != 2 || p.jobs[1].id != "first" || p.jobs[1].state != "stopped" || got.ID != "place:second" {
		t.Fatalf("after retry %d jobs, build %+v", len(p.jobs), got)
	}
}

func TestPlaceOrderAfterRestart(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan Task, 2)
	end := make(chan Event)
	const order = "Dig a pond\nKeep the path."
	const reason = "Marshal was closed before the place was chosen."
	loaded := make(chan struct{}, 1)
	var removed []string
	p := New(Needs{
		Functions: func(context.Context) []Function { return nil },
		Tasks: func() ([]Task, error) {
			return []Task{{ID: "place:pond", Title: reason, Do: order}, {ID: "place:other", Title: reason, Do: order}}, nil
		},
		RemoveTask: func(id string) error { removed = append(removed, id); return nil },
		Build:      func(_ context.Context, task Task, _ With) <-chan Event { started <- task; return end },
	}, func() With { return With{Engine: "claude"} })
	p.Begin(ctx, func() {
		select {
		case loaded <- struct{}{}:
		default:
		}
	})
	defer func() { cancel(); close(end); p.Wait() }()
	<-loaded
	other := []byte(`{"id":"place:other"}`)
	if got := p.Do("remove", other).(map[string]any); got["status"] != "done" {
		t.Fatal(got)
	}
	if got := p.Do("build", other).(map[string]any); got["status"] != "refused" {
		t.Fatal("retried a removed order")
	}
	const click = `{"id":"place:pond"}`
	if got := p.Do("build", []byte(click)).(map[string]any); got["status"] != "done" {
		t.Fatal(got)
	}
	if task := <-started; task.Do != order || task.Title != "" || task.ID != "place:pond" {
		t.Errorf("retry sent %+v", task)
	}
	p.Again()
	for p.Frame().(map[string]any)["version"].(int) < 3 {
		<-loaded
	}
	frame := p.Frame().(map[string]any)
	if len(frame["tasks"].([]Task)) != 0 || len(frame["jobs"].([]any)) != 1 {
		t.Errorf("old order still shown: %v", frame["tasks"])
	}
	for _, action := range []string{"build", "remove"} {
		if got := p.Do(action, []byte(click)).(map[string]any); got["status"] != "refused" {
			t.Errorf("second %s: %v", action, got)
		}
	}
	if len(removed) != 1 || removed[0] != "place:other" {
		t.Errorf("removed %v", removed)
	}
}

func TestPlaceOrderEnd(t *testing.T) {
	for _, stop := range []bool{true, false} {
		state, why := "left", "You left this order for later, so nothing was started."
		if stop {
			state, why = "stopped", "You stopped this order, so nothing was started."
		}
		t.Run(state, func(t *testing.T) {
			var got Task
			p := New(Needs{Build: func(_ context.Context, task Task, _ With) <-chan Event {
				got = task
				out := make(chan Event, 3)
				out <- Event{Kind: Asked, Job: "pond", Question: Question{ID: "place", Text: "Grow the branch?"}}
				out <- Event{Kind: Asked, Job: "pond", Question: Question{ID: "place", Withdrawn: true}}
				out <- Event{Kind: Failed, Job: "pond", Stopped: stop, Left: !stop, Text: why}
				close(out)
				return out
			}}, func() With { return With{Engine: "claude"} })
			p.Begin(t.Context(), func() {})
			p.Do("build", []byte(`{"text":"Dig a pond"}`))
			p.Wait()
			row := p.Frame().(map[string]any)["jobs"].([]any)[0].(map[string]any)
			if row["state"] != state || row["failure"] != why || row["question"] != nil {
				t.Errorf("end %v", row)
			}
			retry := []byte(`{"text":"Dig a pond","previous":"` + row["id"].(string) + `"}`)
			p.Do("build", retry)
			p.Wait()
			if got.ID != "place:pond" || len(p.Frame().(map[string]any)["jobs"].([]any)) != 1 {
				t.Errorf("retried %+v", got)
			}
			result := p.Do("build", retry).(map[string]any)
			p.Wait()
			if result["status"] != "refused" {
				t.Error("stale retry accepted")
			}
		})
	}
}

func TestPlaceOrderOutlastsJobHistory(t *testing.T) {
	p := New(Needs{Build: func(_ context.Context, task Task, _ With) <-chan Event {
		out := make(chan Event, 1)
		if task.Do == "Dig a pond" {
			out <- Event{Kind: Failed, Job: "pond", Left: true, Text: "You left this order for later, so nothing was started."}
		} else {
			out <- Event{Kind: Finished}
		}
		close(out)
		return out
	}}, func() With { return With{Engine: "claude"} })
	p.Begin(t.Context(), func() {})
	p.Do("build", []byte(`{"text":"Dig a pond"}`))
	p.Wait()
	for range jobsKept {
		p.Do("build", []byte(`{"text":"Other work"}`))
		p.Wait()
	}
	for _, j := range p.Frame().(map[string]any)["jobs"].([]any) {
		if j.(map[string]any)["order"] == "Dig a pond" {
			return
		}
	}
	t.Fatal("an unanswered order was dropped with the history")
}
