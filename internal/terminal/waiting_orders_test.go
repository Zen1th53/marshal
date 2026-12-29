package terminal

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// What is ordered before the engines are known waits: every order, once, in its order, and
// without taking anything else from the user. See early_order_test.go for the simple cases.

// noted is a window as builds makes it, that tells every order in words. The first one that
// arrives takes a moment, as the making of a folder does.
func noted(t *testing.T) (needs Needs, listed chan error, orders chan string) {
	t.Helper()
	needs, listed, _ = builds(t)
	orders = make(chan string, 9)
	needs.Work.Tasks = func() ([]Task, error) {
		return []Task{{ID: "1", Title: "Dig"}, {ID: "2", Title: "Fill"}, {ID: "3", Title: "Plant"}}, nil
	}
	needs.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "r1", Task: Task{Title: "Water"}, State: RunStopped, Branch: "water"}}, nil
	}
	needs.Work.Build = func(ctx context.Context, one Task, c Choice) <-chan Event {
		if one.ID == "1" {
			time.Sleep(60 * time.Millisecond)
		}
		orders <- strings.TrimSpace("build " + one.Title + one.Do + " " + c.EngineID)
		return atWork(ctx)
	}
	needs.Work.Plan = func(ctx context.Context, text string, _ []File, c Choice) <-chan Event {
		time.Sleep(60 * time.Millisecond)
		orders <- "plan " + text + " " + c.EngineID
		return atWork(ctx)
	}
	needs.Work.GoOn = func(ctx context.Context, run string, c Choice) <-chan Event {
		orders <- "go on " + run + " " + c.EngineID
		return atWork(ctx)
	}
	needs.Work.Review = func(ctx context.Context, run string, c Choice) <-chan Event {
		orders <- "review " + run + " " + c.EngineID
		return atWork(ctx)
	}
	return needs, listed, orders
}

// gives checks that exactly these orders go out, in this order.
func gives(t *testing.T, orders chan string, want ...string) {
	t.Helper()
	var got []string
	wait := 3 * time.Second
	if len(want) == 0 {
		wait = 300 * time.Millisecond
	}
	for {
		select {
		case one := <-orders:
			got = append(got, one)
			if len(got) >= len(want) {
				wait = 150 * time.Millisecond // for one too many
			}
			continue
		case <-time.After(wait):
		}
		break
	}
	if !slices.Equal(got, want) {
		t.Fatalf("went out: %q, not %q", got, want)
	}
}

func (s *seat) ordersAPond() {
	s.t.Helper()
	s.menu("Functions")
	s.tap("  Build")
	s.press("a pond")
	s.tap("[ Give it to a worker ]")
	s.sees(looking)
}

// The page stays open while an order waits, so another one can be written on it.
func TestTwoOrdersFromOnePage(t *testing.T) {
	needs, listed, orders := noted(t)
	s := sit(t, needs)
	s.ordersAPond()
	s.press(" and a fence")
	s.sees("a pond and a fence")
	s.tap("[ Give it to a worker ]")
	s.sees(looking)
	close(listed)
	gives(t, orders, "build a pond one", "build a pond and a fence one")
}

// The page of a worker has several orders beside each other.
func TestTwoOrdersAboutOneWorker(t *testing.T) {
	needs, listed, orders := noted(t)
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  All workers", "  Water", "[ Let it go on from there ]")
	s.sees(looking)
	s.tap("[ Let fresh eyes look at it ]")
	s.sees(looking)
	close(listed)
	gives(t, orders, "go on r1 one", "review r1 one")
}

// Who comes back to the page and sees nothing of the order clicks again. It is the same order.
func TestSameTaskFromThePageOpenedAgain(t *testing.T) {
	needs, listed, orders := noted(t)
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build", "  Dig")
	s.sees(looking)
	s.tap("[ Back ]", "  Build", "  Fill")
	s.sees(looking)
	s.tap("  Dig")
	s.sees(looking)
	close(listed)
	gives(t, orders, "build Dig one", "build Fill one")
}

