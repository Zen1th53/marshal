package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/verification"
)

// A final check whose command does not exist is recorded as not run with its
// reason and holds the result only where the edition requires it; one that
// failed always does, also beside one that could not run.
func TestFinalCheckThatCouldNotRunIsNotAFailure(t *testing.T) {
	s, repo := marshalFixture(t, 1)
	head := marshalGit(t, repo, "rev-parse", "HEAD")
	marshalGit(t, repo, "worktree", "add", "--detach", filepath.Join(s.Worktrees, "TASK-plan-integration"), head)
	run := marshal.Run{BaseCommit: head, GoalBinding: "goal", PlanID: "plan", PlanVersion: 1, Tasks: []marshal.Task{{PlanTaskID: "task", Branch: statepath.RefName + "/plan/task",
		Checks: []marshal.Check{{Command: "no-such-tool-xyz"}}}}}
	session, binding, err := s.verifyByChecks(t.Context(), run, head)
	if err != nil {
		t.Fatal(err)
	}
	if got := session.RequiredChecks["task#0"]; got != verification.StatusCouldNotRun || len(sessionChecksNotRun(session)) != 1 {
		t.Fatalf("recorded %s, %v", got, session.NotRunReasons)
	}
	if held := verification.Evaluate(session, binding, time.Now().UTC()) != verification.VerifiedComplete; held != marshal.NotRunCheckBlocks {
		t.Errorf("held = %v", held)
	}
	run.Tasks[0].Checks = append(run.Tasks[0].Checks, marshal.Check{Command: "false"})
	if session, binding, err = s.verifyByChecks(t.Context(), run, head); err != nil {
		t.Fatal(err)
	}
	if got := verification.Evaluate(session, binding, time.Now().UTC()); got != verification.VerificationFailed {
		t.Errorf("a failed check beside it: %s", got)
	}
}
