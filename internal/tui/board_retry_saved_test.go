//go:build !governed

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
)

// A retry saved behind a waiting merge has not started: the answer says what
// it waits for, and nothing resumes the run.
func TestRetrySavedBehindAWaitingMergeDoesNotClaimToStart(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "retry-behind-merge")
	enableManualPlanningForTest(t, w)
	const runID = "retry-run"
	seedMarshalRunForReceiptTest(t, w, runID, marshal.Run{
		State: marshal.Reviewing,
		Tasks: []marshal.Task{{PlanTaskID: "retry", Worker: "codex", State: marshal.HandedIn}},
	})
	if _, err := w.store.QueueDeferredOwnerOrder(t.Context(), w.projectID, store.DeferredOwnerOrder{
		RunID: runID, TaskID: "retry", Kind: "board/merge", Command: "merge", Payload: "{}"}); err != nil {
		t.Fatal(err)
	}
	answer, err := boardRetry(w, t.Context(), "retry")
	if err != nil || !strings.Contains(answer, "waits for the merge") || strings.Contains(answer, "starts again") {
		t.Fatalf("retry behind a waiting merge = %q, %v", answer, err)
	}
}
