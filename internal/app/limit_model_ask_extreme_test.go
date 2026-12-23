//go:build !governed

package app

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The start of a Manual build on a provider that has another model with room
// asks before it changes the model, and does what the owner answered.
func TestManualBuildAsksBeforeAnotherModel(t *testing.T) {
	ctx, _, service, result, _ := ownerWorkerProject(t)
	run, _, err := service.load(ctx, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	i := taskIndex(run, result.TaskID)
	run.Tasks[i].Worker = "agy"
	models := map[string]providerDispatch{"agy": {spent: "model-a", model: "model-b"}}
	checkModelQuestion(t, result.TaskID, func(answer *marshal.LimitAsk) (providerDispatch, error) {
		run.Tasks[i].LimitAsk = answer
		return service.manualLimitAdmission(ctx, result.RunID, &run, i, "", run.Settings, func(context.Context, string, time.Time) string { return "" }, models, time.Now())
	})
}
