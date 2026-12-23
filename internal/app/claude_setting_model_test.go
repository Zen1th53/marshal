package app

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Claude Code's help names its families only, the dearest one first. An order
// that names no model still runs on the version Settings shows.
func TestClaudeWorkerRunsOnTheModelOfTheSettings(t *testing.T) {
	ctx, r, s := manualOrderRuntime(t)
	installFixtureCLI(t, "claude", "")
	strongFixtureProviders(t, r, s, "claude")
	s.WorkerModels = func(context.Context, string) (providers.Catalog, error) {
		var c providers.Catalog
		for _, id := range []string{"fable", "opus", "sonnet"} {
			c.Models = append(c.Models, providers.Model{ID: id, Name: id, Efforts: []string{"low", "medium", "high"}})
		}
		return c, nil
	}
	settings := marshal.DefaultSettings()
	for _, mode := range []marshal.WorkerMode{marshal.Native, marshal.Governed} {
		task := marshal.Task{PlanTaskID: "fix", Worker: "claude", Mode: mode}
		choice := s.dispatchWorkerChoice(ctx, settings, task)
		if choice == nil || choice.Model != "sonnet-5.5" || choice.ModelArg != "claude-sonnet-5-5" || choice.EffortArg != "medium" || !choice.ByDefault {
			t.Fatalf("%s: the setting gives %+v", mode, choice)
		}
		id, err := s.workerRoleModel(ctx, marshal.Run{}, task, settings, providerDispatch{model: choice.ModelArg, choice: choice})
		if err != nil || id != "claude-sonnet-5-5" {
			t.Errorf("%s: the worker starts with %q, %v", mode, id, err)
		}
	}
	// The owner's own setting keeps its word too.
	if err := settings.SetWorkerDefaultModel("claude", "opus"); err != nil {
		t.Fatal(err)
	}
	task := marshal.Task{PlanTaskID: "fix", Worker: "claude", Mode: marshal.Governed}
	choice := s.dispatchWorkerChoice(ctx, settings, task)
	if choice == nil || choice.ModelArg != "opus" {
		t.Fatalf("the owner's setting gives %+v", choice)
	}
	if id, err := s.workerRoleModel(ctx, marshal.Run{}, task, settings, providerDispatch{model: choice.ModelArg, choice: choice}); err != nil || id != "opus" {
		t.Errorf("the owner's setting starts %q, %v", id, err)
	}
}
