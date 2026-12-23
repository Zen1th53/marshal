package app

import (
	"encoding/json"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/verification"
)

// The final check of either edition is given the tasks that are in the run. A
// dropped task is named only as dropped, so nobody asks for its result.
func TestVerifierInputLeavesOutDroppedTasks(t *testing.T) {
	kept := marshal.Task{PlanTaskID: "order-1", Title: "Kept", State: marshal.Merged}
	dropped := marshal.Task{PlanTaskID: "order-2", Title: "Dropped", State: marshal.Cancelled, OwnerDropped: true, Criteria: []string{"the dropped file exists"}}
	read := func(tasks ...marshal.Task) (got struct {
		Tasks        []marshal.Task
		DroppedTasks []string
	}) {
		t.Helper()
		data, err := verifierInput(marshal.Run{State: marshal.Verifying, Settings: marshal.DefaultSettings(), Tasks: tasks}, "head", verification.Session{})
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := read(kept, dropped)
	if len(got.Tasks) != 1 || got.Tasks[0].PlanTaskID != "order-1" || len(got.DroppedTasks) != 1 || got.DroppedTasks[0] != "order-2: Dropped" {
		t.Fatalf("verifier input = %+v", got)
	}
	if got := read(kept); len(got.Tasks) != 1 || got.DroppedTasks != nil {
		t.Fatalf("verifier input without a drop = %+v", got)
	}
}
