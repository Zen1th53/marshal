//go:build governed

package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The start of a Manual build on a provider that has another model with room
// asks before it changes the model, and does what the owner answered.
func TestManualBuildAsksBeforeAnotherModel(t *testing.T) {
	service, _ := marshalFixture(t, 1)
	run := marshal.Run{}
	run.Settings.WorkMode = marshal.WorkModeManual
	checkModelQuestion(t, "one", func(answer *marshal.LimitAsk) (providerDispatch, error) {
		return service.admitWorkerModel("RUN-1", run, marshal.Task{PlanTaskID: "one", Worker: "agy", LimitAsk: answer}, providerDispatch{spent: "model-a", model: "model-b"})
	})
}
