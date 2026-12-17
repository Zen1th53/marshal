//go:build linux

package tui

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

// The Marshal chat and the Marshal's own turns run the model the owner chose
// for the provider, not the CLI's default under a label naming the choice.
func TestMarshalChatRunsTheOwnersChosenModel(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-marshal-chosen-model")
	stubRoleModels(t, w, "claude", "codex")
	ctx := context.Background()
	for _, pref := range []model.ExecutionModelPreference{
		{ProjectID: rt.ProjectID(), Adapter: "claude", Model: "sonnet"},
		{ProjectID: rt.ProjectID(), Adapter: "codex", Model: "gpt-6.2-astra"},
	} {
		if _, err := rt.Store().SetExecutionModelPreference(ctx, pref, 0); err != nil {
			t.Fatal(err)
		}
	}
	for provider, want := range map[string]string{"claude": "sonnet", "codex": "gpt-6.2-astra"} {
		args, err := w.marshalChatEffortArgs(ctx, provider, rt.ProjectRoot(), []string{"--resume", "S1"})
		if err != nil || chatModelArg(args) != want {
			t.Fatalf("%s chat argv %q (%v): want --model %s", provider, args, err, want)
		}
		if got := w.marshalTurnModel(ctx, provider); got != want {
			t.Fatalf("%s Marshal turns run %q, want %q", provider, got, want)
		}
		named, _ := w.marshalChatEffortArgs(ctx, provider, rt.ProjectRoot(), []string{"--model", "own"})
		if chatModelArg(named) != "own" {
			t.Fatalf("a launch naming its model keeps it: %q", named)
		}
	}
}
