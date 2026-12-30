package marshal

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// Two clicks at the same moment on one question of a worker, and work that is stopped while its
// question is clicked.

// slowToHear is a refusing worker that takes a while to hear an answer. One that comes meanwhile is
// too late, as with a real engine.
type slowToHear struct {
	refusing
	came  chan string   // the answer that is first
	first chan struct{} // has room for that one
	other chan struct{} // closed when another one comes
}

func (e slowToHear) Answer(_ engines.Session, _, choice string) *engines.Failure {
	select {
	case e.first <- struct{}{}:
	default:
		close(e.other)
		return &engines.Failure{Text: "This question is no longer open."}
	}
	e.came <- choice
	select {
	case <-e.other:
		time.Sleep(100 * time.Millisecond) // both windows have read what they were told
	case <-time.After(2 * time.Second):
	}
	e.answers <- choice
	return nil
}

// The user says one thing in a window and at the same moment something else in the other one. What
// the worker has heard stands in both, and the other click is refused.
func TestTwoClicksAtTheSameMoment(t *testing.T) {
	for _, c := range []struct{ first, choice, card, step, page string }{
		{"terminal", "n", "→ No", "– Change fence.txt", "declined"},
		{"terminal", "y", "✓ Yes", "✗ Change fence.txt", "failed"},
		{"page", "n", "→ No", "– Change fence.txt", "declined"},
	} {
		t.Run(c.first+" "+c.choice, func(t *testing.T) {
			e := slowToHear{refusing{answers: make(chan string), goOn: make(chan struct{})}, make(chan string, 1), make(chan struct{}, 1), make(chan struct{})}
			defer close(e.goOn)
			g, r, _ := inTerminalWith(t, t.TempDir(), t.TempDir(), func(h *engines.Head) engineBranch { e.Head = h; return e })
			g.sees("Ready")
			g.pressesTo("[ Actions ]", "  Functions")
			g.pressesTo("  Functions", "  Build ")
			g.pressesTo("  Build ", "What is to be built?")
			g.writes("Paint the fence", "[ Give it to a worker ]")
			g.sees("Change fence.txt?")
			p := visit(t, r)
			card, onCard, _ := p.card()
			now := r.work.Jobs()[0]
			job, question := now.ID, now.Question.ID
			other := map[string]string{"n": "y", "y": "n"}[c.choice]
			if c.first == "terminal" {
				g.click(map[string]string{"n": "[ No ]", "y": "[ Yes ]"}[c.choice])
				next(t, e.came)
				// The page has taken the click just before it hears of the other one.
				if err := r.needsOfWeb().Work.AnswerJob(job, question, other); err == nil {
					t.Error("the page hears that its click counts")
				}
			} else {
				done := make(chan string, 1)
				go func() {
					status, _ := p.ask("/api/do", map[string]any{"section": "work", "action": "answer", "id": card, "question": onCard, "choice": c.choice})["status"].(string)
					done <- status
				}()
				next(t, e.came)
				if err := r.needsOfTerminal(nil).Work.AnswerJob(job, question, other); err == nil {
					t.Error("the terminal hears that its click counts")
				}
				if status := next(t, done); status != "done" {
					t.Errorf("the click on the page is %q", status)
				}
			}
			g.sees("I left the fence.")
			g.sees(c.card)
			g.sees(c.step)
			soonTrue(t, "the step on the page as "+c.page, func() bool { return p.steps()["Change fence.txt"] == c.page })
			if all := g.shown(); strings.Contains(all, "did not arrive") {
				t.Errorf("the terminal says that the click did not arrive:\n%s", all)
			}
		})
	}
}

// The work is stopped on the page while the terminal has its card open, and the user still clicks
// there. Nobody answered the question, so the card does not say so.
func TestAClickOnWorkThatWasStopped(t *testing.T) {
	r, _ := orders(t)
	defer r.close()
	p := visit(t, r)
	f := p.until("the played engine", func(f frame) bool { return usesModel("large")(f) && f.Conversation.Facts.Mode.Current == "careful" })
	needs := r.needsOfTerminal(nil)
	p.say(f, "builder")
	p.card()
	now := r.work.Jobs()[0]
	job, question := now.ID, now.Question.ID
	events, is := needs.Work.Watch(t.Context(), job)
	if !is {
		t.Fatal("the work is not found")
	}
	for e := range events {
		if e.Kind == terminal.Question && e.QuestionID == question {
			break
		}
	}
	r.work.Stop(job)
	var refused error
	soonTrue(t, "the refusal", func() bool { refused = needs.Work.AnswerJob(job, question, "yes"); return refused != nil })
	taken := false
	for e := range events {
		taken = taken || e.Kind == terminal.Question && e.QuestionID == question && e.Withdrawn
	}
	if !taken {
		t.Errorf("the click is refused with %q, and the terminal never hears that nobody answered", refused)
	}
}

// stopping is a refusing worker that takes no answer any more. It ends when the test lets it.
type stopping struct{ refusing }

func (e stopping) Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event {
	if !strings.HasPrefix(m.Text, "You do one task") {
		return e.Head.Send(ctx, s, m)
	}
	out := make(chan engines.Event)
	go func() {
		defer close(out)
		out <- engines.Event{Kind: engines.KindQuestion, Question: engines.Question{ID: "own", Text: "Change fence.txt?",
			Choices: []engines.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
		<-e.goOn
		out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: "Played"}}
	}()
	return out
}

func (e stopping) Answer(engines.Session, string, string) *engines.Failure {
	return &engines.Failure{Text: "This question is no longer open."}
}

// The same in the window itself: no card is left there that says "Answered".
func TestTheCardOfStoppedWorkIsNotAnswered(t *testing.T) {
	e := stopping{refusing{goOn: make(chan struct{})}}
	g, r, _ := inTerminalWith(t, t.TempDir(), t.TempDir(), func(h *engines.Head) engineBranch { e.Head = h; return e })
	g.sees("Ready")
	g.pressesTo("[ Actions ]", "  Functions")
	g.pressesTo("  Functions", "  Build ")
	g.pressesTo("  Build ", "What is to be built?")
	g.writes("Paint the fence", "[ Give it to a worker ]")
	g.sees("Change fence.txt?")
	r.work.Stop(r.work.Jobs()[0].ID)
	g.pressesTo("[ No ]", "This question is no longer open.")
	close(e.goOn)
	g.sees("Stopped")
	if all := g.shown(); strings.Contains(all, "✓ Answered") {
		t.Errorf("nobody answered, and it says so:\n%s", all)
	}
}
