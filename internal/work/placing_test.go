//go:build unix

package work

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/tools"
)

// Work that is ordered in a window is among the jobs as soon as it asks where it belongs, under
// one name from then on. A click in any window answers it; without a yes nothing of it is left.
func TestThePlaceIsAskedInTheWork(t *testing.T) {
	left := errors.New("Left for later.")
	for _, end := range []string{"grow", "no", "stop"} {
		t.Run(end, func(t *testing.T) {
			n := shop(t)
			var happened atomic.Int32
			grown := n.Resolve
			n.Resolve = func(ctx context.Context, task Task) (TreeHead, error) {
				ask := AsksPlace(ctx)
				if ask == nil {
					t.Error("nobody can be asked")
					return TreeHead{}, left
				}
				choice, ok := ask(ctx, Question{Text: "Grow it?", Choices: []Choice{{ID: "grow", Label: "Grow"}, {ID: "no", Label: "Not now", No: true}}})
				if ok != (end != "stop") {
					t.Errorf("answered %t", ok)
				}
				if choice != "grow" {
					return TreeHead{}, left
				}
				task.Head = "orders"
				return grown(ctx, task)
			}
			n.Happened = func(Happening) { happened.Add(1) }
			h := connected(n)
			defer h.Close()
			h.workers.Git = func(context.Context, string, ...string) (string, string, int) { return "", "", 1 }
			events := h.Build(t.Context(), BuildOrder{Task: Task{Do: "Pay"}, Engine: EngineChoice{Engine: "test"}})
			first := <-events
			jobs := h.Jobs()
			if first.Kind != Asked || len(jobs) != 1 || jobs[0].ID != first.Job || jobs[0].Question == nil || jobs[0].Question.ID != first.Question.ID || jobs[0].Waits == "" {
				t.Fatalf("%+v %+v", first, jobs)
			}
			seen, there := h.Watch(t.Context(), first.Job)
			if !there || (<-seen).Question.ID != first.Question.ID {
				t.Error("another window cannot follow it")
			}
			if err := h.Answer(first.Job, first.Question.ID, "something else"); err == nil {
				t.Error("a choice that is not offered")
			}
			if end == "stop" {
				h.Stop(first.Job)
			} else if err := h.Answer(first.Job, first.Question.ID, end); err != nil {
				t.Fatal(err)
			} else if h.Answer(first.Job, first.Question.ID, end) == nil {
				t.Error("answered twice")
			}
			last := first
			for e := range events {
				if last = e; e.Job != first.Job {
					t.Errorf("it is called %q and then %q", first.Job, e.Job)
				}
			}
			runs, err := h.Runs()
			if err != nil {
				t.Fatal(err)
			}
			if end == "grow" {
				soon(t, "the news of it", func() bool { return happened.Load() > 0 }) // it comes after the last event
				if last.Text == left.Error() {                                        // this Git fails, so the worker itself cannot begin
					t.Errorf("%+v, told %d times", last, happened.Load())
				}
				return
			}
			for until := time.Now().Add(5 * time.Second); len(h.Jobs()) > 0 && time.Now().Before(until); time.Sleep(time.Millisecond) {
			}
			if last.Kind != Failed || last.Text != left.Error() || len(runs) != 0 || len(h.Jobs()) != 0 || happened.Load() != 0 {
				t.Errorf("%+v, %d runs, %d jobs, told %d times", last, len(runs), len(h.Jobs()), happened.Load())
			}
			if _, still := h.Watch(t.Context(), first.Job); still {
				t.Error("it can still be followed")
			}
		})
	}
}

var growOrNot = Question{Text: "Grow the branch orders for “Pay”?", Choices: []Choice{{ID: "grow", Label: "Grow"}, {ID: "no", Label: "Not now", No: true}}}

var errNotGrown = errors.New("The branch was not grown.")

