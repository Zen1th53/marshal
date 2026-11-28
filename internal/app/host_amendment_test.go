package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
)

type hostAmendModel struct {
	marshalFakeModel
	entered chan struct{}
	release chan struct{}
}

func (m hostAmendModel) Amend(ctx context.Context, _ marshal.Run, _ string) (MarshalDraft, error) {
	close(m.entered)
	select {
	case <-ctx.Done():
		return MarshalDraft{}, ctx.Err()
	case <-m.release:
		return m.amend, nil
	}
}

func TestHostScopedAmendmentSurvivesDetach(t *testing.T) {
	for _, scenario := range []string{"scoped", "stale", "major"} {
		t.Run(scenario, func(t *testing.T) {
			h, s := executionHostFixture(t)
			before, revision, err := s.load(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			fake := s.Model.(marshalFakeModel)
			fake.amend = fake.draft
			fake.amend.Plan, err = s.Store.GetPlan(t.Context(), before.PlanID, before.PlanVersion)
			if err != nil {
				t.Fatal(err)
			}
			fake.amend.Plan.State = plan.StateReady
			fake.amend.ReviewPolicy = nil
			fake.amend.Plan.Routes = map[string]plan.Route{"a": {Provider: "test", Governance: constitution.GovernanceVerified}}
			if scenario == "major" {
				fake.amend.Plan.Budget.MaxTasks++
			}
			entered, release := make(chan struct{}), make(chan struct{})
			s.Model = hostAmendModel{fake, entered, release}
			c := control.Command{RequestID: "amend", IdempotencyKey: "amend", TargetID: "run", ExpectedRevision: revision, Operation: control.MarshalAmend{Reason: "a clarify the task"}}
			invalid := c
			invalid.ExpectedRevision = 0
			if _, err := h.Submit(t.Context(), invalid); !errors.Is(err, model.ErrInvalid) {
				t.Fatalf("unbound amendment: %v", err)
			}
			clientCtx, cancel := context.WithCancel(t.Context())
			defer cancel()
			receipt, err := h.Submit(clientCtx, c)
			if err != nil || receipt.State != control.Accepted {
				t.Fatalf("admission: %+v %v", receipt, err)
			}
			select {
			case <-entered:
			case <-time.After(10 * time.Second):
				t.Fatal("model never entered")
			}
			cancel()
			if _, err := h.Submit(t.Context(), c); err != nil {
				t.Fatalf("replay: %v", err)
			}
			changed := c
			changed.Operation = control.MarshalAmend{Reason: "different reason"}
			if _, err := h.Submit(t.Context(), changed); !errors.Is(err, model.ErrConflict) {
				t.Fatalf("changed replay: %v", err)
			}
			if scenario == "stale" {
				if err := s.save(t.Context(), "run", before, revision); err != nil {
					t.Fatal(err)
				}
			}
			close(release)
			deadline := time.Now().Add(10 * time.Second)
			var state control.MarshalExecutionState
			for {
				snap, err := h.Snapshot(t.Context(), control.MarshalExecution{ID: "run"})
				if err != nil {
					t.Fatal(err)
				}
				state = snap.MarshalExecution
				if !state.Running {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("amendment never finished")
				}
				time.Sleep(10 * time.Millisecond)
			}
			saved, _, err := s.load(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "scoped" {
				if state.Error != "" || saved.PlanVersion <= before.PlanVersion {
					t.Fatalf("scoped amendment: %+v", state)
				}
			} else if state.Error == "" || saved.PlanVersion != before.PlanVersion {
				t.Fatalf("refused amendment modified plan: %+v", state)
			}
			if scenario == "major" && !strings.Contains(state.Error, "major amendment requires host-owned review") {
				t.Fatalf("major proposal failed before review boundary: %s", state.Error)
			}
			if scenario == "stale" && !strings.Contains(state.Error, model.ErrConflict.Error()) {
				t.Fatalf("stale proposal failed before revision boundary: %s", state.Error)
			}
			if saved.ExecutionID != before.ExecutionID || saved.State != before.State {
				t.Fatalf("amendment dispatched execution: %+v", saved)
			}
		})
	}
}
