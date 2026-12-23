//go:build !governed

package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

// limitedBuild is a Manual build that met its provider's limit, which is back
// in three hours, and the question it left.
func limitedBuild(t *testing.T) (context.Context, *Runtime, *MarshalService, ManualOrderResult, marshal.LimitAsk) {
	t.Helper()
	ctx, r, service, result, _ := ownerWorkerProject(t)
	service.Drivers["codex"] = manualTestWorker{driver.Governed{Provider: "codex",
		Run: func(context.Context, driver.Request) ([]marshal.CommandRecord, error) {
			return nil, errors.New("You've hit your usage limit. Resets in 3h")
		}}}
	_, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID)
	if _, stopped := errors.AsType[*LimitAskError](err); !stopped {
		t.Fatalf("build = %v; want the question about the limit", err)
	}
	ask := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID).OpenLimitAsk()
	if ask == nil || ask.ResetAt.IsZero() {
		t.Fatalf("the question is %+v", ask)
	}
	return ctx, r, service, result, *ask
}

// A step whose owner chose to wait is released once, after the reset, also by
// a service that was started after the answer.
func TestLimitWaitEndsOnceAfterTheReset(t *testing.T) {
	ctx, r, service, result, ask := limitedBuild(t)
	if _, err := r.EndLimitWait(ctx, service, result.RunID, result.TaskID, ask.ID); !errors.Is(err, ErrLimitAskChanged) {
		t.Fatalf("a question without an answer was released: %v", err)
	}
	if _, err := r.AnswerLimitAsk(ctx, service, result.RunID, result.TaskID, ask.ID, marshal.LimitWait); err != nil {
		t.Fatal(err)
	}
	for _, answer := range []string{marshal.LimitMove, marshal.LimitStop, marshal.LimitWait} {
		if _, err := r.AnswerLimitAsk(ctx, service, result.RunID, result.TaskID, ask.ID, answer); !errors.Is(err, ErrLimitAskChanged) {
			t.Errorf("a second answer %q was taken: %v", answer, err)
		}
	}

	later := r.Marshal()
	later.now = func() time.Time { return ask.ResetAt.Add(-time.Second) }
	if _, err := r.EndLimitWait(ctx, later, result.RunID, result.TaskID, ask.ID); !errors.Is(err, ErrLimitAskChanged) {
		t.Fatalf("released before the reset: %v", err)
	}
	later.now = func() time.Time { return ask.ResetAt.Add(time.Second) }
	if _, err := r.EndLimitWait(ctx, later, result.RunID, result.TaskID, ask.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.EndLimitWait(ctx, later, result.RunID, result.TaskID, ask.ID); !errors.Is(err, ErrLimitAskChanged) {
		t.Fatalf("released twice: %v", err)
	}
	if task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID); task.LimitAsk != nil || task.Worker != "codex" {
		t.Errorf("after the wait: worker %s, question %+v", task.Worker, task.LimitAsk)
	}
}

// Stop closes the question, and nothing moves.
func TestLimitStopClosesTheQuestion(t *testing.T) {
	ctx, r, service, result, ask := limitedBuild(t)
	if _, err := r.AnswerLimitAsk(ctx, service, result.RunID, result.TaskID, "limit-ask-another", marshal.LimitStop); !errors.Is(err, ErrLimitAskChanged) {
		t.Fatalf("an answer to another question was taken: %v", err)
	}
	if _, err := r.AnswerLimitAsk(ctx, service, result.RunID, result.TaskID, ask.ID, marshal.LimitStop); err != nil {
		t.Fatal(err)
	}
	if task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID); task.LimitAsk != nil || task.Worker != "codex" || task.State != marshal.Queued {
		t.Errorf("after Stop: %s on %s, question %+v", task.State, task.Worker, task.LimitAsk)
	}
	if _, err := r.AnswerLimitAsk(ctx, service, result.RunID, result.TaskID, ask.ID, marshal.LimitMove); !errors.Is(err, ErrLimitAskChanged) {
		t.Errorf("a closed question was answered: %v", err)
	}
}

