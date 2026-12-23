//go:build !governed

package app

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// The authority of a run that continues by itself opens the steps of its own
// pipeline and nothing that asks for the owner.
func TestRunContinuingByItselfIsNotTheOwner(t *testing.T) {
	r, owner, s, id, run, head, _ := integrationSourceFixture(t)
	own, err := s.ContinueByItself(owner, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.observeRequiredMarshalIntegrationSource(own, s, id, run, head); err != nil {
		t.Fatalf("the run cannot go on to its final check: %v", err)
	}
	if _, err := requiredRunPrincipal(own, r, "another-run"); err == nil {
		t.Fatal("the authority of one run opened another")
	}
	if _, ok := auth.LocalFromContext(own); ok || own.Value(localControlKey{}) != nil {
		t.Fatal("the run continues with its owner's identity")
	}
	_, memory := requiredArchitectureOwner(own, r)
	_, manual := r.requireManualPlanningOwner(own)
	_, fix := s.FixFinalCheck(own, id, "notice")
	_, assessments := s.AcceptArchitectureNA(own, id, "receipt", "terminal")
	_, plan := s.ApproveImportedPlan(own, id, PlanApprovalSnapshot{})
	for gate, err := range map[string]error{
		"Deliver to main":      r.ConfirmOwnerDelivery(own, permission.Request{RunID: id}, "test"),
		"Deliver anyway":       s.RequestDeliveryAnyway(own, id, 1),
		"safety card":          s.requireSafetyOwner(own),
		"stop on safety card":  s.StopAtSafetyDecision(own, id, "notice"),
		"final check fix":      fix,
		"N/A assessments":      assessments,
		"imported plan":        plan,
		"owner's memory":       memory,
		"Manual order":         manual,
		"card of a permission": r.CommandPermission(own, permission.Request{RunID: id}, true, "test"),
	} {
		if !errors.Is(err, authz.ErrDenied) && !errors.Is(err, model.ErrUnauthorized) {
			t.Errorf("%s did not refuse the run as not its owner: %v", gate, err)
		}
	}
}
