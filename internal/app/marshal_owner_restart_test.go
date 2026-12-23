package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// A worker that crashes when its task has used its automatic attempts leaves
// the owner the card for one more. The owner's own restart needs none of them.
func TestOwnerRestartAtTheRetryLimit(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	run, rev, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	run.Settings.WorkMode = marshal.WorkModeAuto
	run.State = marshal.Dispatching
	run.Tasks[0].State = marshal.Dispatched
	run.Tasks[0].AutomaticFreshRetries = 2
	if err = s.save(ctx, "run", run, rev); err != nil {
		t.Fatal(err)
	}
	digest := TaskCommandDigest(run.Tasks[0])
	fixture := *s
	s.runtime = requiredProcess05TestRuntime(t, &fixture)
	if isExtremeBuild {
		if _, err = s.AllowOwnerRestart(ctx, "run", "a", digest); err == nil {
			t.Fatal("a restart was allowed without the owner")
		}
	}
	owner := requiredTestOwnerContext(t, s.runtime, ctx)
	undo, err := s.AllowOwnerRestart(owner, "run", "a", digest)
	if err != nil {
		t.Fatal(err)
	}
	if run, _, err = s.load(ctx, "run"); err != nil || run.Tasks[0].OwnerRetryCredit != isExtremeBuild {
		t.Fatalf("the owner's order was not recorded: %+v %v", run.Tasks[0], err)
	}
	if err = undo(); err != nil {
		t.Fatal(err)
	}
	if run, rev, err = s.load(ctx, "run"); err != nil || run.Tasks[0].OwnerRetryCredit {
		t.Fatalf("the order was not taken back: %+v %v", run.Tasks[0], err)
	}
	attempt := slotAttempt(run.Tasks[0])
	if retried, err := s.retryInterruptedTask(ctx, "run", run, rev, 0, attempt, model.WorkerCrash); retried || err != nil {
		t.Fatalf("started again beyond the limit: %v %v", retried, err)
	}
	if err = s.pauseInterruptedAtLimit(ctx, "run", run, rev, 0, attempt, model.WorkerCrash); err == nil {
		t.Fatal("the run did not wait for the owner")
	}
	if run, _, err = s.load(ctx, "run"); err != nil || run.State != marshal.AwaitingUser || run.Pause == nil || run.Pause.Code != marshal.CodeRetriesUsed {
		t.Fatalf("want the card for one fresh attempt: %+v %v", run.Pause, err)
	}
	if !isExtremeBuild {
		return
	}
	run.State, run.Pause = marshal.Dispatching, nil
	_, rev, _ = s.load(ctx, "run")
	if err = s.save(ctx, "run", run, rev); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AllowOwnerRestart(owner, "run", "a", ""); err != nil {
		t.Fatal(err)
	}
	if run, rev, err = s.load(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	if retried, err := s.retryInterruptedTask(ctx, "run", run, rev, 0, attempt, model.WorkerCrash); !retried || err != nil {
		t.Fatalf("the owner's restart started nothing: %v %v", retried, err)
	}
}
