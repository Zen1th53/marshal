//go:build !governed

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Asking for the final check in plain words after the standalone run has
// closed gets the runtime's delivery-aware answer in the terminal and in the
// Web chat, never the generic "Not now" refusal.
func TestFinalCheckSentenceAfterTheRunClosedExplainsHowItEnded(t *testing.T) {
	w, l := manualChatLease(t)
	ctx := t.Context()
	enableManualPlanningForTest(t, w)
	manualTestModel(t, w)
	w.noteMarshalTurn("owner-turn", true)
	saveManualTestGoal(t, w, "Document the interface")
	order := `{"submission_id":"order-1","proposal":{"action":"order","title":"Add a usage example","instructions":"Add a short usage example to README.md.","acceptance":["readme exists"],"files":["README.md"],"check":"test -f README.md"}}`
	if r := mustSubmitChat(t, w, l, order); r.State != "applied" {
		t.Fatalf("order receipt = %+v", r)
	}
	orderWaitFor(t, "the build's outcome", func() bool { return strings.Contains(orderLastOutput(w), "order-1") })
	m := w.marshalSession()
	m.mu.Lock()
	runID, service := m.runID, m.service
	m.mu.Unlock()
	if runID == "" || service == nil {
		t.Fatal("order bound no run")
	}
	mustSubmitChat(t, w, l, `{"submission_id":"drop-1","proposal":{"action":"stage","stage":"drop","task_id":"order-1"}}`)
	orderWaitFor(t, "the run to close", func() bool {
		run, err := service.Snapshot(ctx, runID)
		return err == nil && run.State == marshal.Closed
	})

	s, ok := parseManualSentence("run the final check")
	if !ok || s.op != "manual/check" {
		t.Fatalf("sentence = %+v, %v", s, ok)
	}
	line, refusal, handled := w.terminalSentenceCommand(ctx, s)
	if !handled || line != "" || !strings.Contains(refusal, "closed without delivery") || strings.HasPrefix(refusal, "Not now") {
		t.Fatalf("terminal final check after close = line %q refusal %q handled %v", line, refusal, handled)
	}
	res, _, handled := w.webSentence("run the final check")
	if !handled || !strings.Contains(res.Text, "closed without delivery") || strings.HasPrefix(res.Text, "Not now") {
		t.Fatalf("Web final check after close = %+v, handled %v", res, handled)
	}
}