// A review whose provider has no limit left asks as well, and the hand-in stays
// as it was.
func TestManualReviewAtTheLimitAsks(t *testing.T) {
	ctx, r, service, result, _ := ownerWorkerProject(t)
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	built := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID)
	const reviewer = "claude"
	now := time.Now()
	providerHealth.Mark(reviewer, "You've hit your usage limit. Resets in 3h", now.Add(3*time.Hour))
	reply, err := manualStageAt(t, WithManualReviewProvider(ctx, reviewer), r, service, result.RunID, "review", result.TaskID)
	if err != nil || !strings.HasPrefix(reply, result.TaskID+" ") || !strings.Contains(reply, "at its limit") {
		t.Fatalf("review = %q, %v; want the limit", reply, err)
	}
	task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID)
	ask := task.OpenLimitAsk()
	if ask == nil || ask.Stage != "review" || ask.From != reviewer || ask.Commit != built.ResultCommit || task.State != marshal.HandedIn {
		t.Fatalf("task %s with question %+v", task.State, ask)
	}
	if ask.To == "" || ask.To == reviewer {
		t.Fatalf("it can move to %q", ask.To)
	}
	answered, err := r.AnswerLimitAsk(ctx, service, result.RunID, result.TaskID, ask.ID, marshal.LimitMove)
	if err != nil || answered.To != ask.To {
		t.Fatalf("moved to %+v, %v", answered, err)
	}
	if after := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID); after.Worker != built.Worker || after.State != marshal.HandedIn {
		t.Errorf("the answer moved the task: %s on %s", after.State, after.Worker)
	}
}

// A step that starts by itself after its reset looks at the owner's Stop once
// its attempt is recorded. After a Stop no worker starts.
func TestWaitedBuildSeesTheStopBeforeItsWorker(t *testing.T) {
	ctx, r, service, result, _ := ownerWorkerProject(t)
	started := false
	service.Drivers["codex"] = manualTestWorker{driver.Governed{Provider: "codex",
		Run: func(context.Context, driver.Request) ([]marshal.CommandRecord, error) {
			started = true
			return nil, nil
		}}}
	looked := 0
	reply, err := manualStageAt(t, WithStopCheck(ctx, func() bool { looked++; return true }), r, service, result.RunID, "build", result.TaskID)
	if !IsManualAttemptStopped(err) || looked == 0 || started {
		t.Fatalf("build = %q, %v; looked %d times, worker started: %v", reply, err, looked, started)
	}
	if task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID); task.State != marshal.Queued {
		t.Errorf("the task is %s", task.State)
	}
}

// The question of a final check belongs to the run: a check that got past the
// limit closes it, and an answer to it after that changes nothing.
func TestFinalCheckClosesItsQuestion(t *testing.T) {
	ctx, r, service, result, _ := ownerWorkerProject(t)
	ask := func() marshal.LimitAsk {
		t.Helper()
		stopped := &LimitAskError{Ask: marshal.LimitAsk{Stage: "check", From: "codex", To: "claude"}}
		if err := service.settleLimitAsk(ctx, result.RunID, "", "check", stopped); !errors.Is(err, stopped) {
			t.Fatalf("the stop became %v", err)
		}
		run, err := service.Snapshot(ctx, result.RunID)
		if err != nil || run.LimitAsk == nil || run.LimitAsk.ID == "" {
			t.Fatalf("the question is %+v, %v", run.LimitAsk, err)
		}
		return *run.LimitAsk
	}
	closed := func(when string, id string) {
		t.Helper()
		if run, err := service.Snapshot(ctx, result.RunID); err != nil || run.LimitAsk != nil {
			t.Fatalf("%s: the question is %+v, %v", when, run.LimitAsk, err)
		}
		if _, err := r.AnswerLimitAsk(ctx, service, result.RunID, "", id, marshal.LimitMove); !errors.Is(err, ErrLimitAskChanged) {
			t.Fatalf("%s: a late answer: %v", when, err)
		}
	}
	first := ask()
	if _, err := r.AnswerLimitAsk(ctx, service, result.RunID, "", first.ID, marshal.LimitStop); err != nil {
		t.Fatal(err)
	}
	closed("stopped", first.ID)
	second := ask()
	if second.ID == first.ID {
		t.Fatal("two questions have one name")
	}
	if err := service.settleLimitAsk(ctx, result.RunID, "", "check", nil); err != nil {
		t.Fatal(err)
	}
	closed("checked", second.ID)
}