func TestOrdersGoOutInTheirOrder(t *testing.T) {
	needs, listed, orders := noted(t)
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	for _, name := range []string{"  Dig", "  Plant", "  Fill"} {
		s.tap(name)
		s.sees(looking)
	}
	close(listed)
	gives(t, orders, "build Dig one", "build Plant one", "build Fill one")
}

// The settings can name an engine for workers. Such an order does not overtake one that waits.
func TestNoOrderOvertakesOneThatWaits(t *testing.T) {
	needs, listed, orders := noted(t)
	needs.Work.Usual = func(what string) Choice {
		if what == "build" {
			return Choice{EngineID: "two"}
		}
		return Choice{}
	}
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Plan")
	s.press("a pond")
	s.tap("[ Split it into tasks ]")
	s.sees(looking)
	s.tap("[ Back ]", "  Build", "  Fill")
	s.sees(looking)
	close(listed)
	gives(t, orders, "plan a pond one", "build Fill two")
}

// The settings can tell the engine for workers later than the engines are listed.
func TestOrderWaitsForItsUsualEngine(t *testing.T) {
	needs, listed, orders := noted(t)
	told := make(chan struct{})
	needs.Work.Usual = func(string) Choice { <-told; return Choice{EngineID: "two"} }
	s := sit(t, needs)
	s.ordersAPond()
	close(listed)
	s.until("know the engines", func() bool { return s.within(func(w *window) bool { return len(w.engines) > 0 }) })
	time.Sleep(20 * time.Millisecond)
	close(told)
	gives(t, orders, "build a pond two")
}

// Who writes on another page when the engines come keeps that page and the words.
func TestOrderBeginsBesideAnotherPage(t *testing.T) {
	needs, listed, orders := noted(t)
	s := sit(t, needs)
	s.ordersAPond()
	s.tap("[ Back ]", "  Plan")
	s.press("half a thought")
	s.sees("half a thought")
	close(listed)
	gives(t, orders, "build a pond one")
	s.sees("Build: a pond has begun.")
	s.sees("half a thought")
	s.sees("[ Split it into tasks ]")
}

// Once it has begun nothing says that it waits.
func TestNoWaitingWordAfterTheBeginning(t *testing.T) {
	needs, listed, orders := noted(t)
	s := sit(t, needs)
	s.ordersAPond()
	close(listed)
	gives(t, orders, "build a pond one")
	s.sees("[ Back to the conversation ]")
	s.loses("still being looked for")
}

// An order belongs to the folder in which it was given.
func TestFolderStaysWhileAnOrderWaits(t *testing.T) {
	needs, listed, orders := noted(t)
	folders := make(chan string, 1)
	needs.Install.OpenFolder = func(_ context.Context, folder string) error { folders <- folder; return nil }
	s := sit(t, needs)
	s.ordersAPond()
	s.post(func(w *window) { w.goOnIn("elsewhere") })
	s.sees("Something is still at work here.")
	close(listed)
	gives(t, orders, "build a pond one")
	if len(folders) > 0 {
		t.Fatal("the folder was changed under it")
	}
}

// The engines can come in the moment of leaving.
func TestNothingBeginsOnLeaving(t *testing.T) {
	needs, listed, orders := noted(t)
	s := sit(t, needs)
	s.ordersAPond()
	s.post(func(w *window) {
		close(listed)
		for len(w.posts) == 0 {
			time.Sleep(time.Millisecond)
		}
		w.leaving = true
	})
	<-s.left
	gives(t, orders)
}

// While Marshal is being removed nothing begins. When that fails, the order is still there.
func TestOrderOutlivesAFailedRemoval(t *testing.T) {
	needs, listed, orders := noted(t)
	var removing atomic.Bool
	needs.Removing = removing.Load
	s := sit(t, needs)
	s.ordersAPond()
	removing.Store(true)
	close(listed)
	s.until("know the engines", func() bool { return s.within(func(w *window) bool { return len(w.engines) > 0 }) })
	gives(t, orders)
	removing.Store(false)
	s.post(func(*window) {})
	gives(t, orders, "build a pond one")
}

