package app

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

// A terminal that joins in the very moment in which an idle host ends either
// keeps it or is told to open the project again. It is never let into a host
// that leaves.
func TestJoinRacesTheIdleExit(t *testing.T) {
	l := hostLifetimeOf(serveTestHostStartedByClient(t).ExecutionHost)
	for range 200 {
		l.mu.Lock()
		l.phase, l.seen = HostDraining, l.activity
		l.mu.Unlock()
		joined := make(chan error, 1)
		go func() {
			_, err := l.join("late")
			joined <- err
		}()
		left := l.leaveIdle(true)
		err := <-joined
		if left && !errors.Is(err, model.ErrUnavailable) {
			// It joined first and was then left alone.
			t.Fatalf("the host leaves with a client in it: %v", err)
		}
		if !left && err != nil {
			t.Fatalf("the host stays and refuses the client: %v", err)
		}
		l.leave("late")
	}
}
