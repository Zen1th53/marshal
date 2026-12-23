package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A build that met its time limit is saved with its reason too, so a Marshal
// that starts later says the limit and how to go on.
func TestTimedOutBuildSavesItsLimit(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	ctx := t.Context()
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	r := &Runtime{store: s.Store}
	started := time.Now()
	a := marshal.ManualAttempt{RequestID: "timed-out-build", RunID: "run", TaskID: "a", Stage: "build",
		Phase: marshal.ManualStarting, Started: started, Deadline: started.Add(45 * time.Minute)}
	if err := s.Store.StartManualAttempt(ctx, r.ProjectID(), a); err != nil {
		t.Fatal(err)
	}
	err := r.finishManualAttempt(ctx, s, a, context.DeadlineExceeded, context.DeadlineExceeded, "")
	var limit *ManualBuildTimeoutError
	if !errors.As(err, &limit) || limit.TaskID != "a" || limit.Limit != 45*time.Minute {
		t.Fatalf("the build ended with %v", err)
	}
	ends, err := s.Store.ManualBuildEnds(ctx, r.ProjectID(), "run")
	if err != nil {
		t.Fatal(err)
	}
	if got := ends[a.RequestID]; !strings.Contains(got, "a reached its build limit of 45m") || !strings.Contains(got, "/marshal build a") || !strings.Contains(got, "manual-build-minutes") {
		t.Fatalf("saved reason %q", got)
	}
}
