package terminal

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// crew is a worker that was ordered elsewhere and can stand still.
type crew struct {
	mu     sync.Mutex
	jobs   []WorkJob
	runs   []Run
	stream chan Event
	did    chan string
	bell   chan struct{}
}

// change changes something and signals it, as the window is told of it.
func (c *crew) change(how func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	how()
	select {
	case c.bell <- struct{}{}:
	default:
	}
}

// sit is the window with the worker, whose stream ends before the window is left.
func (c *crew) sit(t *testing.T, needs Needs) *seat {
	s := sit(t, needs)
	t.Cleanup(func() { close(c.stream) })
	return s
}

func (c *crew) needs() (*world, Needs) {
	w, needs := joined()
	needs.Changed = func(context.Context) <-chan struct{} { return c.bell }
	pause := func(on bool) func(string) error {
		return func(id string) error {
			c.change(func() { c.jobs[0].Paused, c.runs[0].Paused = on, on })
			c.did <- map[bool]string{true: "pause ", false: "resume "}[on] + id
			return nil
		}
	}
	needs.Work = Work{
		Functions: func(context.Context) []Function { return nil },
		Jobs:      func() []WorkJob { c.mu.Lock(); defer c.mu.Unlock(); return slices.Clone(c.jobs) },
		Runs:      func() ([]Run, error) { c.mu.Lock(); defer c.mu.Unlock(); return slices.Clone(c.runs), nil },
		Watch:     func(context.Context, string) (<-chan Event, bool) { return c.stream, true },
		StopJob:   func(string) {},
		Pause:     pause(true),
		Resume:    pause(false),
	}
	return w, needs
}

func newCrew() *crew {
	return &crew{stream: make(chan Event), did: make(chan string, 8), bell: make(chan struct{}, 1),
		jobs: []WorkJob{{ID: "r7", What: "build", Run: "r7", Title: "Dig a pond"}},
		runs: []Run{{ID: "r7", Task: Task{Title: "Dig a pond"}, State: RunRunning}}}
}

// A worker at which nobody works is not counted as at work, and stays within reach.
func TestWaitingWorkerIsNotAtWork(t *testing.T) {
	c := newCrew()
	c.jobs[0].Waits = "Waits for a free place."
	_, needs := c.needs()
	looks := make(chan Look, 1)
	looks <- Look{StatusLine: []string{"workers", "turn"}}
	needs.Settings.Look = func(context.Context) <-chan Look { return looks }
	s := c.sit(t, needs)
	s.sees("[ A worker waits ]")
	if text := s.glass.text(); strings.Contains(text, "at work") {
		t.Fatalf("it is counted:\n%s", text)
	}
	s.tap("[ A worker waits ]")
	s.sees("Waits for a free place.")
	s.sees("[ Stop this work ]")
	s.tap("[ Back to the conversation ]")
	c.change(func() { c.jobs[0].Waits = "" })
	s.sees("[ 1 at work ]")
	s.tap("[ Quit ]") // it would still end with the window
	s.sees("1 piece of work is still being done.")
}

// One click pauses a worker, and one lets it go on.
func TestPauseAndResume(t *testing.T) {
	c := newCrew()
	_, needs := c.needs()
	s := c.sit(t, needs)
	s.tap("[ 1 at work ]", "[ Pause it ]")
	s.did(c.did, "pause r7")
	s.sees("Paused")
	s.show("PAUSED")
	s.tap("[ Back to the conversation ]", "[ A worker is paused ]", "[ Let it go on ]")
	s.did(c.did, "resume r7")
	s.sees("[ Pause it ]")
	s.post(func(w *window) { w.openRun("r7", w.closePage) })
	s.tap("[ Pause it ]")
	s.did(c.did, "pause r7")
	s.gone("[ Pause it ]")
}

// A pause from another window changes the button under the work on the screen, so a click that
// was meant for the one before does not count.
func TestPausedElsewhereHoldsClicksBack(t *testing.T) {
	c := newCrew()
	_, needs := c.needs()
	frame(needs, 100, 30, func(w *window) {
		k := &talk{job: &job{id: "r7", what: "build", told: true}, turn: &turn{cancel: func() {}}}
		w.jobs, w.at = []*talk{k}, k
		c.jobs[0].Paused = true
		w.askJobs()
		if (<-w.posts)(); !k.job.paused || w.moved.IsZero() {
			t.Errorf("paused %v, held back %v", k.job.paused, !w.moved.IsZero())
		}
	})
}

