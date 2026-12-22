//go:build !governed

package app

import (
	"context"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

// A Manual build whose provider has no limit left moves only on the owner's
// answer, and an order from the Marshal's chat is no such answer.
func TestManualLimitMovesOnlyOnTheOwnersAnswer(t *testing.T) {
	ctx, r, service, result, launches := ownerWorkerProject(t)
	left := func(provider string) int {
		if provider == "codex" {
			return 0
		}
		return 50
	}
	service.QuotaLeft = func(provider string) (int, bool) { return left(provider), true }
	service.ModelQuotaLeft = func(provider, _ string) (int, bool, bool) { return left(provider), true, true }

	_, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID)
	var stopped *LimitAskError
	if !errors.As(err, &stopped) {
		t.Fatalf("build = %v; want the question about the limit", err)
	}
	task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID)
	ask := task.OpenLimitAsk()
	if task.Worker != "codex" || ask == nil || ask.From != "codex" || ask.To == "" || ask.Answer != "" {
		t.Fatalf("task on %s with question %+v; want it on codex and open", task.Worker, ask)
	}
	if n := launches.of("codex") + launches.of("claude") + launches.of("agy"); n != 0 {
		t.Fatalf("%d workers started before the answer", n)
	}
	if _, err := r.AnswerLimitAsk(WithMarshalChatOrder(ctx), service, result.RunID, result.TaskID, ask.ID, marshal.LimitMove); !errors.Is(err, model.ErrUnauthorized) {
		t.Fatalf("the chat's answer = %v; want it refused", err)
	}
	if _, err := r.AnswerLimitAsk(context.Background(), service, result.RunID, result.TaskID, ask.ID, marshal.LimitMove); err == nil {
		t.Fatal("an answer without the owner's authority was taken")
	}
	if _, err := r.AnswerLimitAsk(ctx, service, result.RunID, result.TaskID, ask.ID, marshal.LimitMove); err != nil {
		t.Fatal(err)
	}
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	task = ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID)
	if task.Worker != ask.To || launches.of(ask.To) != 1 || launches.of("codex") != 0 || task.LimitAsk != nil {
		t.Fatalf("after the answer: worker %s, question %+v, codex builds %d", task.Worker, task.LimitAsk, launches.of("codex"))
	}
}

// A limit met in the middle of a Manual build leaves the task ready with its
// question, and does not pause the run.
func TestManualLimitInTheMiddleOfABuildAsks(t *testing.T) {
	ctx, r, service, result, launches := ownerWorkerProject(t)
	service.Drivers["codex"] = manualTestWorker{driver.Governed{Provider: "codex",
		Run: func(context.Context, driver.Request) ([]marshal.CommandRecord, error) {
			return nil, errors.New("You've hit your usage limit. Resets in 3h")
		}}}
	_, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID)
	var stopped *LimitAskError
	if !errors.As(err, &stopped) {
		t.Fatalf("build = %v; want the question about the limit", err)
	}
	run, err := service.Snapshot(ctx, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	ask := run.OpenLimitAsk(result.TaskID)
	if ask == nil || ask.ResetAt.IsZero() || ask.To == "" || run.Pause != nil {
		t.Fatalf("question %+v, pause %+v", ask, run.Pause)
	}
	if task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID); task.Worker != "codex" || task.State != marshal.Queued {
		t.Fatalf("task is %s on %s", task.State, task.Worker)
	}
	if n := launches.of("claude") + launches.of("agy"); n != 0 {
		t.Fatalf("%d builds moved without an answer", n)
	}
}