// growing is a shop in which every place is grown after a click, with an engine that finishes at once.
func growing(t *testing.T) (n Needs, git func(context.Context, string, ...string) (string, string, int)) {
	n = shop(t)
	grown := n.Resolve
	n.Resolve = func(ctx context.Context, task Task) (TreeHead, error) {
		if ask := AsksPlace(ctx); ask != nil {
			choice, answered := ask(ctx, growOrNot)
			switch {
			case !answered:
				return TreeHead{}, errNotGrown
			case choice != "grow":
				return TreeHead{}, ErrBranchDeferred
			}
		}
		if task.Head == "" {
			task.Head = "orders"
		}
		return grown(ctx, task)
	}
	n.OpenWorker = func(context.Context, Opening, TreeHead) (Session, error) { return "worker", nil }
	n.Engine.Close = func(Session) {}
	n.Engine.Send = func(context.Context, Session, Message) <-chan Event {
		ch := make(chan Event, 2)
		ch <- Event{Kind: TextPiece, Text: "Done.\nJoin: none needed"}
		ch <- Event{Kind: Finished}
		close(ch)
		return ch
	}
	var branch string
	return n, workerGit(t, n.Folder, &branch)
}

func payOrder() BuildOrder {
	return BuildOrder{Task: Task{Title: "Pay", Do: "Pay"}, Engine: EngineChoice{Engine: "test"}}
}

// nothingLeft fails when an order that did not begin is still seen anywhere.
func nothingLeft(t *testing.T, h *Head, runs int) {
	t.Helper()
	soon(t, "the end of the order", func() bool { return len(h.Jobs()) == 0 })
	all, err := h.SavedRuns()
	happened, bad := h.lastEvents()
	steps, wrong := h.needs.Store.List(stepsKind)
	if err != nil || bad != nil || wrong != nil || len(all) != runs || len(happened) != 0 || len(steps) != 0 {
		t.Errorf("%d runs, receipts %+v, %d records of steps, %v %v %v", len(all), happened, len(steps), err, bad, wrong)
	}
}

func TestAnOrderIsOnceInEveryListFromItsQuestionOn(t *testing.T) {
	n, git := growing(t)
	h := connected(n)
	defer h.Close()
	h.workers.Git = git
	events := h.Build(t.Context(), payOrder())
	first := <-events
	names, end, seen := map[string]bool{}, make(chan bool), make(chan int)
	go func() {
		most := 0
		for {
			select {
			case <-end:
				seen <- most
				return
			default:
				jobs := h.Jobs()
				most = max(most, len(jobs))
				for _, j := range jobs {
					names[j.ID] = true
				}
				time.Sleep(50 * time.Microsecond)
			}
		}
	}()
	answers := make(chan error, 2) // both windows are clicked at once
	for range 2 {
		go func() { answers <- h.Answer(first.Job, first.Question.ID, "grow") }()
	}
	if one, two := <-answers, <-answers; (one == nil) == (two == nil) {
		t.Errorf("the two clicks: %v, %v", one, two)
	}
	var last Event
	for last = range events {
	}
	close(end)
	most := <-seen
	runs, err := h.SavedRuns()
	if err != nil || last.Kind != Finished || most > 1 || len(names) > 1 || len(runs) != 1 || runs[0].ID != first.Job {
		t.Errorf("%+v, at most %d jobs named %v, runs %+v, %v", last, most, names, runs, err)
	}
}

// Marshal can end before the click and right after it.
func TestQuitAroundTheQuestionLeavesNoSecondOrder(t *testing.T) {
	for _, clicked := range []bool{false, true} {
		n, git := growing(t)
		h := connected(n)
		h.workers.Git = git
		events := h.Build(context.WithoutCancel(t.Context()), payOrder())
		first := <-events
		if clicked {
			if err := h.Answer(first.Job, first.Question.ID, "grow"); err != nil {
				t.Fatal(err)
			}
		}
		h.Close()
		for range events {
		}
		next := connected(n)
		next.workers.Git = git
		if !clicked {
			nothingLeft(t, next, 0)
		} else if runs, err := next.SavedRuns(); err != nil || len(runs) > 1 || len(runs) == 1 && runs[0].ID != first.Job || len(next.Jobs()) != 0 {
			t.Errorf("%+v %v", runs, err)
		}
		next.Close()
	}
}

