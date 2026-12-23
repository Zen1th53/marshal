//go:build !governed

package app

import (
	"slices"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Stop ends every review that runs, keeps both hand-ins, and Continue finishes
// the run.
func TestStopEndsTwoReviewsAtOnce(t *testing.T) {
	r := newStopContinueRun(t, 0)
	m := slowFirstReviewer{r.s.Model.(marshalFakeModel), make(chan string, 2), make(chan error, 2)}
	r.s.Model = m
	r.start()
	r.wait("no two reviews at once", func() bool { return len(m.reviewing) == 2 })
	r.hold(true)
	stopped := make(chan error, 1)
	go func() {
		_, err := r.s.CommandRun(r.ctx, CommandEnvelope{ProjectID: r.runtime.ProjectIdentity(), SessionID: r.id, IdempotencyKey: "stop-two"}, RunCommandInput{Operation: "stop"})
		stopped <- err
	}()
	r.wait("Stop was not saved", func() bool {
		run, _, err := r.s.readRun(r.ctx, r.id)
		return err == nil && run.CommandFence == "stop"
	})
	if names := r.s.StopReviews(r.id); !slices.Equal(names, []string{"convert", "tests"}) {
		t.Fatalf("Stop names %q", names)
	}
	for range 2 {
		select {
		case <-m.ended:
		case <-time.After(10 * time.Second):
			t.Fatal("a reviewer still runs")
		}
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the run did not stop")
	}
	for _, task := range []string{"convert", "tests"} {
		if got := r.task(task); got.State != marshal.HandedIn || len(got.ReturnsByAgent) != 0 {
			t.Fatalf("the hand-in of %s is %s, returns %v", task, got.State, got.ReturnsByAgent)
		}
	}
	r.resumeParts()
	r.carryOn()
	r.finish()
}