// The step that starts by itself after a reset carries an authority for that
// step alone: it is not the owner's, and no other step or task takes it.
func TestWaitedStepIsNotTheOwner(t *testing.T) {
	ctx, r, service, result, launches := ownerWorkerProject(t)
	// The order was never built, so its draft is approved on the way, too.
	stopped := &LimitAskError{Ask: marshal.LimitAsk{From: "codex", ResetAt: time.Now().Add(-time.Hour)}, Task: result.TaskID}
	wait := func(stage string) context.Context {
		t.Helper()
		if err := service.settleLimitAsk(ctx, result.RunID, result.TaskID, stage, stopped); !errors.Is(err, stopped) {
			t.Fatal(err)
		}
		ask := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID).OpenLimitAsk()
		if ask == nil {
			t.Fatal("there is no question")
		}
		if _, err := r.AnswerLimitAsk(ctx, service, result.RunID, result.TaskID, ask.ID, marshal.LimitWait); err != nil {
			t.Fatal(err)
		}
		own, err := r.EndLimitWait(t.Context(), service, result.RunID, result.TaskID, ask.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, owner := auth.LocalFromContext(own); owner || own.Value(localControlKey{}) != nil {
			t.Fatal("the step starts with the owner's identity")
		}
		return own
	}
	own := wait("build")
	if _, err := r.requireManualPlanningOwner(own); !errors.Is(err, model.ErrUnauthorized) {
		t.Errorf("an order of the owner was taken: %v", err)
	}
	for _, stage := range []string{"merge", "close", "drop", "accept-unreviewed", "review"} {
		if _, err := manualStageAt(t, own, r, service, result.RunID, stage, result.TaskID); !errors.Is(err, model.ErrUnauthorized) {
			t.Errorf("%s = %v", stage, err)
		}
	}
	if _, err := manualStageAt(t, own, r, service, result.RunID, "build", "another"); !errors.Is(err, model.ErrUnauthorized) {
		t.Errorf("another task = %v", err)
	}
	if reply, err := manualStageAt(t, own, r, service, result.RunID, "build", result.TaskID); err != nil || launches.by["codex"] != 1 {
		t.Fatalf("the build = %q, %v, %d launches", reply, err, launches.by["codex"])
	}
	if reply, err := manualStageAt(t, wait("review"), r, service, result.RunID, "review", result.TaskID); err != nil {
		t.Fatalf("the review = %q, %v", reply, err)
	}
}

func TestUnreadableResetAsksAgain(t *testing.T) {
	ctx, r, s, result, ask := limitedBuild(t)
	run, task := result.RunID, result.TaskID
	if _, err := r.AnswerLimitAsk(ctx, s, run, task, ask.ID, marshal.LimitWait); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return ask.ResetAt.Add(time.Minute) }
	step, err := r.EndLimitWait(ctx, s, run, task, ask.ID)
	if err != nil {
		t.Fatal(err)
	}
	hold := &DispatchAdmissionError{Admission: DispatchAdmission{Code: AdmissionQuotaUnknown, Provider: "codex"}}
	err = s.settleLimitAsk(step, run, task, "build", hold)
	next := ownerWorkerTask(t, ctx, s, run, task).OpenLimitAsk()
	if next == nil || next.ID == ask.ID || next.Answer != "" {
		t.Fatalf("question = %+v, error = %v", next, err)
	}
	waited, err := r.AnswerLimitAsk(ctx, s, run, task, next.ID, marshal.LimitWait)
	if err != nil || !waited.ResetAt.After(s.clock()) {
		t.Fatalf("wait = %+v, %v", waited, err)
	}
}

func TestUnreadableResetOneOwnerRetry(t *testing.T) {
	ctx, r, s, result, ask := limitedBuild(t)
	run, task := result.RunID, result.TaskID
	if _, err := r.RetryUnreadableLimit(ctx, s, run, task, ask.ID); err == nil {
		t.Fatal("ordinary limit allowed retry")
	}
	if _, err := r.AnswerLimitAsk(ctx, s, run, task, ask.ID, marshal.LimitStop); err != nil {
		t.Fatal(err)
	}
	if err := s.recordLimitAsk(ctx, run, task, "build", marshal.LimitAsk{From: "codex", Unreadable: true}); err != nil {
		t.Fatal(err)
	}
	next := ownerWorkerTask(t, ctx, s, run, task).OpenLimitAsk()
	retry, err := r.RetryUnreadableLimit(ctx, s, run, task, next.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.RetryUnreadableLimit(ctx, s, run, task, next.ID); !errors.Is(err, ErrLimitAskChanged) {
		t.Fatalf("repeated answer: %v", err)
	}
	snapshot, err := s.Snapshot(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	worker := snapshot.Tasks[taskIndex(snapshot, task)]
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	s.QuotaLeft = func(string) (int, bool) { return 0, false }
	providerHealth.Mark("codex", "usage limit", s.clock().Add(-time.Second))
	if _, err := s.reserveRecoveryStart(retry, "another-run", snapshot, worker, ""); err == nil {
		t.Fatal("another run took the retry")
	}
	undo, err := s.reserveRecoveryStart(retry, run, snapshot, worker, "")
	if err != nil {
		t.Fatal(err)
	}
	undo()
	if _, err := s.reserveRecoveryStart(retry, run, snapshot, worker, ""); err == nil {
		t.Fatal("another launch reused the answer")
	}
}
