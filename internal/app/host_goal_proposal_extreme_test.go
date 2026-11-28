//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

func TestHostGoalProposalWithoutWorkspace(t *testing.T) {
	r := architectureServerRuntime(t)
	if err := r.store.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := h.BindProposalControl(local); err != nil {
		t.Fatal(err)
	}
	if err := h.StartRecovery("workspace-session"); err != nil {
		t.Fatal(err)
	}
	launch := MCPLaunch{ID: "launch", Owner: "chat", Provider: "codex", Session: "native-session"}
	submit := func(id, outcome, criteria string) MCPProposalReceipt {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"submission_id": id, "proposal": map[string]string{"action": "goal", "value": outcome, "criteria": criteria}})
		out, err := h.SubmitProposal(t.Context(), launch, raw, func(MCPProposalInput) (func(string) error, error) {
			t.Fatal("goal reached Workspace fallback")
			return nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		var receipt MCPProposalReceipt
		if err := json.Unmarshal(out, &receipt); err != nil || receipt.State != "applied" {
			t.Fatalf("receipt: %s %v", out, err)
		}
		return receipt
	}
	const outcome = "Fix calc.add and document the unittest command"
	const criteria = `["python3 -m unittest passes","README.md has the usage line"]`
	first := submit("goal", outcome, criteria)
	goal, err := r.store.GetActiveGoalContract(t.Context(), "workspace-session")
	if err != nil || !goal.Confirmation.Settled() || goal.DesiredOutcome != outcome || strings.Join(goal.SuccessCriteria, "|") != "python3 -m unittest passes|README.md has the usage line" {
		t.Fatalf("goal: %+v %v", goal, err)
	}
	if _, err := r.store.GetActiveGoalContract(t.Context(), launch.Session); !errors.Is(err, model.ErrGoalNotFound) {
		t.Fatalf("native session acquired workspace Goal: %v", err)
	}
	events, err := r.EventsSince(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	audited := false
	for _, event := range events {
		if event.Data["operation"] == "GOAL_CONFIRM" && event.Data["proposal"] == first.OccurrenceID {
			audited = event.Data["decider"] == "Marshal" && event.Data["source_session"] == launch.Session
		}
	}
	if !audited {
		t.Fatal("host Goal confirmation lost its source audit")
	}
	if replay := submit("goal", outcome, criteria); !reflect.DeepEqual(replay, first) {
		t.Fatalf("receipt changed: %+v %+v", first, replay)
	}
	submit("same-goal", outcome, criteria)
	again, err := r.store.GetActiveGoalContract(t.Context(), "workspace-session")
	if err != nil || again.Revision != goal.Revision {
		t.Fatalf("identical proposal revised Goal: %+v %v", again, err)
	}
	submit("revised-goal", outcome, `["python3 -m unittest passes"]`)
	revised, err := r.store.GetActiveGoalContract(t.Context(), "workspace-session")
	if err != nil || revised.ID != goal.ID || revised.Revision <= goal.Revision || !revised.Confirmation.Settled() || len(revised.SuccessCriteria) != 1 {
		t.Fatalf("revised Goal: %+v %v", revised, err)
	}
	// Replaying an older occurrence cannot restore older requirements.
	submit("goal", outcome, criteria)
	latest, err := r.store.GetActiveGoalContract(t.Context(), "workspace-session")
	if err != nil || latest.Revision != revised.Revision {
		t.Fatalf("replay rewrote revised Goal: %+v %v", latest, err)
	}
	// An uncertain canonical effect must remain inspectable, without applying
	// its old payload over a Goal changed since that admission.
	payload := json.RawMessage(`{"action":"goal","value":"Older outcome"}`)
	uncertain, _, err := r.MCPService(nil).AdmitProposal(t.Context(), launch, "interrupted", payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.MCPService(nil).RecordProposalState(t.Context(), uncertain.ID, "applying", "application interrupted"); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"submission_id": "interrupted", "proposal": payload})
	out, err := h.SubmitProposal(t.Context(), launch, raw, nil)
	var receipt MCPProposalReceipt
	if err != nil || json.Unmarshal(out, &receipt) != nil || receipt.State != "applying" {
		t.Fatalf("uncertain receipt: %s %v", out, err)
	}
	latest, err = r.store.GetActiveGoalContract(t.Context(), "workspace-session")
	if err != nil || latest.Revision != revised.Revision {
		t.Fatalf("uncertain replay rewrote Goal: %+v %v", latest, err)
	}
}

func TestHostGoalProposalRequiresSessionAndValidCriteria(t *testing.T) {
	r := architectureServerRuntime(t)
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	launch := MCPLaunch{ID: "launch", Owner: "chat", Provider: "codex", Session: "native-session"}
	if _, err := h.prepareGoalProposal(t.Context(), launch, json.RawMessage(`{"action":"goal","value":"Fix the typo"}`)); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("goal without workspace session: %v", err)
	}
	if err := h.StartRecovery("workspace-session"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.prepareGoalProposal(t.Context(), launch, json.RawMessage(`{"action":"goal","value":"Fix the typo"}`)); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("goal without composition authority: %v", err)
	}
	if err := h.BindProposalControl(&LocalControl{}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("accepted unrelated composition authority: %v", err)
	}
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := h.BindProposalControl(local); err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{
		`{"action":"goal","value":""}`,
		`{"action":"goal","value":"x","criteria":"[]"}`,
		`{"action":"goal","value":"x","criteria":"not json"}`,
		`{"action":"goal","value":"x","criteria":"[\" \"]"}`,
		`{"action":"goal","value":"x","criteria":"[\"line\\nline\"]"}`,
	} {
		if _, err := h.prepareGoalProposal(t.Context(), launch, json.RawMessage(payload)); err == nil {
			t.Errorf("accepted %s", payload)
		}
	}
}