// Where no engine comes, what was written is on the screen again.
func TestWordsComeBackWithoutAnyEngine(t *testing.T) {
	needs, listed, orders := noted(t)
	s := sit(t, needs)
	s.ordersAPond()
	s.tap("[ Close ]")
	s.loses("a pond")
	listed <- errors.New("none")
	s.sees("No engine is ready for this yet.")
	s.sees("a pond")
	s.sees("[ Give it to a worker ]")
	gives(t, orders)
}

// With another page open that one stays, and the notice names what was not begun.
func TestWhatWasNotBegunIsNamed(t *testing.T) {
	needs, listed, orders := noted(t)
	s := sit(t, needs)
	s.ordersAPond()
	s.tap("[ Back ]", "  Plan")
	s.press("half a thought")
	s.sees("half a thought")
	listed <- errors.New("none")
	s.sees("Not begun: Build: a pond.")
	s.sees("half a thought")
	gives(t, orders)
}

// "Stop all work" means also the work that has not begun.
func TestStopAllStopsWhatWaits(t *testing.T) {
	needs, listed, orders := noted(t)
	s := sit(t, needs)
	s.ordersAPond()
	s.post(func(w *window) { w.stopAll(nil) })
	close(listed)
	gives(t, orders)
}

// To plan something and to split the tasks differently are two orders, also in the same words.
func TestPlanAndSplitDifferentlyAreTwoOrders(t *testing.T) {
	needs, listed, orders := noted(t)
	needs.Work.Replan = func(ctx context.Context, text string, c Choice) <-chan Event {
		orders <- "split " + text + " " + c.EngineID
		return atWork(ctx)
	}
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Plan")
	s.press("a pond")
	s.tap("[ Split it into tasks ]")
	s.sees(looking)
	s.tap("[ Back ]", "  Build", "[ Split it differently ]")
	s.press("a pond")
	s.tap("[ Split it anew ]")
	s.sees(looking)
	close(listed)
	gives(t, orders, "plan a pond one", "split a pond one")
}

// lined is a window with three orders under way, of which the first has not gone out yet.
func lined(t *testing.T) (s *seat, orders chan string, release func()) {
	t.Helper()
	needs, listed, orders := noted(t)
	begun, free := make(chan struct{}), make(chan struct{})
	needs.Work.Build = func(ctx context.Context, one Task, _ Choice) <-chan Event {
		if one.ID == "1" {
			close(begun)
			<-free
		}
		orders <- one.Title
		return atWork(ctx)
	}
	s = sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	for _, name := range []string{"  Dig", "  Fill", "  Plant"} {
		s.tap(name)
		s.sees(looking)
	}
	close(listed)
	<-begun
	s.sees("[ Stop this work ]")
	return s, orders, func() { close(free) }
}

// An order that is stopped while another one goes out before it does not go out, and lets
// no later one overtake.
func TestStoppedOrderDoesNotGoOut(t *testing.T) {
	s, orders, release := lined(t)
	s.post(func(w *window) { w.stop(w.jobs[1]) })
	gives(t, orders)
	release()
	gives(t, orders, "Dig", "Plant")
}

func TestOrdersInLineEndWithTheWindow(t *testing.T) {
	s, orders, release := lined(t)
	s.post(func(w *window) { w.leaving = true })
	gives(t, orders)
	release()
	<-s.left
	gives(t, orders, "Dig")
}

// Who writes a message when no engine comes goes on writing it.
func TestNoEngineLeavesTheMessageBox(t *testing.T) {
	needs, listed, orders := noted(t)
	s := sit(t, needs)
	s.ordersAPond()
	s.tap("[ Close ]")
	s.press("hello")
	s.sees("hello")
	listed <- errors.New("none")
	s.sees("Not begun: Build: a pond.")
	s.press(" there")
	s.sees("hello there")
	s.until("keep the message", func() bool { return s.within(func(w *window) bool { return w.written() == "hello there" }) })
	gives(t, orders)
}
