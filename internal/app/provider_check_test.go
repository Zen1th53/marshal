package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// An unchecked worker harness reaches the gate as a reduced-mode outcome
// whose reason code is "allowed". The refusal must name the provider and the
// way to check it, never "CONST_ALLOWED ()".
func TestAdmissionRefusalNamesUncheckedProvider(t *testing.T) {
	run := marshal.Run{Tasks: []marshal.Task{{PlanTaskID: "T1", Worker: "codex"}, {PlanTaskID: "T2", Worker: "claude-code"}}}
	degrade := DecideResult{Verdict: constitution.Verdict{Outcome: constitution.OutcomeDegrade, Reason: constitution.ReasonAllowed}}
	unverified := constitution.RuntimeState{HarnessGovernance: constitution.GovernanceUnverified}

	err := providerNotChecked(run, "T1", unverified, degrade)
	var unchecked *ProviderNotCheckedError
	if !errors.As(err, &unchecked) || unchecked.Provider != "codex" {
		t.Fatalf("refusal = %v, want codex named", err)
	}
	text := err.Error()
	for _, want := range []string{"codex has not been checked yet", "type /provider check codex, then retry the task"} {
		if !strings.Contains(text, want) {
			t.Fatalf("refusal %q lacks %q", text, want)
		}
	}
	if strings.Contains(text, "CONST_") || strings.Contains(text, "claude") {
		t.Fatalf("refusal %q names a code or the wrong provider", text)
	}
	if err := providerNotChecked(run, "T2", unverified, degrade); !errors.As(err, &unchecked) || unchecked.Provider != "claude" {
		t.Fatalf("claude-code worker refusal = %v, want claude", err)
	}
	stale := constitution.RuntimeState{HarnessGovernance: constitution.GovernanceDegraded}
	if err := providerNotChecked(run, "T1", stale, degrade); err == nil || !strings.Contains(err.Error(), "checked again") {
		t.Fatalf("stale refusal = %v", err)
	}
	// Any other refusal keeps its own explanation.
	block := DecideResult{Verdict: constitution.Verdict{Outcome: constitution.OutcomeBlock}}
	if err := providerNotChecked(run, "T1", unverified, block); err != nil {
		t.Fatalf("blocked verdict was relabelled: %v", err)
	}
	if err := providerNotChecked(run, "T1", constitution.RuntimeState{HarnessGovernance: constitution.GovernanceVerified}, degrade); err != nil {
		t.Fatalf("verified harness was blamed: %v", err)
	}
	if err := providerNotChecked(run, "", unverified, degrade); err != nil {
		t.Fatalf("run-wide admission was blamed on a provider: %v", err)
	}
}

// Dispatch to an unchecked worker is refused with the plain sentence.
func TestDispatchToUncheckedWorkerNamesIt(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	startIntegrityRun(t, s, marshal.Budget{})
	observed := s.GateState
	s.GateState = func(ctx context.Context, runID, taskID string) (constitution.RuntimeState, error) {
		state, err := observed(ctx, runID, taskID)
		if taskID != "" && taskID != "close" {
			state.HarnessGovernance = constitution.GovernanceUnverified
		}
		return state, err
	}
	run := mustMarshalRun(t, s)
	worker := run.Tasks[0].Worker
	_, err := s.Dispatch(t.Context(), "run", "a", "write")
	var unchecked *ProviderNotCheckedError
	if !errors.As(err, &unchecked) || worker == "" || !strings.HasPrefix(err.Error(), unchecked.Provider+" has not been checked yet") {
		t.Fatalf("dispatch refusal = %v (worker %q)", err, worker)
	}
}
