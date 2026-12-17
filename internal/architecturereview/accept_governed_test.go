//go:build governed

package architecturereview

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecturecodec"
)

func TestGovernedManualModeKeepsOpenFeedbackGate(t *testing.T) {
	r := newFixture(t, func(_ context.Context, envelope json.RawMessage) (json.RawMessage, error) {
		return resultFixture(envelope, "needs_clarification", false), nil
	})
	r.config.Manual = func() bool { return true }
	if err := applyFixture(t, r, requestFixture(t, r, "submit")); err != nil {
		t.Fatal(err)
	}
	before := waitFixture(t, r, "needs_clarification")
	if control := r.RequestControl(); before["manual"] != false || !control.BlocksAccept {
		t.Fatalf("governed request controls: %+v manual=%v", control, before["manual"])
	}
	if err := applyFixture(t, r, requestFixture(t, r, "approve")); err == nil {
		t.Fatal("governed edition accepted with open feedback")
	}
	if after := stateFixture(t, r); after["approved"] == true {
		t.Fatalf("state became approved: %s", mustState(r))
	}
}

func TestGovernedRejectsManualStampedAcceptance(t *testing.T) {
	open := newFixture(t, func(_ context.Context, envelope json.RawMessage) (json.RawMessage, error) {
		return resultFixture(envelope, "needs_clarification", false), nil
	})
	req := requestFixture(t, open, "submit")
	req["request_type"] = "change"
	if err := applyFixture(t, open, req); err != nil {
		t.Fatal(err)
	}
	waitFixture(t, open, "needs_clarification")
	entries := stateFixture(t, open)["comments"].([]any)

	r := newFixture(t, nil)
	if err := applyFixture(t, r, requestFixture(t, r, "approve")); err != nil {
		t.Fatal(err)
	}
	state := stateFixture(t, r)
	approval := state["approval"].(map[string]any)
	approval["manual"] = true
	state["comments"] = append([]any{}, entries...)
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := architecturecodec.ValidateStoredState(raw, "fixture"); err == nil || !strings.Contains(err.Error(), "unresolved feedback") {
		t.Fatalf("stamped acceptance was honoured: %v", err)
	}
}