// A click that comes after a stop must not grow anything.
func TestAStopCountsBeforeALaterClick(t *testing.T) {
	n, git := growing(t)
	h := connected(n)
	defer h.Close()
	h.workers.Git = git
	for range 300 {
		events := h.Build(t.Context(), payOrder())
		first := <-events
		h.Stop(first.Job)
		if h.Answer(first.Job, first.Question.ID, "grow") == nil {
			t.Fatal("the click was taken after the stop")
		}
		for range events {
		}
	}
	nothingLeft(t, h, 0)
}

// While its place is asked there is no run of a task yet, but it is not free for a second worker.
func TestATaskWhosePlaceIsAskedIsTaken(t *testing.T) {
	n, git := growing(t)
	n.Conversation = func(string) (Conversation, bool) { return Conversation{}, false }
	h := connected(n)
	defer h.Close()
	h.workers.Git = git
	task, err := h.AddTask(Task{Title: "Pay", Do: "Pay"})
	if err != nil {
		t.Fatal(err)
	}
	state := func() TaskState {
		list, err := h.TaskList()
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		return list[0].State
	}
	o := payOrder()
	o.Task = task
	events := h.Build(t.Context(), o)
	first := <-events
	if state() != TaskRunning {
		t.Error("the task is said to be ", state())
	}
	if _, err := h.toolBuild(t.Context(), tools.Call{"task": []byte(`"` + task.ID + `"`)}); err == nil || !strings.Contains(err.Error(), "at this task already") {
		t.Error("the chat can order it a second time: ", err)
	}
	if len(h.Jobs()) != 1 {
		t.Errorf("%+v", h.Jobs())
	}
	if err := h.Answer(first.Job, first.Question.ID, "no"); err != nil {
		t.Fatal(err)
	}
	for range events {
	}
	if state() != TaskOpen {
		t.Error("after Not now the task is said to be ", state())
	}
	nothingLeft(t, h, 0)
}

// The engine of the chat is told once what waits, or it orders the same again.
func TestTheChatIsToldWhatIsAsked(t *testing.T) {
	n, git := growing(t)
	h := connected(n)
	defer h.Close()
	h.workers.Git = git
	events := h.Build(t.Context(), payOrder())
	first := <-events
	text, err := h.Digest()
	if err != nil || strings.Count(text, growOrNot.Text) != 1 || !strings.Contains(text, first.Job) {
		t.Error(text, err)
	}
	if _, err := h.Steps(first.Job); err == nil {
		t.Error("it has steps before it is a run")
	}
	h.Stop(first.Job)
	for range events {
	}
	nothingLeft(t, h, 0)
}

// Words that the user has forgotten stand in the name of the order and in its question.
func TestTheQuestionOfForgottenWorkIsNotTold(t *testing.T) {
	f := olderWork(t)
	grown := f.needs.Resolve
	f.needs.Resolve = func(ctx context.Context, task Task) (TreeHead, error) {
		if ask := AsksPlace(ctx); ask != nil {
			q := growOrNot
			q.Text = "Grow the branch orders for “" + task.Title + "”?"
			if _, answered := ask(ctx, q); !answered {
				return TreeHead{}, errNotGrown
			}
		}
		return grown(ctx, task)
	}
	events := f.Rework(t.Context(), ReworkOrder{Run: "old", Note: "Go on."})
	first := <-events
	digest, err := f.Digest()
	waiting, bad := f.waiting()
	if first.Kind != Asked || err != nil || bad != nil || strings.Contains(digest+waiting+f.hands(), secret) {
		t.Error(first, digest, waiting, f.hands(), err, bad)
	}
	f.Stop(first.Job)
	for range events {
	}
}

