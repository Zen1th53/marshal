package terminal

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

const (
	placeStopped = "You stopped this order, so nothing was started."
	placeLater   = "You left this order for later, so nothing was started."
)

func TestPlaceNotice(t *testing.T) {
	for _, why := range []string{placeStopped, placeLater} {
		t.Run(why, func(t *testing.T) {
			_, needs := joined()
			o := &ordered{asks: "q2", stream: make(chan Event), did: make(chan string, 4)}
			needs.Work = o.work()
			s := sit(t, needs)
			s.sees("[ 1 at work ]")
			o.stream <- o.question("q2", "Grow the branch pond?")
			s.sees("Grow the branch pond?")
			o.set("")
			o.stream <- Event{Kind: Finished, Job: "r7", Stopped: true, Text: why}
			close(o.stream)
			s.sees(why)
		})
	}
}

func placeWork() Work {
	return Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
		Runs:      func() ([]Run, error) { return nil, nil },
		Arranged:  func() ([]Arrangement, error) { return nil, nil },
		Arrange:   func(string, []string, []string) error { return nil },
		Replan:    func(context.Context, string, Choice) <-chan Event { return nil },
	}
}

func TestPlaceRestored(t *testing.T) {
	for _, why := range []string{"Marshal was closed before you chose a place, so nothing was started.", placeStopped, placeLater} {
		t.Run(why, func(t *testing.T) {
			_, n := joined()
			n.Work = placeWork()
			order := Task{ID: "place:tree-1", Title: why, Do: "pond: Dig\nKeep the reeds"}
			n.Work.Tasks = func() ([]Task, error) { return []Task{order}, nil }
			did := make(chan string, 2)
			streams := make(chan chan Event, 2)
			n.Work.Build = func(_ context.Context, task Task, _ Choice) <-chan Event {
				stream := make(chan Event, 1)
				streams <- stream
				did <- task.ID + "|" + task.Title + "|" + task.Do
				return stream
			}
			n.Work.RemoveTask = func(id string) error { did <- id; return nil }
			s := sit(t, n)
			s.tap("[ Functions ]", "  Build")
			s.sees("[ Remove ]")
			got := s.glass.text()
			for _, want := range []string{why, "pond: Dig", "Keep the reeds", "Try again", "Remove"} {
				if strings.Count(got, want) != 1 {
					t.Fatalf("wanted %q once in\n%s", want, got)
				}
			}
			if strings.Contains(got, "Arrange the tasks") || strings.Contains(got, "Split it differently") {
				t.Fatal("plan actions for a free order")
			}
			s.tap("Try again")
			s.did(did, order.ID+"||"+order.Do)
			stream := <-streams
			stream <- Event{Kind: Finished, Job: "tree-2", Stopped: true, Text: placeLater}
			close(stream)
			s.sees("[ Back to the conversation ]")
			s.sees("You left this order for later")
			s.sees("Try again")
			if got := s.glass.text(); strings.Count(got, "nothing was started.") != 1 || strings.Contains(got, "Show the result") {
				t.Fatal(got)
			}
			s.tap("Try again")
			s.did(did, "place:tree-2||"+order.Do)
			next := <-streams
			next <- Event{Kind: Finished, Job: "worker"}
			close(next)
			s.sees("[ Show the result ]")
		})
	}
}

func TestPlaceAmongPlannedTasks(t *testing.T) {
	_, n := joined()
	n.Work = placeWork()
	n.Work.Build = func(context.Context, Task, Choice) <-chan Event { return nil }
	n.Work.Tasks = func() ([]Task, error) {
		return []Task{{ID: "t", Title: "Weed"}, {ID: "place:tree-1", Title: placeStopped, Do: "Dig"}}, nil
	}
	s := sit(t, n)
	s.tap("[ Functions ]", "  Build", "Arrange the tasks")
	s.loses("Give it to a worker")
	s.sees("Weed")
	if strings.Contains(s.glass.text(), "You stopped") {
		t.Error(s.glass.text())
	}
	s.tap("  Weed")
	s.sees("Save the files")
	if got := s.glass.text(); strings.Contains(got, "You stopped") || strings.Contains(got, "It begins when") {
		t.Error(got)
	}
}

