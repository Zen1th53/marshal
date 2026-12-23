//go:build !governed

package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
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
