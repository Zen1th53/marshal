//go:build !governed

package tui

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

// A merge that was saved for later is for the hand-in the owner saw. When the
// task has changed by its turn, it is refused and the task stays as it is.
func TestSavedMergeOfAChangedHandInIsNotRun(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "saved-merge-changed")
	enableManualPlanningForTest(t, w)
	const runID = "saved-merge-run"
	task := marshal.Task{PlanTaskID: "order-1", Worker: "codex", State: marshal.HandedIn, ResultCommit: "seen"}
	seen := app.TaskCommandDigest(task)
	task.ResultCommit = "changed"
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	seedMarshalRunForReceiptTest(t, w, runID, marshal.Run{State: marshal.Reviewing, Settings: settings, Tasks: []marshal.Task{task}})
	payload, err := json.Marshal(savedBoardCommand{TaskDigest: seen})
	if err != nil {
		t.Fatal(err)
	}
	apply, _, err := w.deferredBoardApply(store.DeferredOwnerOrder{RunID: runID, TaskID: "order-1", Kind: "board/merge", Payload: string(payload)})
	if err != nil {
		t.Fatal(err)
	}
	answer, err := apply(t.Context())
	if !errors.Is(err, model.ErrConflict) || !strings.Contains(err.Error(), "order-1 changed after you gave this order") {
		t.Fatalf("the saved merge = %q, %v", answer, err)
	}
	record, err := w.store.GetMarshalRun(t.Context(), w.runtime.ProjectID(), runID)
	if err != nil || record.Value.Tasks[0].State != marshal.HandedIn {
		t.Fatalf("the task after it: %+v, %v", record.Value.Tasks, err)
	}
}