// Work that is sent back is in the list too while its place is asked. Without a yes the old one is as it was.
func TestWorkThatIsSentBackAsksToo(t *testing.T) {
	for _, end := range []string{"no", "stop", "changed"} {
		t.Run(end, func(t *testing.T) {
			n, git := growing(t)
			var happened atomic.Int32
			n.Happened = func(Happening) { happened.Add(1) }
			h := connected(n)
			defer h.Close()
			h.workers.Git = git
			k := kept{Top: n.Folder, Owner: "pay", Scope: TreeHead{Head: "accounts", Folder: "src/accounts", Revision: 4, Digest: "shop", Reference: "selection"},
				Choice: EngineChoice{Engine: "test"}, Run: Run{ID: "pay", Task: Task{Title: "Pay"}, Branch: "pay", Into: "main", State: RunFinished, Commit: "worker", Base: "base"}}
			if err := h.save(k); err != nil {
				t.Fatal(err)
			}
			before, _ := h.SavedRuns()
			events := h.Rework(t.Context(), ReworkOrder{Run: "pay", Note: "Go on."})
			first := <-events
			if jobs := h.Jobs(); first.Kind != Asked || len(jobs) != 1 || jobs[0].ID != first.Job {
				t.Fatal(first, jobs)
			}
			switch end {
			case "stop":
				h.Stop(first.Job)
			case "no":
				_ = h.Answer(first.Job, first.Question.ID, "no")
			case "changed":
				_ = h.Answer(first.Job, first.Question.ID, "grow")
			}
			var last Event
			for last = range events {
			}
			if last.Kind != Failed || end == "changed" && last.Text != placeChanged.Error() || happened.Load() != 0 {
				t.Error(last, happened.Load())
			}
			nothingLeft(t, h, 1)
			if after, _ := h.SavedRuns(); after[0].Decision != before[0].Decision || after[0].Newer != "" {
				t.Errorf("%+v", after)
			}
		})
	}
}

// A plan can ask for the place of each task. A stop then, or the end of Marshal, is no failure.
func TestAPlanIsStoppedAtItsSecondQuestion(t *testing.T) {
	for _, quit := range []bool{false, true} {
		n, _ := growing(t)
		n.Engine.OpenFor = func(context.Context, Opening) (Session, error) { return "planner", nil }
		n.Engine.Send = func(context.Context, Session, Message) <-chan Event {
			ch := make(chan Event, 2)
			ch <- Event{Kind: TextPiece, Text: "Task: Pay\nHead: orders\nDo: pay\nTask: Sign in\nHead: accounts\nDo: sign in"}
			ch <- Event{Kind: Finished}
			close(ch)
			return ch
		}
		h := connected(n)
		events := h.Plan(context.WithoutCancel(t.Context()), PlanOrder{Text: "A shop", Engine: EngineChoice{Engine: "test"}})
		var asked []Question
		var last Event
		var open []string
		for last = range events {
			switch last.Kind {
			case Withdrawn:
				open = slices.DeleteFunc(open, func(id string) bool { return id == last.Question.ID })
			case Asked:
				asked, open = append(asked, last.Question), append(open, last.Question.ID)
				if len(asked) == 1 {
					if err := h.Answer(last.Job, last.Question.ID, "grow"); err != nil {
						t.Error(err)
					}
					open = nil
				} else if h.Answer(last.Job, asked[0].ID, "grow") == nil {
					t.Error("the first question is answered again")
				} else if quit {
					go h.Close()
				} else {
					h.Stop(last.Job)
				}
			}
		}
		tasks, err := h.Tasks()
		if len(asked) != 2 || last.Kind != Finished || !last.Stopped || last.Closed != quit || len(tasks) != 0 || err != nil || len(open) != 0 {
			t.Error(quit, len(asked), last, tasks, err, open)
		}
		h.Close()
	}
}
