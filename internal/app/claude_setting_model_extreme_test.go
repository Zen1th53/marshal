//go:build !governed

package app

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The plan of a goal gives a Claude task the model of the settings as well.
func TestPlanGivesClaudeTheModelOfTheSettings(t *testing.T) {
	ctx, r, s := manualOrderRuntime(t)
	strongFixtureProviders(t, r, s, "claude")
	s.WorkerModels = func(context.Context, string) (providers.Catalog, error) {
		return providers.Catalog{Models: []providers.Model{{ID: "fable"}, {ID: "opus"}, {ID: "sonnet", Efforts: []string{"medium"}}}}, nil
	}
	id, provider, spent, err := s.selectDraftBuilder(ctx, marshal.DefaultSettings(), marshal.Task{PlanTaskID: "fix", Worker: "claude", Mode: marshal.Governed})
	if err != nil || id != "claude-sonnet-5-5" || provider != "claude" || spent != "" {
		t.Fatalf("the plan has %s %q, spent %q, %v", provider, id, spent, err)
	}
}
