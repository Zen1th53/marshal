package app

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/store"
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

func TestManualAttemptReusedRequestGetsNewID(t *testing.T) {
	ctx := WithManualAttemptRequest(t.Context(), "build-request")
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	r := &Runtime{store: st}
	deadline := time.Now().Add(time.Minute)
	_, first, finish, err := r.startManualAttempt(ctx, "run", "task", "build", deadline)
	if err != nil {
		t.Fatal(err)
	}
	_ = finish()
	if err := st.FinishManualAttempt(ctx, r.ProjectID(), first.RequestID, "failed", time.Now()); err != nil {
		t.Fatal(err)
	}
	_, second, finish, err := r.startManualAttempt(ctx, "run", "task", "build", deadline)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	if first.RequestID != "build-request" || second.RequestID == first.RequestID || r.manualAttempts.requestForRun("run") != second.RequestID {
		t.Fatalf("first request=%q, second request=%q", first.RequestID, second.RequestID)
	}
	rows, err := st.ManualAttempts(ctx, r.ProjectID(), "run")
	if err != nil || len(rows) != 2 || rows[0].RequestID != second.RequestID || rows[1].Outcome != "failed" {
		t.Fatalf("attempt history = %+v, %v", rows, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	_, _, _, err = r.startManualAttempt(ctx, "run", "task", "build", deadline)
	if err == nil || !strings.Contains(err.Error(), "could not record the start") || strings.Contains(err.Error(), "sql:") {
		t.Fatalf("expected a plain error when storage is unavailable, got %v", err)
	}
}

// A stop that lands while a helper process runs kills it. That is still only
// the owner's stop; a helper that failed by itself is not.
func TestOnlyManualCancellationIncludesAKilledHelper(t *testing.T) {
	killed := exec.Command("sh", "-c", "kill -9 $$").Run()
	failed := exec.Command("sh", "-c", "exit 3").Run()
	if killed == nil || failed == nil {
		t.Fatalf("fixtures: killed %v, failed %v", killed, failed)
	}
	wrap := func(err error) error {
		return fmt.Errorf("refresh: %w", errors.Join(err, context.Canceled))
	}
	if !onlyManualCancellation(wrap(killed)) {
		t.Errorf("a helper killed by the stop reads as a failure: %v", killed)
	}
	if onlyManualCancellation(wrap(failed)) {
		t.Errorf("a helper's own failure reads as the stop: %v", failed)
	}
}
