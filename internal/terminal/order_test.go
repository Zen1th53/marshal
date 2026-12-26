package terminal

import (
	"context"
	"testing"
	"time"
)

// The page is filled and the test clicks before the window paints again.
func TestClickBeforeThePainting(t *testing.T) {
	_, needs := joined()
	fill := make(chan struct{})
	needs.Work = Work{
		Functions: func(context.Context) []Function {
			<-fill
			return []Function{{ID: "build", Name: "Build", Ready: true}}
		},
		Runs: func() ([]Run, error) { return []Run{{ID: "r1", Task: Task{Title: "Water"}, State: RunFinished}}, nil },
	}
	s := sit(t, needs)
	s.menu("Functions")
	s.sees("  All workers")
	s.pass(time.Second)
	w := s.head.window.Load()
	go w.post(func() { // while the window does this, the filling and then the click line up
		close(fill)
		for len(w.posts) < 2 {
			time.Sleep(time.Millisecond)
		}
	})
	for len(w.posts) < 1 && !closed(fill) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // the filling comes first
	s.click("  All workers")
	s.sees("  Water")
}

func closed(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
