package app

import (
	"context"
	"errors"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"os"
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
			// Since ab72dd55 the host keeps its own copy of a store-only
			// service (with the host's delivery queue); bind the changed
			// composition again so the host uses this model.
			if err := h.BindMarshal("run", s); err != nil {
				t.Fatal(err)
			}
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
			} else if scenario == "stale" && (state.Error == "" || saved.PlanVersion != before.PlanVersion) {
				t.Fatalf("refused amendment modified plan: %+v", state)
			}
			if scenario == "major" && (state.Error != "" || state.PendingAmendment == nil || saved.PlanVersion != before.PlanVersion) {
				t.Fatalf("major proposal did not remain pending: %+v", state)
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

func TestHostMajorAmendmentReviewSurvivesDetach(t *testing.T) {
	for _, scenario := range []string{"approve", "deny", "stale", "changed-digest"} {
		t.Run(scenario, func(t *testing.T) {
			h, s := executionHostFixture(t)
			before, revision, err := s.load(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			draft := s.Model.(marshalFakeModel).draft
			draft.Plan, err = s.Store.GetPlan(t.Context(), before.PlanID, before.PlanVersion)
			if err != nil {
				t.Fatal(err)
			}
			draft.Plan.Budget.MaxTasks++
			draft.Plan.State = plan.StateReady
			draft.Plan.Routes = map[string]plan.Route{"a": {Provider: "test", Governance: constitution.GovernanceVerified}}
			if err := h.savePendingAmendment(t.Context(), s, "run", "increase task budget", draft, revision); err != nil {
				t.Fatal(err)
			}
			// No execution object or terminal session owns this durable preview.
			snapshot, err := h.Snapshot(t.Context(), control.MarshalExecution{ID: "run"})
			if err != nil || snapshot.MarshalExecution.PendingAmendment == nil {
				t.Fatalf("preview: %+v %v", snapshot, err)
			}
			pending := snapshot.MarshalExecution.PendingAmendment
			if _, err := h.Submit(t.Context(), control.Command{RequestID: "bypass", IdempotencyKey: "bypass", TargetID: "run", Operation: control.MarshalExecute{}}); !errors.Is(err, model.ErrConflict) {
				t.Fatalf("dispatch bypassed pending review: %v", err)
			}
			// A client cannot alter the next reader's review.
			pending.Plan.Budget.MaxTasks = 9999
			snapshot, err = h.Snapshot(t.Context(), control.MarshalExecution{ID: "run"})
			if err != nil || snapshot.MarshalExecution.PendingAmendment.Plan.Budget.MaxTasks == 9999 {
				t.Fatal("preview aliases host state")
			}
			if err := h.Shutdown(t.Context()); err != nil {
				t.Fatal(err)
			}
			h, err = NewExecutionHost(h.runtime)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = h.Shutdown(context.Background()) })
			if err := h.BindMarshal("run", s); err != nil {
				t.Fatal(err)
			}
			snapshot, err = h.Snapshot(t.Context(), control.MarshalExecution{ID: "run"})
			if err != nil || snapshot.MarshalExecution.PendingAmendment.Digest != pending.Digest {
				t.Fatalf("restart lost proposal: %v", err)
			}
			stateDir := t.TempDir()
			if err := os.Chmod(stateDir, 0700); err != nil {
				t.Fatal(err)
			}
			principal, err := auth.LocalOwner(stateDir, h.runtime.ProjectIdentity())
			if err != nil {
				t.Fatal(err)
			}
			local := &LocalControl{runtime: h.runtime, principal: principal}
			op := control.MarshalAmendDecide{Digest: pending.Digest, Approve: scenario != "deny"}
			if scenario == "changed-digest" {
				op.Digest = "other"
			}
			c := control.Command{RequestID: "decision", IdempotencyKey: "decision", ProjectID: h.runtime.ProjectIdentity(), TargetID: "run", ExpectedRevision: revision, Operation: op}
			if _, err := h.Submit(t.Context(), c); !errors.Is(err, authz.ErrDenied) {
				t.Fatalf("anonymous decision: %v", err)
			}
			if scenario == "stale" {
				if err := s.save(t.Context(), "run", before, revision); err != nil {
					t.Fatal(err)
				}
				if _, err := h.Submit(local.Context(t.Context()), c); !errors.Is(err, model.ErrConflict) {
					t.Fatalf("stale: %v", err)
				}
				// A stale proposal can still be discarded at the current run revision.
				current, err := h.Snapshot(t.Context(), control.MarshalExecution{ID: "run"})
				if err != nil {
					t.Fatal(err)
				}
				c.ExpectedRevision = current.MarshalExecution.PendingAmendment.CurrentRevision
				c.Operation = control.MarshalAmendDecide{Digest: pending.Digest, Approve: false}
				if _, err := h.Submit(local.Context(t.Context()), c); err != nil {
					t.Fatalf("discard stale proposal: %v", err)
				}
				deadline := time.Now().Add(10 * time.Second)
				for {
					current, err = h.Snapshot(t.Context(), control.MarshalExecution{ID: "run"})
					if err != nil {
						t.Fatal(err)
					}
					if !current.MarshalExecution.Running {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("discard did not finish")
					}
					time.Sleep(10 * time.Millisecond)
				}
				if current.MarshalExecution.Error != "" || current.MarshalExecution.PendingAmendment != nil {
					t.Fatalf("stale discard: %+v", current.MarshalExecution)
				}
				return
			}
			ctx, cancel := context.WithCancel(local.Context(t.Context()))
			if _, err := h.Submit(ctx, c); err != nil {
				cancel()
				t.Fatal(err)
			}
			cancel()
			var state control.MarshalExecutionState
			deadline := time.Now().Add(10 * time.Second)
			for {
				snapshot, err := h.Snapshot(t.Context(), control.MarshalExecution{ID: "run"})
				if err != nil {
					t.Fatal(err)
				}
				state = snapshot.MarshalExecution
				if !state.Running {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("decision did not finish")
				}
				time.Sleep(10 * time.Millisecond)
			}
			saved, _, err := s.load(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "changed-digest" {
				if state.Error == "" || saved.PlanVersion != before.PlanVersion || state.PendingAmendment == nil {
					t.Fatalf("changed digest applied: %+v", state)
				}
				return
			}
			if state.Error != "" || state.PendingAmendment != nil {
				t.Fatalf("decision: %+v", state)
			}
			if scenario == "approve" && (saved.PlanVersion <= before.PlanVersion || saved.State != marshal.Drafting) {
				t.Fatalf("accepted proposal was not awaiting plan approval: %+v", saved)
			}
			if scenario == "deny" && (saved.PlanVersion != before.PlanVersion || saved.State != before.State) {
				t.Fatal("denial changed run")
			}
			if _, err := h.Submit(local.Context(t.Context()), c); err != nil {
				t.Fatalf("replay: %v", err)
			}
			after, _, _ := s.load(t.Context(), "run")
			if after.PlanVersion != saved.PlanVersion {
				t.Fatal("replay applied twice")
			}
		})
	}
}
