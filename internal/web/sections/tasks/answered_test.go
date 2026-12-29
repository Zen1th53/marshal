package tasks

import "testing"

// A No that was given in the other window is no failure here: the step that is left out is
// declined, as after a press on this page. An answer that did not arrive counts for nothing.
func TestAnsweredInAnotherWindow(t *testing.T) {
	begin := func() *job {
		j := &job{id: "job", state: "running"}
		j.take(Event{Kind: ActivityStep, Activity: Activity{ID: "1", Title: "Change it", State: "started"}}, "")
		j.take(Event{Kind: Asked, Question: Question{ID: "q", Choices: []Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}, "card")
		return j
	}
	for answer, want := range map[string]string{"n": "declined", "y": "failed"} {
		j := begin()
		j.take(Event{Kind: Answered, Question: Question{ID: "older"}, Answer: answer}, "")
		if j.question == nil {
			t.Fatal("lost the question that is open")
		}
		j.take(Event{Kind: Answered, Question: Question{ID: "q"}, Answer: answer}, "")
		if j.question != nil || j.settled != "q" {
			t.Fatal("the question is still open")
		}
		j.take(Event{Kind: ActivityStep, Activity: Activity{ID: "1", State: "failed"}}, "")
		if got := j.steps[0].State; got != want {
			t.Errorf("after %q the step is %q", answer, got)
		}
	}
	j := begin()
	j.take(Event{Kind: Answered, Question: Question{ID: "q"}, Answer: "n"}, "")
	j.take(Event{Kind: Answered, Question: Question{ID: "q"}}, "")
	j.take(Event{Kind: ActivityStep, Activity: Activity{ID: "1", State: "failed"}}, "")
	if j.settled != "" || j.steps[0].State != "failed" {
		t.Errorf("an answer that did not arrive counts: %+v", j.steps[0])
	}
}
