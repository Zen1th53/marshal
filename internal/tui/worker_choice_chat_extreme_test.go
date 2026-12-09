//go:build linux && !governed

package tui

import (
	"strings"
	"testing"
)

// In Manual the Marshal reassigns a task from the chat with the same
// provider, model and effort as /marshal reassign, and a chat order may
// name its worker. Both act at once in the owner's own turn, with no
// confirmation popup; what cannot be done is refused with the reason.
func TestManualChatReassignAndOrderNameTheWorker(t *testing.T) {
	w, l := manualChatLease(t)
	enableManualPlanningForTest(t, w)
	manualTestModel(t, w)
	w.noteMarshalTurn("owner-turn", true)

	// An effort needs its model named; nothing is guessed.
	if _, err := submitChat(t, w, l, `{"submission_id":"re-0","proposal":{"action":"reassign","task_id":"order-1","target_worker":"codex","effort":"high"}}`); err == nil || !strings.Contains(err.Error(), "needs the model named too") {
		t.Fatalf("reassign with an effort and no model = %v", err)
	}
	// A field the reassign action does not have is refused.
	if _, err := submitChat(t, w, l, `{"submission_id":"re-00","proposal":{"action":"reassign","task_id":"order-1","target_worker":"codex","model":"gpt-6.2-sol","effort":"high","speed":"fast"}}`); err == nil {
		t.Fatal("reassign with an unknown field was accepted")
	}

	// The reassignment reaches /marshal reassign <task> <provider> <model>
	// <effort> itself: it is not a usage error and not a queued popup. Here
	// no run is open yet, so the command answers that.
	r := mustSubmitChat(t, w, l, `{"submission_id":"re-1","proposal":{"action":"reassign","task_id":"order-1","target_worker":"codex","model":"gpt-6.2-sol","effort":"high"}}`)
	if r.State != "rejected" || strings.TrimSpace(r.Reason) == "" || strings.Contains(r.Reason, "usage:") {
		t.Fatalf("chat reassign receipt = %+v", r)
	}
	if batch := w.permissions.queue.Take(false); len(batch) != 0 {
		t.Fatalf("chat reassign in Manual queued a confirmation: %+v", batch)
	}

	// An order may name its worker. One that cannot build here is refused
	// with the workers that can, and no task is saved.
	saveManualTestGoal(t, w, "Document the interface")
	r = mustSubmitChat(t, w, l, `{"submission_id":"order-named","proposal":{"action":"order","title":"Add a usage example","instructions":"Add a short usage example to README.md.","files":["README.md"],"provider":"gemini","model":"gemini-4-neon","effort":"high"}}`)
	if r.State != "rejected" || !strings.Contains(r.Reason, `names worker "gemini"`) || !strings.Contains(r.Reason, "name one of:") {
		t.Fatalf("order naming an unknown worker = %+v", r)
	}
	m := w.marshalSession()
	m.mu.Lock()
	runID := m.runID
	m.mu.Unlock()
	if runID != "" {
		t.Fatalf("a refused order opened run %s", runID)
	}
}
