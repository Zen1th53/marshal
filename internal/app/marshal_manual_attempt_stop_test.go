package app

import (
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// The owner's stop still ends a manual attempt's follow-up on a hand-in after
// the attempt's deadline has passed: the follow-up is detached from the
// deadline, never from the stop.
func TestManualAttemptStopAfterDeadlineEndsFollowUp(t *testing.T) {
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	if _, err := Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	const request = "stop-after-deadline"
	attemptCtx, _, finish, err := r.startManualAttempt(WithManualAttemptRequest(ctx, request), "run-1", "task-1", "build", time.Now().Add(20*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	markManualHandInKept(attemptCtx)
	followUp := driver.DetachDeadline(attemptCtx)
	<-attemptCtx.Done()
	if err := followUp.Err(); err != nil {
		t.Fatalf("the deadline ended the follow-up: %v", err)
	}
	stopped, err := r.StopManualAttempt(ctx, "run-1", request)
	if err != nil || !stopped {
		t.Fatalf("stop after the deadline = %v, %v", stopped, err)
	}
	select {
	case <-followUp.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the owner's stop did not end the follow-up after the deadline")
	}
	if cause := finish(); !errors.Is(cause, errManualAttemptStopped) {
		t.Fatalf("attempt cause = %v, want stopped by owner", cause)
	}
}
