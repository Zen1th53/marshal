//go:build !governed

package app

import (
	"strings"
	"testing"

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

// A secret in a reviewer's reason never reaches the stage reply.
func TestManualReviewReplyRedactsReasons(t *testing.T) {
	secret := "ghp_" + strings.Repeat("x", 36)
	got := manualReviewReply("order-1", marshal.VerdictReturn, marshal.HandedIn, []string{"leaks token=" + secret, "second\n  reason"})
	if strings.Contains(got, secret[:8]) || !strings.Contains(got, "[REDAC") || !strings.Contains(got, "second reason") {
		t.Fatalf("reply = %q", got)
	}
}