func TestPlaceRetry(t *testing.T) {
	_, n := joined()
	n.Work = placeWork()
	did := make(chan string, 3)
	n.Work.Build = func(_ context.Context, task Task, _ Choice) <-chan Event {
		did <- task.ID + "|" + task.Do
		stream := make(chan Event, 2)
		if task.ID == "" {
			stream <- Event{Kind: Finished, Job: "tree-1", Stopped: true, Text: placeStopped}
		} else {
			stream <- Event{Kind: TextPiece, Job: "worker", Text: "Digging."}
			stream <- Event{Kind: Finished, Job: "worker"}
		}
		close(stream)
		return stream
	}
	s := sit(t, n)
	s.tap("[ Functions ]", "  Build")
	s.sees("Give it to a worker")
	s.press("Dig a pond")
	s.tap("Give it to a worker")
	s.did(did, "|Dig a pond")
	s.sees("You stopped this order")
	s.sees("Try again")
	s.pass(time.Second)
	col, row, _ := s.glass.find("Try again")
	s.press(strings.Repeat(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", col+2, row, col+2, row), 2))
	s.did(did, "place:tree-1|Dig a pond")
	s.sees("Digging.")
	s.sees("[ Show the result ]")
	s.tap("[ Back to the conversation ]", "[ Functions ]")
	s.sees("Since this start")
	if got := s.glass.text(); strings.Count(got, "Build: Dig a pond") != 1 {
		t.Fatal(got)
	}
}

func TestPlaceRemoveNarrow(t *testing.T) {
	for _, light := range []bool{false, true} {
		_, n := joined()
		n.Work = placeWork()
		n.Work.Build = func(context.Context, Task, Choice) <-chan Event { return nil }
		tasks := make(chan []Task, 1)
		tasks <- []Task{{ID: "place:first", Title: placeLater, Do: "Dig a pond"}, {ID: "place:second", Title: placeStopped, Do: "Plant reeds"}}
		n.Work.Tasks = func() ([]Task, error) { list := <-tasks; tasks <- list; return list, nil }
		did := make(chan string, 2)
		n.Work.RemoveTask = func(id string) error { list := <-tasks; tasks <- list[1:]; did <- id; return nil }
		s := sit(t, n)
		s.tap("[ Functions ]", "  Build")
		s.sees("[ Remove ]")
		s.within(func(w *window) bool { w.cols = 42; w.able.None = false; w.able.Light = light; w.paint(); return true })
		s.sees("Dig a pond")
		s.sees("Plant reeds")
		s.sees("Try again")
		s.tap("[ Remove ]")
		s.did(did, "place:first")
		s.loses("Dig a pond")
		s.sees("Plant reeds")
	}
}

func TestPlacePlannedRetry(t *testing.T) {
	_, n := joined()
	n.Work = placeWork()
	n.Work.Tasks = func() ([]Task, error) { return []Task{{ID: "weed", Title: "Weed"}}, nil }
	did := make(chan string, 3)
	streams := make(chan chan Event, 2)
	n.Work.Build = func(_ context.Context, task Task, _ Choice) <-chan Event {
		stream := make(chan Event, 3)
		streams <- stream
		did <- task.ID
		return stream
	}
	n.Work.AnswerJob = func(job, question, choice string) error { did <- choice; return nil }
	s := sit(t, n)
	s.tap("[ Functions ]", "  Build", "  Weed")
	s.did(did, "weed")
	first := <-streams
	first <- Event{Kind: Question, Job: "tree-1", QuestionID: "q", Text: "Grow the branch pond?", Choices: []QuestionChoice{{ID: "grow", Label: "Grow this branch"}, {ID: "no", Label: "Not now", No: true}}}
	s.tap("[ Not now ]")
	s.did(did, "no")
	first <- Event{Kind: Finished, Job: "tree-1", Stopped: true, Text: placeLater, Facts: Facts{Took: time.Second}}
	close(first)
	s.sees("You left this order for later")
	if got := s.glass.text(); strings.Contains(got, "Stopped") || strings.Contains(got, "Try again") {
		t.Error(got)
	}
	s.tap("Show the tasks", "  Weed")
	s.did(did, "weed")
	second := <-streams
	second <- Event{Kind: Finished, Job: "worker"}
	close(second)
	s.sees("[ Show the result ]")
	s.tap("[ Back to the conversation ]", "[ Functions ]")
	s.sees("Since this start")
	if got := s.glass.text(); strings.Count(got, "Build: Weed") != 1 {
		t.Fatal(got)
	}
}

func TestPlaceNarrowNotice(t *testing.T) {
	for why, short := range map[string]string{
		placeStopped: "Stopped. Nothing started.",
		placeLater:   "Left for later. Nothing started.",
	} {
		_, n := joined()
		o := &ordered{stream: make(chan Event)}
		n.Work = o.work()
		s := sit(t, n)
		s.sees("[ 1 at work ]")
		s.within(func(w *window) bool { w.cols = 40; return true })
		o.stream <- Event{Kind: Finished, Job: "r7", Stopped: true, Text: why}
		close(o.stream)
		s.sees(short)
	}
}
