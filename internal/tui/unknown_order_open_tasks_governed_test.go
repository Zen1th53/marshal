//go:build governed

package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A step for an order that is not there names the open tasks of the run and a
// command that works.
func TestUnknownOrderNamesTheOpenTasks(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "unknown-order")
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	seedMarshalRunForReceiptTest(t, w, "unknown-order-run", marshal.Run{State: marshal.Reviewing, Tasks: []marshal.Task{
		{PlanTaskID: "done", State: marshal.Merged}, {PlanTaskID: "export", Worker: "codex", State: marshal.HandedIn},
		{PlanTaskID: "dropped", State: marshal.Cancelled}, {PlanTaskID: "notes", State: marshal.Queued}}})
	line, refusal, handled := w.terminalSentenceCommand(t.Context(), manualSentence{op: "manual/review", task: "order-1"})
	const want = "There is no order-1. Open tasks: export, notes. Type /marshal review export."
	if line != "" || !handled || refusal != want {
		t.Fatalf("%q %q %v", line, refusal, handled)
	}
}
