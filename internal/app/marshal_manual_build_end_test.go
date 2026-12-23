package app

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The reason of a failed build is saved for a Marshal that starts later, and a
// secret in it does not reach the disk.
func TestFailedBuildSavesItsReasonWithoutSecrets(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	ctx := t.Context()
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	r := &Runtime{store: s.Store}
	now := time.Now()
	a := marshal.ManualAttempt{RequestID: "failed-build", RunID: "run", TaskID: "a", Stage: "build",
		Phase: marshal.ManualStarting, Started: now, Deadline: now.Add(time.Minute)}
	if err := s.Store.StartManualAttempt(ctx, r.ProjectID(), a); err != nil {
		t.Fatal(err)
	}
	const secret = "ghp_SyntheticSyntheticSynthetic123456789"
	failure := &ManualBuildFailure{TaskID: "a", Reason: "synthetic check failed with " + secret + "\nThe hand-in was not kept"}
	if err := r.finishManualAttempt(ctx, s, a, nil, failure, ""); err == nil {
		t.Fatal("the failure was lost")
	}
	ends, err := s.Store.ManualBuildEnds(ctx, r.ProjectID(), "run")
	if err != nil {
		t.Fatal(err)
	}
	if got := ends[a.RequestID]; !strings.HasPrefix(got, "a build failed: synthetic check failed") || strings.Contains(got, "ghp_") || strings.Contains(got, "hand-in") {
		t.Fatalf("saved reason %q", got)
	}
}
