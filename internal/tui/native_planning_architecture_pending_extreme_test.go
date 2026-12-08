//go:build linux && !governed

package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestNativePlanningContextAllowsAutoDraftBeforeArchitectureAcceptance(t *testing.T) {
	for _, submitted := range []bool{false, true} {
		name := "not submitted"
		if submitted {
			name = "submitted, not accepted"
		}
		t.Run(name, func(t *testing.T) {
			w, lease, cfg := liveMCPFixture(t)
			goal := model.GoalContract{ID: "GOAL-arch-pending", SessionID: w.sessionID, ProjectID: w.runtime.ProjectIdentity(), OriginalRequest: "Create hello.py", ConstitutionVersion: constitution.Current.String(), DesiredOutcome: "Create hello.py", ExpectedArtifact: "hello.py", SuccessCriteria: []string{"hello.py prints Hello"}, Risk: model.R0, AuthoritySource: "operator", Confirmation: model.ConfirmationApproved, Assessment: map[string]string{"complexity": "LOW", "ambiguity": "LOW", "blast_radius": "LOW", "privilege": "LOW", "reversibility": "LOW", "external_effects": "LOW", "data_sensitivity": "LOW", "dependency_depth": "LOW", "verification_difficulty": "LOW", "operational_criticality": "LOW"}}
			if err := w.store.SaveGoalContract(t.Context(), goal, 0); err != nil {
				t.Fatal(err)
			}
			if submitted {
				now := time.Now().UTC().Add(-time.Second)
				record := model.MemoryRecordV2{ID: "MEM-arch-pending", ProjectID: w.projectID, Revision: 1, Kind: model.MemoryKindDecision, Lifecycle: model.MemoryDurable, Authority: model.AuthorityOperator, Confidence: model.ConfidenceVerified, Title: "Policy", Body: "Keep it simple.", Scope: "project", ScopeID: w.projectID, ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "runtime_service", Reference: "owner"}}
				record.ContentDigest = record.CanonicalDigest()
				if err := w.store.WriteMemoryV2(t.Context(), record); err != nil {
					t.Fatal(err)
				}
				child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
				var inventory store.ProjectContractInventoryPage
				if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_inventory", map[string]any{"limit": 1}, true)), &inventory); err != nil || len(inventory.Entries) != 1 {
					t.Fatal("inventory", err)
				}
				e := inventory.Entries[0]
				draft := store.ProjectContractSubmission{Action: "project-contract", Contract: projectcontext.Contract{FormatVersion: 1, Project: w.runtime.ProjectContractBinding(), ID: "ARCH-arch-pending", Revision: 1, Purpose: "Say hello", Components: []projectcontext.Component{{ID: "core", Responsibility: "Print", Paths: []string{"src"}}}, Invariants: []string{"Print exactly once"}, ReviewedInventoryDigest: inventory.CompletenessDigest, Required: []projectcontext.MemoryRef{{ID: e.ID, ProjectID: e.ProjectID, Revision: e.Revision, Scope: e.Scope, ScopeID: e.ScopeID, ContentDigest: e.ContentDigest, StateFingerprint: e.StateFingerprint, Class: projectcontext.Policy, Applies: projectcontext.Applicability{TaskIDs: []string{"future-task"}}, AcceptanceOccurrence: "owner-policy", Reason: "Required"}}}}
				draft.Contract.Components[0].Covers = append([]string(nil), goal.SuccessCriteria...)
				child.call(t, "marshal_project_contract_submit", map[string]any{"submission_id": "arch-pending-contract", "proposal": draft}, true)
			}
			w.proposalMCP.mu.Lock()
			raw, err := w.readNativePlanningMCP(t.Context(), lease)
			complete := lease.planning.Complete()
			w.proposalMCP.mu.Unlock()
			if err != nil {
				t.Fatalf("before the architecture is accepted the context read failed: %v", err)
			}
			if !complete {
				t.Fatal("the confirmed goal did not qualify a provisional planning read")
			}
			var got struct {
				Context string `json:"context"`
				ReadID  string `json:"read_id"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got.ReadID == "" || !strings.Contains(got.Context, "Architecture acceptance is required at delivery") {
				t.Fatalf("reply %s", raw)
			}
		})
	}
}
