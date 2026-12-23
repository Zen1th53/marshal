//go:build !governed

package app

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// slowFirstReviewer does not answer the first time until its turn is ended;
// after that it reviews as the fake does.
type slowFirstReviewer struct {
	marshalFakeModel
	reviewing chan string
	ended     chan error
}

func (m slowFirstReviewer) Review(ctx context.Context, task marshal.Task, h marshal.HandIn, control marshal.Control) (marshal.Review, error) {
	select {
	case m.reviewing <- task.PlanTaskID:
		<-ctx.Done()
		m.ended <- ctx.Err()
		return marshal.Review{}, ctx.Err()
	default:
		return m.marshalFakeModel.Review(ctx, task, h, control)
	}
}

// The owner's Stop ends a review that runs in Auto. The hand-in is kept, the
// run waits as after any Stop, and Continue has the work reviewed again.
func TestStopEndsARunningReview(t *testing.T) {
	r := newStopContinueRun(t, 0)
	m := slowFirstReviewer{r.s.Model.(marshalFakeModel), make(chan string, 1), make(chan error, 1)}
	r.s.Model = m
	r.start()
	r.wait("no review began", func() bool { return len(m.reviewing) == 1 })
	r.hold(true)
	envelope := CommandEnvelope{ProjectID: r.runtime.ProjectIdentity(), SessionID: r.id, IdempotencyKey: "stop-command"}
	stopped := make(chan error, 1)
	go func() {
		_, err := r.s.CommandRun(r.ctx, envelope, RunCommandInput{Operation: "stop"})
		stopped <- err
	}()
	r.wait("Stop was not saved", func() bool {
		run, _, err := r.s.readRun(r.ctx, r.id)
		return err == nil && run.CommandFence == "stop"
	})
	names := r.s.StopReviews(r.id)
	select {
	case <-m.ended:
	case <-time.After(10 * time.Second):
		t.Fatalf("the reviewer still runs; Stop named %v", names)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	task := m.reviewingTask(t, names)
	// The run's collector carries the stop out and ends by itself.
	select {
	case <-r.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the run did not stop")
	}
	run, _, err := r.s.load(r.ctx, r.id)
	if err != nil || run.CommandFence != "stop" || run.Pause != nil && run.Pause.Code != marshal.CodeOperatorIntervention {
		t.Fatalf("the stopped run is %s, fence %q, pause %+v: %v", run.State, run.CommandFence, run.Pause, err)
	}
	if got := r.task(task); got.State != marshal.HandedIn || len(got.ReturnsByAgent) != 0 {
		t.Fatalf("the hand-in of %s is %s, returns %v", task, got.State, got.ReturnsByAgent)
	}
	r.resumeParts()
	r.carryOn()
	r.finish()
}

func (m slowFirstReviewer) reviewingTask(t *testing.T, names []string) string {
	t.Helper()
	// Taken out only now: until here no second review may block.
	task := <-m.reviewing
	m.reviewing <- task
	for _, name := range names {
		if name == task {
			return task
		}
	}
	t.Fatalf("Stop names %v; the review of %s ran", names, task)
	return ""
}
