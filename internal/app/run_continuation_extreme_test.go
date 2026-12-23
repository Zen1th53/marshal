//go:build !governed

package app

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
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

type ownerSeenDriver struct {
	extremeMockDriver
	owner chan bool
}

func (d *ownerSeenDriver) Launch(ctx context.Context, req driver.Request) (*driver.Handle, error) {
	_, ok := auth.LocalFromContext(ctx)
	select {
	case d.owner <- ok:
	default:
	}
	return d.extremeMockDriver.Launch(ctx, req)
}

// The host takes a run out of its limit pause by itself: the run then builds
// under its own authority, whatever the host's own context carries.
func TestRunTakenOutOfALimitPauseIsNotTheOwner(t *testing.T) {
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	h, s := executionHostFixture(t)
	run, rev, err := s.load(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	run.Tasks[0].Worker, run.Tasks[0].Mode = "codex", marshal.Governed
	if err := s.save(t.Context(), "run", run, rev); err != nil {
		t.Fatal(err)
	}
	markProviderUnavailable("codex", time.Now().Add(time.Minute))
	worker := &ownerSeenDriver{extremeMockDriver{mode: marshal.Governed}, make(chan bool, 1)}
	s.GovernedDrivers = map[string]driver.Driver{"codex": worker}
	s.Drivers = s.GovernedDrivers
	if _, err := s.Dispatch(t.Context(), "run", "a", "work"); err == nil {
		t.Fatal("a worker started at its limit")
	}
	assertProviderLimitPause(t, mustSnapshot(t, s, "run"))
	ResetProviderCooldowns() // the limit has lifted
	s.QuotaLeft = func(provider string) (int, bool) { return 100, provider == "codex" }
	state := t.TempDir()
	if err := os.Chmod(state, 0o700); err != nil {
		t.Fatal(err)
	}
	owner, err := auth.LocalOwner(state, "project")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.BindMarshal("run", s); err != nil {
		t.Fatal(err)
	}
	h.recoverLimitPauses(owner.Context(t.Context()))
	select {
	case seen := <-worker.owner:
		if seen {
			t.Fatal("the run went on with the owner's identity")
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("the run did not go on: %+v", mustSnapshot(t, s, "run").Pause)
	}
}
