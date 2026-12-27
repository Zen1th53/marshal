package terminal

import (
	"context"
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

// What stands still is told as such and does not move.
func TestRestingLine(t *testing.T) {
	w := &window{now: time.Now, screen: &screen.Screen{}}
	k := &talk{job: &job{standing: "Waits for a free place."}, turn: &turn{}}
	w.main, w.at = &talk{}, k
	if m := w.moving(); !m.Still || m.Word != "Waits for a free place." || w.state(k) != "Waiting" {
		t.Errorf("%+v %q", m, w.state(k))
	}
}

func TestWorkerClockAfterBranchWait(t *testing.T) {
	c := newCrew()
	const wait = "Waits until the work on this branch is merged or put aside."
	c.jobs[0].Waits = wait
	_, needs := c.needs()
	s := c.sit(t, needs)
	s.tap("[ A worker waits ]")
	s.sees(wait)
	s.pass(17 * time.Minute)
	start := s.clock
	s.pass(3 * time.Second)
	c.change(func() {
		c.jobs[0].Waits = ""
		c.jobs[0].Started = start
		c.runs[0].Started = start
	})
	s.gone(wait)
	s.sees("  3 s")
}

func TestWaitingWorkerHasNoWorkClock(t *testing.T) {
	c := newCrew()
	c.jobs[0].Waits = "Waits for a free place."
	c.jobs[0].Started = time.Date(2026, 1, 5, 13, 45, 0, 0, time.Local)
	_, needs := c.needs()
	s := c.sit(t, needs)
	s.tap("[ A worker waits ]")
	s.sees("Waits for a free place.")
	if strings.Contains(s.glass.text(), "1021 s") {
		t.Fatal("a waiting worker shows elapsed work")
	}
}

func TestWorkerClockAfterPause(t *testing.T) {
	c := newCrew()
	c.jobs[0].Started = time.Date(2026, 1, 5, 14, 1, 57, 0, time.Local)
	_, needs := c.needs()
	s := c.sit(t, needs)
	s.tap("[ 1 at work ]")
	s.sees("  4 s")
	s.tap("[ Pause it ]")
	s.sees("[ Let it go on ]")
	s.pass(17 * time.Minute)
	s.tap("[ Let it go on ]")
	s.sees("[ Pause it ]")
	s.sees("  5 s")
}

func TestReplyClockAfterQuestion(t *testing.T) {
	w, needs := newWorld("garden")
	s := sit(t, needs)
	defer close(w.stream)
	s.sees("Engine One Large high")
	s.press("Write the list")
	s.tap("[ Send ]")
	<-w.sent
	s.pass(2 * time.Second)
	w.stream <- Event{Kind: Question, QuestionID: "q", Text: "Save the list?",
		Choices: []QuestionChoice{{ID: "yes", Label: "Save it"}}}
	s.sees("[ Save it ]")
	s.pass(17 * time.Minute)
	s.tap("[ Save it ]")
	s.sees("✓ Save it")
	s.pass(time.Second)
	w.stream <- Event{Kind: Thinking, On: true, Text: "Saving"}
	s.sees("Thinking  3 s")
}
