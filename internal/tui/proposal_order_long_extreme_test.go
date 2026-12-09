//go:build !governed

package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/proposalmcp"
)

// longOrderText is an owner's order of about n bytes whose last line holds
// the file:line detail that a cut order used to lose (dogfood D1, D17).
func longOrderText(n int, last string) string {
	var b strings.Builder
	for i := 0; b.Len() < n-len(last)-1; i++ {
		b.WriteString("Context line about the resolver and its edge cases, see internal/archconform/resolvepy.go:120.\n")
	}
	b.WriteString(last)
	return b.String()
}

// A 20 KB order reaches the task whole, its last line included; one over
// the limit is refused with the limit stated and creates nothing.
func TestManualChatLongOrderArrivesWhole(t *testing.T) {
	w, l := manualChatLease(t)
	ctx := t.Context()
	enableManualPlanningForTest(t, w)
	manualTestModel(t, w)
	w.noteMarshalTurn("owner-turn", true)

	last := "Finally add func TailMarker() to internal/archconform/resolvepy.go:4242 and test it."
	text := longOrderText(20<<10, last)
	proposal, _ := json.Marshal(map[string]any{"action": "order", "title": "Long order", "instructions": text, "files": []string{"README.md"}})
	raw, _ := json.Marshal(map[string]any{"submission_id": "long-1", "proposal": json.RawMessage(proposal)})
	r, err := submitChat(t, w, l, string(raw))
	if err != nil || r.State != "applied" {
		t.Fatalf("20 KB order = %+v, %v", r, err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	runID, service := m.runID, m.service
	m.mu.Unlock()
	run, err := service.Snapshot(ctx, runID)
	if err != nil || len(run.Tasks) != 1 {
		t.Fatalf("run = %+v, %v", run, err)
	}
	if got := run.Tasks[0].Instructions; !strings.HasSuffix(strings.TrimSpace(got), last) || len(got) < 20<<10-200 {
		t.Fatalf("task instructions lost the end: %d bytes, tail %q", len(got), got[max(0, len(got)-120):])
	}

	over := longOrderText(proposalmcp.MaxOrderTextBytes+500, last)
	proposal, _ = json.Marshal(map[string]any{"action": "order", "title": "Too long", "instructions": over})
	raw, _ = json.Marshal(map[string]any{"submission_id": "long-2", "proposal": json.RawMessage(proposal)})
	_, err = submitChat(t, w, l, string(raw))
	if err == nil || !strings.Contains(err.Error(), "24000") {
		t.Fatalf("over-limit order: %v; want a refusal naming the limit", err)
	}
	if run, _ := service.Snapshot(ctx, runID); len(run.Tasks) != 1 {
		t.Fatalf("refused order added a task: %d tasks", len(run.Tasks))
	}
}

// A long plan request with line breaks is accepted as the stage's value.
func TestManualChatStageTakesALongMultiLineRequest(t *testing.T) {
	w, _ := manualChatLease(t)
	if _, err := w.manualChatStage("plan", "", longOrderText(20<<10, "end")); err != nil {
		t.Fatalf("20 KB plan request refused: %v", err)
	}
	_, err := w.manualChatStage("plan", "", longOrderText(proposalmcp.MaxOrderTextBytes+10, "end"))
	if err == nil || !strings.Contains(err.Error(), "24000-byte limit") || !strings.Contains(err.Error(), "nothing was sent") {
		t.Fatalf("over-limit plan request: %v", err)
	}
}
