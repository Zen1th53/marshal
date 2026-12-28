package web_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

const (
	grow     = "Grow the branch web/greeting for “A greeting in web”?"
	notGrown = "The branch was not grown, so nothing was started."
	leftLine = "Build of “A greeting in web” was left for later."
)

// ordered is a window in which a greeting was ordered, for which there is no branch yet.
func ordered(t *testing.T) (*page, chan web.WorkEvent) {
	t.Helper()
	_, p, events := orderedIn(t)
	return p, events
}

func orderedIn(t *testing.T) (*web.Window, *page, chan web.WorkEvent) {
	t.Helper()
	needs := newOutside().needs()
	events := make(chan web.WorkEvent)
	needs.Work.Runs = func() ([]web.Run, error) { return nil, nil }
	needs.Work.Build = func(context.Context, web.Task, web.WorkWith) <-chan web.WorkEvent { return events }
	needs.Work.AnswerJob = func(string, string, string) error { return nil }
	w, p := openWith(t, needs)
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.says(p.do("work", "build", fields{"text": "A greeting in web"}), "done")
	events <- web.WorkEvent{Kind: web.WorkAsked, Job: "ask-1", Question: web.WorkQuestion{ID: "q", Text: grow, Choices: []web.WorkChoice{{ID: "grow", Label: "Grow this branch"}, {ID: "no", Label: "Not now", No: true}}}}
	p.shows("places.work.loaded", true)
	return w, p, events
}

// The user's own Not now is no failure: Tasks says that it is left for later and offers the
// order again, whichever window it was said in.
func TestNotNowIsNoFailure(t *testing.T) {
	t.Parallel()
	for name, here := range map[string]bool{"in this window": true, "in another window": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, events := ordered(t)
			job := at(p.shows("places.work.jobs.0.question.text", grow), "places.work.jobs.0").(map[string]any)
			if here {
				p.says(p.do("work", "answer", fields{"id": job["id"], "question": at(job, "question.id"), "choice": "no"}), "done")
			}
			events <- web.WorkEvent{Kind: web.WorkFailed, Text: notGrown, Left: !here}
			close(events)
			p.shows("places.work.jobs.0.failure", notGrown)
			b := tasksOf(t, p)
			row := `slot.querySelectorAll(".ct-row").find(n => n.textContent.includes("A greeting in web"))`
			got := b.says(row+`.textContent`, "left for later", notGrown, "Order it again")
			if strings.Contains(got, "not finished") || strings.Contains(got, "Try again") {
				t.Errorf("the row says %s", got)
			}
			b.says(row+`.dataset.state`, "stop")
			b.calm()
		})
	}
}

// What goes wrong before anything has started still counts as failed, also after a Yes.
func TestAFailureAfterYesIsOne(t *testing.T) {
	t.Parallel()
	p, events := ordered(t)
	job := at(p.shows("places.work.jobs.0.question.text", grow), "places.work.jobs.0").(map[string]any)
	p.says(p.do("work", "answer", fields{"id": job["id"], "question": at(job, "question.id"), "choice": "grow"}), "done")
	events <- web.WorkEvent{Kind: web.WorkFailed, Text: "The branch could not be written."}
	close(events)
	p.shows("places.work.jobs.0.state", "failed")
	tasksOf(t, p).says(`slot.textContent`, "not finished", "Try again")
}

// A Not now to a worker that has begun does not hide that its work broke off.
func TestAFailureAfterItBeganIsOne(t *testing.T) {
	t.Parallel()
	p, events := ordered(t)
	events <- web.WorkEvent{Kind: web.WorkAsked, Job: "ask-1", Question: web.WorkQuestion{ID: "q", Withdrawn: true}}
	events <- web.WorkEvent{Kind: web.WorkActivityStep, Job: "r1", Activity: web.WorkActivity{ID: "1", Title: "Change a.go", State: "started"}}
	events <- web.WorkEvent{Kind: web.WorkAsked, Job: "r1", Question: web.WorkQuestion{ID: "q2", Text: "May it?", Choices: []web.WorkChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "Not now", No: true}}}}
	job := at(p.shows("places.work.jobs.0.question.text", "May it?"), "places.work.jobs.0").(map[string]any)
	p.says(p.do("work", "answer", fields{"id": job["id"], "question": at(job, "question.id"), "choice": "n"}), "done")
	events <- web.WorkEvent{Kind: web.WorkFailed, Text: "The engine ended."}
	close(events)
	p.shows("places.work.jobs.0.state", "failed")
}

// Activity and Logs do not colour what was left for later as something that went wrong.
func TestLeftForLaterIsNotRed(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Logs.LastLines = func(int) ([]web.LogLine, error) {
		return []web.LogLine{{Time: time.Now(), Kind: "build", Text: leftLine},
			{Time: time.Now(), Kind: "build", Text: "Build of “A badge” failed: The engine ended."}}, nil
	}
	_, p := openWith(t, needs)
	board := p.shows("activity.0.tone", "bad")
	if got := at(board, "activity.1.tone"); got != "" {
		t.Errorf("what was left for later is %v", got)
	}
}