// All workers are paused together, also those of another window; the buttons are there only
// for what they can do.
func TestPauseAll(t *testing.T) {
	c := newCrew()
	c.runs = append(c.runs, Run{ID: "r8", Task: Task{Title: "Rake"}, State: RunRunning})
	_, needs := c.needs()
	all := func(on bool) func() int {
		return func() int {
			c.change(func() {
				for i := range c.runs {
					c.runs[i].Paused = on
				}
			})
			return 2
		}
	}
	needs.Work.PauseAll, needs.Work.ResumeAll = all(true), all(false)
	s := c.sit(t, needs)
	s.post(func(w *window) { w.openRuns("All workers", nil) })
	s.sees("[ Pause all workers ]")
	if strings.Contains(s.glass.text(), "go on ]") {
		t.Error("nobody is paused")
	}
	s.tap("[ Pause all workers ]")
	s.sees("2 workers are paused.")
	s.tap("[ Let all paused workers go on ]")
	s.sees("2 workers go on.")
	s.sees("[ Pause all workers ]")
}

// While a review runs the page says so and offers no second one.
func TestUnderReview(t *testing.T) {
	c := newCrew()
	c.jobs, c.runs = nil, []Run{{ID: "r1", Task: Task{Title: "Rake"}, State: RunFinished, Branch: "b1", Reviewing: true}}
	_, needs := c.needs()
	needs.Work.Review = func(context.Context, string, Choice) <-chan Event { return nil }
	s := c.sit(t, needs)
	s.tap("[ A result waits for you ]")
	s.sees("being reviewed")
	if strings.Contains(s.glass.text(), "fresh eyes") {
		t.Error("a second review is offered")
	}
	c.change(func() { c.runs[0].Reviewing = false })
	s.sees("[ Let fresh eyes look at it ]")
}

// The reviews of the user's own changes are found again, also when nothing has changed since,
// and the one that has just ended is opened by its button.
func TestReviewsOfOwnChanges(t *testing.T) {
	c := newCrew()
	c.jobs, c.runs = nil, nil
	_, needs := c.needs()
	needs.Work.Sources = func(context.Context) ([]Source, error) {
		return []Source{{ID: "folder", Name: "Not committed yet"}}, nil
	}
	needs.Work.Changes = func(context.Context, string) (Diff, error) { return Diff{Files: []Changed{{Path: "a.txt"}}}, nil }
	needs.Work.ReviewChanges = func(context.Context, string, Choice) <-chan Event { return c.stream }
	needs.Work.OwnReviews = func() ([]OwnReview, error) {
		return []OwnReview{{ID: "gone", Name: "An old commit"},
			{ID: "folder", Name: "Not committed yet", Review: Review{Engine: "one", Findings: []Finding{{Place: "a.txt:3", Wrong: "The gate is open."}}}}}, nil
	}
	s := sit(t, needs)
	s.tap("[ Actions ]", "  Functions", "  What has changed")
	s.sees("1 finding")
	s.show("REVIEWS")
	s.tap("  An old commit")
	s.sees("Nothing is wrong.")
	s.post(func(w *window) { w.openSource(Source{ID: "folder", Name: "Not committed yet"}) })
	s.tap("[ Let fresh eyes look at it ]")
	c.stream <- Event{Kind: Finished, Job: "j1"}
	close(c.stream)
	s.tap("[ Show the review ]")
	s.sees("The gate is open.")
}

// The user goes on in an ended worker's own session, which stays open until a click.
func TestReopen(t *testing.T) {
	c := newCrew()
	c.jobs, c.runs = nil, []Run{{ID: "r1", Task: Task{Title: "Rake"}, State: RunFinished, Branch: "b1", Reopens: true}}
	_, needs := c.needs()
	needs.Work.Reopen = func(_ context.Context, run, words string) <-chan Event { c.did <- run + " " + words; return c.stream }
	needs.Work.LetFinish = func(run string) error { c.did <- "finish " + run; return nil }
	s := sit(t, needs)
	s.tap("[ A result waits for you ]", "[ Go on in its own session ]")
	s.press("Why the left side?")
	s.sees("Why the left side?")
	s.tap("[ Go on with it ]")
	s.did(c.did, "r1 Why the left side?")
	c.stream <- Event{Kind: TextPiece, Job: "r9", Text: "It was dry."}
	s.sees("It was dry.")
	s.tap("[ Let it finish ]")
	s.did(c.did, "finish r9")
	s.gone("[ Let it finish ]")
	c.stream <- Event{Kind: Finished, Job: "r9"}
	close(c.stream)
}

