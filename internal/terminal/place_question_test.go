package terminal

import (
	"context"
	"sync/atomic"
	"testing"
)

// Work that was ordered on the page asks for its branch before it has begun, under a name of
// its own. Its question can be answered here, and it stays one piece of work when it begins and
// gets the name of its run.
func TestTheQuestionForABranchOfThePage(t *testing.T) {
	_, needs := joined()
	stream, did := make(chan Event), make(chan string, 1)
	var begun atomic.Bool
	needs.Work.Jobs = func() []WorkJob {
		if begun.Load() {
			return []WorkJob{{ID: "r7", What: "build", Run: "r7", Title: "Take a coupon off"}}
		}
		return []WorkJob{{ID: "tree-1", What: "build", Title: "Take a coupon off", Asks: "tree-2"}}
	}
	needs.Work.Watch = func(context.Context, string) (<-chan Event, bool) { return stream, true }
	needs.Work.AnswerJob = func(job, question, choice string) error {
		did <- job + " " + question + " " + choice
		return nil
	}
	s := sit(t, needs)
	stream <- Event{Kind: Question, Job: "tree-1", QuestionID: "tree-2", Text: "Grow the branch price/coupon for “Take a coupon off”?",
		Choices: []QuestionChoice{{ID: "grow", Label: "Grow this branch"}, {ID: "no", Label: "Not now", No: true}}}
	s.sees("Grow the branch price/coupon")
	s.tap("[ Grow this branch ]")
	s.did(did, "tree-1 tree-2 grow")
	stream <- Event{Kind: TextPiece, Job: "r7", Text: "Digging."}
	begun.Store(true)
	s.post(func(w *window) { w.askJobs() })
	s.taken()
	s.until("follow it once", func() bool {
		return s.within(func(w *window) bool {
			return !w.asking && len(w.joining) == 0 && len(w.jobs) == 1 && w.jobs[0].job.id == "r7"
		})
	})
	s.within(func(w *window) bool { w.look(w.jobs[0]); return true })
	s.sees("✓ Grow this branch")
	close(stream)
}
