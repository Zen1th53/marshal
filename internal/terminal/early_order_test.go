package terminal

import (
	"context"
	"errors"
	"testing"
)

// builds is a window whose engines are listed only when the test says so, with what its
// workers are given.
func builds(t *testing.T) (needs Needs, listed chan error, given chan Choice) {
	t.Helper()
	_, needs = permitted()
	engines := needs.Engines
	listed, given = make(chan error), make(chan Choice, 5)
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		if err := <-listed; err != nil {
			return nil, Choice{}, err
		}
		return engines(ctx)
	}
	needs.Work.Functions = func(context.Context) []Function {
		return []Function{{ID: "build", Name: "Build", Ready: true}, {ID: "plan", Name: "Plan", Ready: true}}
	}
	needs.Work.Build = func(ctx context.Context, _ Task, c Choice) <-chan Event { given <- c; return atWork(ctx) }
	needs.Work.Plan = func(ctx context.Context, _ string, _ []File, c Choice) <-chan Event {
		given <- c
		return atWork(ctx)
	}
	return needs, listed, given
}

// atWork is the stream of work that goes on until it is stopped.
func atWork(ctx context.Context) <-chan Event {
	stream := make(chan Event)
	go func() { <-ctx.Done(); close(stream) }()
	return stream
}

const looking = "The engines are still being looked for."

// Work that is ordered before the engines are listed begins as soon as they are, as a
// message does. It is not refused, and nobody has to click again.
func TestOrderBeforeTheEngines(t *testing.T) {
	for _, meanwhile := range []string{"stays", "goes elsewhere", "clicks twice"} {
		t.Run(meanwhile, func(t *testing.T) {
			needs, listed, given := builds(t)
			s := sit(t, needs)
			s.menu("Functions")
			s.tap("  Build")
			s.press("a pond")
			s.tap("[ Give it to a worker ]")
			s.sees(looking)
			switch meanwhile {
			case "goes elsewhere":
				s.tap("[ Close ]")
				s.sees("A new conversation")
			case "clicks twice":
				s.pass(settles)
				s.tap("[ Give it to a worker ]")
				s.sees(looking)
			}
			close(listed)
			if c := <-given; c.EngineID != "one" || c.ModelID != "large" {
				t.Fatalf("it began with %+v", c)
			}
			s.sees("[ Back to the conversation ]")
			if len(given) > 0 {
				t.Fatal("it began twice")
			}
		})
	}
}

// Where no engine comes, that is said, and what was written stays.
func TestOrderWithoutAnyEngine(t *testing.T) {
	needs, listed, given := builds(t)
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	s.press("a pond")
	s.tap("[ Give it to a worker ]")
	s.sees(looking)
	listed <- errors.New("none")
	s.sees("No engine is ready for this yet.")
	s.sees("a pond")
	if len(given) > 0 {
		t.Fatal("it began")
	}
}

// What stood in the message box and became the order of a plan leaves the box when the plan
// begins, also when that was later.
func TestPlanBeforeTheEnginesTakesTheDraft(t *testing.T) {
	needs, listed, given := builds(t)
	s := sit(t, needs)
	s.press("a pond")
	s.menu("Functions")
	s.tap("  Plan")
	s.tap("[ Split it into tasks ]")
	s.sees(looking)
	close(listed)
	<-given
	s.sees("[ Back to the conversation ]")
	s.post(func(w *window) {
		if w.written() != "" {
			t.Errorf("the box has %q", w.written())
		}
	})
}

// An order that waits for the engines is not lost by leaving without a question.
func TestQuitAsksWithAnOrderThatWaits(t *testing.T) {
	needs, _, _ := builds(t)
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	s.press("a pond")
	s.tap("[ Give it to a worker ]")
	s.sees(looking)
	s.tap("[ Quit ]")
	s.sees("1 piece of work is still being done.")
}

// A worker of this window has no ID before its first event. The list of the workers can have
// it already: it is one piece of work, not two.
func TestQuitCountsANewWorkerOnce(t *testing.T) {
	for want, runs := range map[string][]Run{
		"1 piece of work is still being done.":   {{ID: "own", State: RunRunning}},
		"2 pieces of work are still being done.": {{ID: "own", State: RunRunning}, {ID: "other", State: RunRunning}},
	} {
		needs, listed, given := builds(t)
		close(listed)
		needs.Work.Runs = func() ([]Run, error) { return runs, nil }
		s := sit(t, needs)
		s.menu("Functions")
		s.tap("  Build")
		s.press("a pond")
		s.tap("[ Give it to a worker ]")
		<-given
		s.tap("[ Quit ]")
		s.sees(want)
	}
}

// A list of the engines that changes nothing on the open page takes no click from it.
func TestEnginesTakeNoClickFromAnotherPage(t *testing.T) {
	needs, _, _ := builds(t)
	frame(needs, 100, 30, func(w *window) {
		w.openFunctions()
		w.paint()
		before := w.moved
		w.takeEngines([]Engine{{ID: "late", Name: "Late"}}, Choice{EngineID: "late"})
		if w.moved != before {
			t.Error("the functions stand where they stood, and a click on them would be lost")
		}
		w.openBuild()
		w.paint()
		w.moved = before
		w.takeEngines([]Engine{{ID: "other", Name: "Other"}}, Choice{EngineID: "other"})
		if w.moved == before {
			t.Error("the page names another engine, and a click counts at once")
		}
	})
}

// Two different orders wait side by side, and both begin.
func TestTwoOrdersBeforeTheEngines(t *testing.T) {
	needs, listed, given := builds(t)
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Plan")
	s.press("a pond")
	s.tap("[ Split it into tasks ]")
	s.sees(looking)
	s.tap("[ Back ]")
	s.tap("  Build")
	s.press("a fence")
	s.tap("[ Give it to a worker ]")
	s.sees(looking)
	s.tap("[ Quit ]")
	s.sees("2 pieces of work are still being done.")
	s.tap("[ Stay ]")
	close(listed)
	<-given
	<-given
}

// Of the tasks in the list each click is an order of its own, and a second click on the same one is not.
func TestTasksBeforeTheEngines(t *testing.T) {
	needs, listed, _ := builds(t)
	tasks := make(chan string, 5)
	needs.Work.Tasks = func() ([]Task, error) { return []Task{{ID: "1", Title: "Dig"}, {ID: "2", Title: "Fill"}}, nil }
	needs.Work.Build = func(ctx context.Context, one Task, _ Choice) <-chan Event { tasks <- one.ID; return atWork(ctx) }
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	for _, name := range []string{"  Dig", "  Fill", "  Dig"} {
		s.tap(name)
		s.sees(looking)
	}
	close(listed)
	if a, b := <-tasks, <-tasks; a+b != "21" && a+b != "12" {
		t.Fatalf("begun: %s and %s", a, b)
	}
	s.sees("[ Back to the conversation ]")
	if len(tasks) > 0 {
		t.Fatal("one began twice")
	}
}
