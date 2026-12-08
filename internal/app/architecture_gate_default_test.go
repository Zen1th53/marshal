//go:build governed

package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The governed edition keeps its architecture hooks as no-ops: a staged
// merge, a delivery, a journaled merge and a hand-in are never refused or
// held for architecture, in Auto or Manual.
func TestGovernedArchitectureHooksNeverBlock(t *testing.T) {
	s := &MarshalService{}
	for name, run := range map[string]marshal.Run{"auto": {BaseCommit: "base"}, "manual": {Settings: marshal.Settings{WorkMode: marshal.WorkModeManual}}} {
		in := &marshal.MergeIntent{Candidate: "candidate", ArchitectureContract: "sha256:any", ArchitectureReceipt: "sha256:any"}
		if refusal, err := s.architectureMergeGate(t.Context(), run, marshal.Task{PlanTaskID: "t"}, in); err != nil || refusal != "" {
			t.Fatalf("%s merge: %q %v", name, refusal, err)
		}
		if _, err := s.architectureDeliveryGateEdition(t.Context(), run, "head"); err != nil {
			t.Fatalf("%s delivery: %v", name, err)
		}
		if reason := s.architectureIntentCurrentEdition(t.Context(), run, in); reason != "" {
			t.Fatalf("%s intent: %q", name, reason)
		}
		if reason := s.architectureReceiptCurrentEdition(t.Context(), run, in); reason != "" {
			t.Fatalf("%s receipt: %q", name, reason)
		}
		if outcome, err := s.architectureHandInForRun(t.Context(), run, marshal.Task{}, marshal.HandIn{ResultCommit: "c", FilesTouched: []string{"x.go"}}); err != nil || len(outcome.Findings) != 0 {
			t.Fatalf("%s hand-in: %+v %v", name, outcome, err)
		}
		if text, required := s.reviewArchitecture(t.Context(), run, marshal.Task{}); required {
			t.Fatalf("%s review requires an architecture verdict: %q", name, text)
		}
	}
}