// A crash question that was answered in another window goes, one that was answered here does
// not come back by an older answer, and the same one again holds no click back.
func TestCrashAnsweredElsewhere(t *testing.T) {
	_, needs := joined()
	frame(needs, 100, 30, func(w *window) {
		answers := make(chan *CrashQuestion)
		w.needs.Install.Crashed = func(context.Context) (*CrashQuestion, *Outcome) { return <-answers, nil }
		ask := func(q *CrashQuestion) {
			w.askCrashed()
			answers <- q
			(<-w.posts)()
		}
		q := &CrashQuestion{ID: "x", Sentence: "May it go?", Choices: []QuestionChoice{{ID: "y", Label: "Send"}}}
		ask(q)
		w.moved = time.Time{}
		if ask(q); w.crash == nil || !w.moved.IsZero() {
			t.Error("the same question is taken for another one")
		}
		if ask(nil); w.crash != nil || w.moved.IsZero() {
			t.Error("the card stays")
		}
		ask(q)
		w.askCrashed()
		w.crashNote(*w.crash).do[0]() // the click comes before the answer
		answers <- q
		if (<-w.posts)(); w.crash != nil {
			t.Error("the answered card is back")
		}
	})
}

// A newer Marshal is not offered any more once it is installed.
func TestNewerIsTakenBack(t *testing.T) {
	_, needs := joined()
	found := make(chan Update, 1)
	found <- Update{Newer: true, Version: "9.9"}
	needs.Install.NewVersion = func(context.Context) Update { u := <-found; found <- u; return u }
	s := sit(t, needs)
	s.sees("Marshal 9.9 is out")
	<-found
	found <- Update{}
	s.post(func(w *window) { w.lookAround() })
	s.loses("Marshal 9.9 is out")
}

// Deleting the conversation on the screen says both: that it is gone, and where the text is.
func TestDeletedWithTextInTheBox(t *testing.T) {
	_, needs := joined()
	needs.DeleteConversation = func(context.Context, string) error { return nil }
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("The one in the title.")
	s.press("half a thought")
	s.sees("half a thought")
	s.post(func(w *window) { w.openAbout(Conversation{ID: "c1", Title: "Name the project's parts"}) })
	s.tap("[ Delete it ]", "[ Yes, delete it ]")
	s.sees("It is deleted. " + isAside)
}

// Where work goes on without the window, closing it stops nothing: the end of its contexts has
// ErrLeft as its cause. The other way ends everything and Marshal too.
func TestTwoWaysToQuit(t *testing.T) {
	for label, left := range map[string]bool{"[ Close this window, the work goes on ]": true, "[ Stop everything and quit ]": false} {
		w, needs := joined()
		ended := make(chan bool, 1)
		needs.WorkGoesOn, needs.End = true, func() { ended <- true }
		s := sit(t, needs)
		s.say(w, "dig")
		var turn context.Context
		s.within(func(k *window) bool { turn = k.ctx; return true })
		s.tap("[ Quit ]")
		s.sees("1 reply is still coming.")
		s.show("QUIT")
		s.tap(label)
		if !left {
			<-turn.Done()
			close(w.stream)
		}
		select {
		case <-s.left:
		case <-time.After(3 * time.Second):
			t.Fatal("the window stays")
		}
		if errors.Is(context.Cause(turn), ErrLeft) != left || (len(ended) == 0) != left {
			t.Errorf("%s: the cause is %v, Marshal ended %v", label, context.Cause(turn), len(ended) == 1)
		}
		if left {
			close(w.stream)
		}
	}
}

// What stands still is told as such and does not move.
func TestRestingLine(t *testing.T) {
	w := &window{now: time.Now, screen: &screen.Screen{}}
	k := &talk{job: &job{standing: "Waits for a free place."}, turn: &turn{}}
	w.main, w.at = &talk{}, k
	if m := w.moving(); !m.Still || m.Word != "Waits for a free place." || w.state(k) != "Waiting" {
		t.Errorf("%+v %q", m, w.state(k))
	}
}
