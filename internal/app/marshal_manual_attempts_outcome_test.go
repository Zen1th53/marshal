package app

import (
	"os"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A build whose worker finished and whose hand-in was recorded before the
// process that owned the attempt was killed is closed as completed on the
// next start, not as interrupted, and its hand-in is left as it is.
func TestRecoveredBuildAttemptWithRecordedHandInIsCompleted(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	ctx := t.Context()
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a := marshal.ManualAttempt{RequestID: "killed-build", RunID: "run", TaskID: "a", Stage: "build",
		Phase: "collecting worker result", Started: now, Deadline: now.Add(time.Minute)}
	if err := s.Store.StartManualAttempt(ctx, s.ProjectID, a); err != nil {
		t.Fatal(err)
	}
	if err := s.recoverManualAttempts(ctx); err != nil {
		t.Fatal(err)
	}
	attempts, err := s.Store.ManualAttempts(ctx, s.ProjectID, "run")
	if err != nil || len(attempts) != 1 || attempts[0].Finished.IsZero() || attempts[0].Outcome != "completed" {
		t.Fatalf("attempt after restart: %+v, %v", attempts, err)
	}
	run, err := s.Snapshot(ctx, "run")
	if err != nil || run.Tasks[0].State != marshal.HandedIn {
		t.Fatalf("the recorded hand-in was disturbed: %+v, %v", run.Tasks, err)
	}
}

// The owner stopped a build and Marshal died before the stop had settled.
func TestRecoveredBuildAttemptKeepsTheOwnersStop(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	ctx := t.Context()
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.Worktrees, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a := marshal.ManualAttempt{RequestID: "stopped-build", RunID: "run", TaskID: "a", Stage: "build",
		Phase: "starting worker", Started: now, Deadline: now.Add(time.Minute)}
	if err := s.Store.StartManualAttempt(ctx, s.ProjectID, a); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SetManualAttemptOutcome(ctx, s.ProjectID, a.RequestID, marshal.ManualStopped); err != nil {
		t.Fatal(err)
	}
	if err := s.recoverManualAttempts(ctx); err != nil {
		t.Fatal(err)
	}
	attempts, err := s.Store.ManualAttempts(ctx, s.ProjectID, "run")
	if err != nil || len(attempts) != 1 || attempts[0].Finished.IsZero() || attempts[0].Outcome != marshal.ManualStopped {
		t.Fatalf("attempt after restart: %+v, %v", attempts, err)
	}
}
