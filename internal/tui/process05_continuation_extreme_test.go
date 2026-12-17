//go:build linux && !governed

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestExtremeProcess05ContinuationQuestionRequiresFreshDecisionAndExactRevision(t *testing.T) {
	isolateRequiredFixtureProviders(t)
	w, rt := realControlWorkspace(t, "SESSION-continuation-question", false)
	service := *rt.Marshal()
	draft, err := service.DraftFromProposal([]byte(`{"tasks":[{"id":"T1","title":"Review fixture","criteria":["fixture checked"],"paths":["README.md"],"depends_on":[],"worker":"codex","mode":"governed","checks":[{"command":"true","criteria":["fixture checked"]}]}]}`), "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartPlanningFromDraft(t.Context(), "RUN-continuation", "fixture", draft, marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.service, m.runID, m.provider = &service, "RUN-continuation", "codex"
	m.mu.Unlock()
	err = w.queueMarshalRunProposal(marshalProposal{action: "resume", who: "Marshal"})
	if err == nil || !strings.Contains(err.Error(), "the owner decides whether to continue the run on the Board") {
		t.Fatalf("resume proposal: %v", err)
	}
	if batch := w.permissions.queue.Take(false); len(batch) != 0 {
		t.Fatalf("owner action delegated: %+v", batch)
	}
}
