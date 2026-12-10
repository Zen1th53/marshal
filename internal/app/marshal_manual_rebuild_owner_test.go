//go:build !governed

package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The owner's own rebuild order is not a rework-limit return: it never
// reassigns or escalates, however many times it is given.
func TestManualOwnerRebuildNeverReassignsOrEscalates(t *testing.T) {
	calls := manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		manualReviewStubVerdict(t, calls, "return", "advice number "+string(rune('0'+i)))
		if _, err := manualStageAt(t, ctx, r, service, result.RunID, "review", result.TaskID); err != nil {
			t.Fatalf("review %d: %v", i, err)
		}
		if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
			t.Fatalf("rebuild %d: %v", i, err)
		}
		run, err := service.Snapshot(ctx, result.RunID)
		if err != nil || run.Tasks[0].State != marshal.HandedIn || run.Pause != nil || run.Tasks[0].ReturnsByAgent[run.Tasks[0].Worker] != i {
			t.Fatalf("after rebuild %d: state %s pause %v returns %v, %v", i, run.Tasks[0].State, run.Pause, run.Tasks[0].ReturnsByAgent, err)
		}
		decisions, err := service.Store.MarshalDecisions(ctx, result.RunID)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range decisions {
			if e.Type == events.EventTypeMarshalTaskReassigned || e.Type == events.EventTypeMarshalEscalated {
				t.Fatalf("rebuild %d recorded %s", i, e.Type)
			}
		}
	}
}

// Another worker's earlier return on the task (after a failover) does not
// make the owner's rebuild an escalation.
func TestManualOwnerRebuildWithTwoWorkersInReturns(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	run, rev, err := service.load(ctx, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	run.Tasks[0].ReturnsByAgent = map[string]int{"other-worker": 1}
	run.Tasks[0].ReviewDisagreement = &marshal.ReviewDisagreement{
		Attempt: 1 + run.Tasks[0].EvidenceAttemptBase + taskReturns(run.Tasks[0]),
		Count:   2,
	}
	if err := service.saveMarshalState(ctx, result.RunID, run, rev, nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	got, err := service.Snapshot(ctx, result.RunID)
	if err != nil || got.Tasks[0].State != marshal.HandedIn || got.Pause != nil || got.Tasks[0].ReturnsByAgent["other-worker"] != 1 || len(got.Tasks[0].ReturnsByAgent) != 2 {
		t.Fatalf("after rebuild: state %s pause %v returns %v, %v", got.Tasks[0].State, got.Pause, got.Tasks[0].ReturnsByAgent, err)
	}
}

func TestManualRefusedRebuildPreservesMergeableHandIn(t *testing.T) {
	for _, refusal := range []string{"no driver", "provider unavailable", "budget", "Git identity"} {
		t.Run(refusal, func(t *testing.T) {
			manualReviewStub(t)
			budget := marshal.Budget{}
			if refusal == "budget" {
				// The plan ceiling remains cumulative across builds.
				budget.WallTime.Plan = 60
			}
			ctx, r, service, result := manualOrderFixture(t, func() bool { return true }, budget)
			if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
				t.Fatal(err)
			}
			before, err := service.Snapshot(ctx, result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			var want string
			switch refusal {
			case "no driver":
				delete(service.Drivers, before.Tasks[0].Worker)
				want = "no driver"
			case "provider unavailable":
				worker := before.Tasks[0].Worker
				providerHealth.Mark(worker, "provider disabled for this test", service.clock().Add(time.Hour))
				t.Cleanup(func() { providerHealth.Clear(worker) })
				want = "provider disabled for this test"
			case "budget":
				charge := zeroMarshalCharge()
				charge.WallTime = time.Minute
				if err := service.recordMarshalCharge(ctx, result.RunID, result.TaskID, "collect", charge); err != nil {
					t.Fatal(err)
				}
				want = "plan wall time ceiling reached"
			case "Git identity":
				clearGitIdentity(t, r.ProjectRoot())
				want = "Git has no user.name and user.email"
			}
			_, err = manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID)
			if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "earlier hand-in is intact") || !strings.Contains(err.Error(), "/marshal merge "+result.TaskID) {
				t.Fatalf("rebuild refusal = %v", err)
			}
			after, err := service.Snapshot(ctx, result.RunID)
			if err != nil || after.Tasks[0].State != marshal.HandedIn || after.Tasks[0].ResultCommit != before.Tasks[0].ResultCommit ||
				taskReturns(after.Tasks[0]) != 0 || after.Pause != nil || after.Operation != nil {
				t.Fatalf("rebuild changed the hand-in: %+v, %v", after, err)
			}
			if got := manualReturnEvents(t, ctx, service, result.RunID); len(got) != 0 {
				t.Fatalf("refused rebuild recorded a return: %v", got)
			}
			if refusal == "Git identity" {
				marshalGit(t, r.ProjectRoot(), "config", "user.name", "Owner")
				marshalGit(t, r.ProjectRoot(), "config", "user.email", "owner@example.invalid")
			}
			if reply, err := manualStageAt(t, ctx, r, service, result.RunID, "merge", result.TaskID); err != nil || !strings.Contains(reply, "is merged and delivered") {
				t.Fatalf("merge of earlier hand-in = %q, %v", reply, err)
			}
		})
	}
}

func TestManualRebuildExplainsFailureAfterReturn(t *testing.T) {
	ctx, r, service := manualTasksFixture(t)
	for _, step := range []struct{ name, task string }{{"build.skip-tests", "a"}, {"build.skip-tests", "b"}, {"merge", "a"}} {
		if _, err := manualStageAt(t, ctx, r, service, "two", step.name, step.task); err != nil {
			t.Fatalf("%s %s: %v", step.name, step.task, err)
		}
	}
	service.ProjectContext = func(context.Context, string, string) (string, error) {
		return "", errors.New("could not read project context")
	}
	_, err := manualStageAt(t, ctx, r, service, "two", "build.skip-tests", "b")
	if err == nil || !strings.Contains(err.Error(), "could not read project context") ||
		!strings.Contains(err.Error(), "earlier hand-in commit is intact") || !strings.Contains(err.Error(), "/marshal build b") {
		t.Fatalf("late refusal = %v", err)
	}
	run, err := service.Snapshot(ctx, "two")
	if err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[taskIndex(run, "b")]
	if saved := marshalGit(t, service.Repository, "rev-parse", returnedTaskRef("two", task)); saved != task.ResultCommit {
		t.Fatalf("preserved commit = %s, want %s", saved, task.ResultCommit)
	}
	service.ProjectContext = nil
	if reply, err := manualStageAt(t, ctx, r, service, "two", "build", "b"); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("retry after late refusal = %q, %v", reply, err)
	}
}

// A secret in a reviewer's reason never reaches the stage reply.
func TestManualReviewReplyRedactsReasons(t *testing.T) {
	secret := "ghp_" + strings.Repeat("x", 36)
	got := manualReviewReply("order-1", marshal.VerdictReturn, marshal.HandedIn, []string{"leaks token=" + secret, "second\n  reason"})
	if strings.Contains(got, secret[:8]) || !strings.Contains(got, "[REDAC") || !strings.Contains(got, "second reason") {
		t.Fatalf("reply = %q", got)
	}
}
