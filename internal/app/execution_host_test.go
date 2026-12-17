package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

func executionHostFixture(t *testing.T) (*ExecutionHost, *MarshalService) {
	t.Helper()
	s, _ := marshalUserCloseFixture(t, 1)
	lock, err := acquireRuntimeOwner(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	r := &Runtime{store: s.Store, ownerLock: lock}
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Shutdown(context.Background()) })
	if _, err = s.StartPlanning(t.Context(), "run", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Approve(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}
	if err = h.BindMarshal("run", s); err != nil {
		t.Fatal(err)
	}
	return h, s
}
func awaitHostExecution(t *testing.T, h control.Client, running bool) control.MarshalExecutionState {
	t.Helper()
	deadline := time.After(15 * time.Second)
	sub, err := h.Subscribe(t.Context(), control.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	for {
		snap, err := h.Snapshot(t.Context(), control.MarshalExecution{ID: "run"})
		if err == nil && snap.MarshalExecution.Running == running && snap.MarshalExecution.Run.ExecutionID != "" {
			return snap.MarshalExecution
		}
		select {
		case <-sub.Events():
		case <-deadline:
			t.Fatal("execution did not reach expected state")
		}
	}
}
func TestExecutionHostDetachAndDuplicateAdmission(t *testing.T) {
	testExecutionHostDetachAndDuplicateAdmission(t, control.MarshalExecute{})
}

func TestExecutionHostResumeSurvivesDetach(t *testing.T) {
	testExecutionHostDetachAndDuplicateAdmission(t, control.MarshalResume{})
}

func testExecutionHostDetachAndDuplicateAdmission(t *testing.T, operation control.Operation) {
	t.Helper()
	h, s := executionHostFixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		calls.Add(1)
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return nil, os.WriteFile(filepath.Join(req.Worktree, "a.txt"), []byte("done\n"), 0600)
	}}
	clientCtx, cancel := context.WithCancel(context.Background())
	sub, err := h.Subscribe(clientCtx, control.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	command := control.Command{RequestID: "start", IdempotencyKey: "start", TargetID: "run", Operation: operation}
	receipt, err := h.Submit(clientCtx, command)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(15 * time.Second):
		t.Fatal("worker did not start")
	}
	before := awaitHostExecution(t, h, true)
	cancel()
	sub.Close()
	if again, err := h.Submit(t.Context(), command); err != nil || again != receipt {
		t.Fatalf("duplicate receipt: %+v %v", again, err)
	}
	command.RequestID = "replacement"
	command.IdempotencyKey = "replacement"
	if again, err := h.Submit(t.Context(), command); err != nil || again.RequestID != receipt.RequestID {
		t.Fatalf("replacement admission: %+v %v", again, err)
	}
	after := awaitHostExecution(t, h, true)
	if before.Run.ExecutionID != after.Run.ExecutionID {
		t.Fatal("detach replaced execution")
	}
	// Client mutation cannot change host observations.
	after.Run.Tasks[0].Title = "mutated"
	if got := awaitHostExecution(t, h, true); got.Run.Tasks[0].Title == "mutated" {
		t.Fatal("snapshot aliases host")
	}
	close(release)
	// Since ab72dd55 a store-only service bound to the host publishes its
	// Auto Deliver card on the host's own queue and waits there (v0.9.1:
	// delivery is the owner's step). The owner answers it after the detach.
	delivered := false
	if run, err := s.Snapshot(t.Context(), "run"); err == nil && OwnerDeliveryRequired(run) {
		answerHostDeliveryCard(t, h, "run")
		delivered = true
	}
	final := awaitHostExecution(t, h, false)
	if final.Error != "" {
		t.Fatal(final.Error)
	}
	if delivered && final.Run.State != marshal.Closed {
		t.Fatalf("expected the owner's delivery to close the run: %+v", final)
	}
	saved, err := s.Snapshot(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved, final.Run) {
		t.Fatal("host final observation differs from saved run")
	}
	if calls.Load() != 1 || final.Run.ExecutionID != before.Run.ExecutionID {
		t.Fatalf("dispatches=%d execution=%s", calls.Load(), final.Run.ExecutionID)
	}

	if err := h.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	replacement, err := NewExecutionHost(h.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Shutdown(context.Background())
	durable, err := replacement.Receipt(t.Context(), "start")
	if err != nil || durable.State != control.Completed {
		t.Fatalf("durable receipt: %+v %v", durable, err)
	}
	command.RequestID = "start"
	command.IdempotencyKey = "start"
	if replay, err := replacement.Submit(t.Context(), command); err != nil || replay != durable {
		t.Fatalf("durable replay: %+v %v", replay, err)
	}
	if calls.Load() != 1 {
		t.Fatal("receipt replay dispatched a worker")
	}
}
func TestExecutionHostStopDuringExecute(t *testing.T) {
	h, s := executionHostFixture(t)
	started := make(chan struct{})
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(ctx context.Context, _ driver.Request) ([]marshal.CommandRecord, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	_, err := h.Submit(t.Context(), control.Command{RequestID: "start", IdempotencyKey: "start", TargetID: "run", Operation: control.MarshalExecute{}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(15 * time.Second):
		t.Fatal("worker did not start")
	}
	_, err = h.Submit(t.Context(), control.Command{RequestID: "stop", IdempotencyKey: "stop", TargetID: "run", Operation: control.MarshalStop{}})
	if err != nil {
		t.Fatal(err)
	}
	state := awaitHostExecution(t, h, false)
	if state.Error == "" {
		t.Fatal("stop was not reported")
	}
}
func TestExecutionHostRequiresLifecycleOwnership(t *testing.T) {
	if _, err := NewExecutionHost(&Runtime{}); !errors.Is(err, ErrRuntimeOwned) {
		t.Fatalf("nonowner: %v", err)
	}
	h, _ := executionHostFixture(t)
	if _, err := NewExecutionHost(h.runtime); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("duplicate host: %v", err)
	}
	if err := h.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Submit(t.Context(), control.Command{RequestID: "start", IdempotencyKey: "start", TargetID: "run", Operation: control.MarshalExecute{}}); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("shutdown admission: %v", err)
	}
	if _, err := h.Receipt(t.Context(), "missing"); !errors.Is(err, model.ErrNotFound) {
		t.Fatal(err)
	}
}

type blockingHostPlanner struct {
	MarshalModel
	started chan struct{}
	release chan struct{}
}

func (p blockingHostPlanner) Draft(ctx context.Context, goal string) (MarshalDraft, error) {
	close(p.started)
	select {
	case <-ctx.Done():
		return MarshalDraft{}, ctx.Err()
	case <-p.release:
		return p.MarshalModel.Draft(ctx, goal)
	}
}

func TestExecutionHostPlanningSurvivesDetach(t *testing.T) {
	h, s := executionHostFixture(t)
	fake := s.Model.(marshalFakeModel)
	fake.draft.Plan.ID = "PLAN-detached"
	planner := blockingHostPlanner{MarshalModel: fake, started: make(chan struct{}), release: make(chan struct{})}
	s.Model = planner
	t.Cleanup(func() {
		select {
		case <-planner.release:
		default:
			close(planner.release)
		}
	})
	if err := h.BindMarshal("new-plan", s); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	command := control.Command{RequestID: "planning", IdempotencyKey: "planning", TargetID: "new-plan", Operation: control.MarshalPlan{Goal: "write file"}}
	receipt, err := h.Submit(ctx, command)
	if err != nil || receipt.State != control.Accepted {
		t.Fatalf("admission: %+v %v", receipt, err)
	}
	select {
	case <-planner.started:
	case <-time.After(10 * time.Second):
		t.Fatal("planner did not start")
	}
	cancel()
	if duplicate, err := h.Submit(t.Context(), command); err != nil || duplicate != receipt {
		t.Fatalf("duplicate: %+v %v", duplicate, err)
	}
	changed := command
	changed.Operation = control.MarshalPlan{Goal: "different goal"}
	if _, err := h.Submit(t.Context(), changed); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("changed goal accepted: %v", err)
	}
	close(planner.release)
	sub, err := h.Subscribe(t.Context(), control.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	deadline := time.After(15 * time.Second)
	for {
		snapshot, err := h.Snapshot(t.Context(), control.MarshalExecution{ID: "new-plan"})
		if err != nil {
			t.Fatal(err)
		}
		if !snapshot.MarshalExecution.Running {
			state := snapshot.MarshalExecution
			if state.Error != "" || state.Run.State != marshal.Drafting || len(state.Run.Tasks) != 1 {
				t.Fatalf("planning after detach: %+v", state)
			}
			return
		}
		select {
		case <-sub.Events():
		case <-deadline:
			t.Fatal("planning did not complete")
		}
	}
}

func TestExecutionHostPlanApprovalRequiresReviewedOwnerAndSurvivesDetach(t *testing.T) {
	h, s := executionHostFixture(t)
	fake := s.Model.(marshalFakeModel)
	fake.draft.Plan.ID = "PLAN-host-approval"
	s.Model = fake
	if _, err := s.StartPlanning(t.Context(), "approval-run", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if err := h.BindMarshal("approval-run", s); err != nil {
		t.Fatal(err)
	}
	reviewed, err := s.PlanApprovalSnapshot(t.Context(), "approval-run")
	if err != nil {
		t.Fatal(err)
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
	command := control.Command{RequestID: "approve-host", IdempotencyKey: "approve-host", ProjectID: h.runtime.ProjectIdentity(), TargetID: "approval-run", Operation: control.MarshalApprove{Reviewed: reviewed}}
	if _, err := h.Submit(t.Context(), command); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("anonymous approval: %v", err)
	}
	stale := command
	stale.RequestID, stale.IdempotencyKey = "stale-approval", "stale-approval"
	staleReview := reviewed
	staleReview.TargetRef = "refs/heads/other"
	stale.Operation = control.MarshalApprove{Reviewed: staleReview}
	if _, err := h.Submit(local.Context(t.Context()), stale); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		snapshot, err := h.Snapshot(t.Context(), control.MarshalExecution{ID: "approval-run"})
		if err != nil {
			t.Fatal(err)
		}
		if !snapshot.MarshalExecution.Running {
			if snapshot.MarshalExecution.Error == "" || snapshot.MarshalExecution.Run.State != marshal.Drafting {
				t.Fatalf("stale review changed the draft: %+v", snapshot.MarshalExecution)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stale approval did not settle")
		}
		time.Sleep(10 * time.Millisecond)
	}
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, errors.New("fixture stops after proving dispatch")
	}}
	ctx, cancel := context.WithCancel(local.Context(t.Context()))
	defer cancel()
	receipt, err := h.Submit(ctx, command)
	if err != nil || receipt.State != control.Accepted {
		t.Fatalf("approval admission: %+v %v", receipt, err)
	}
	cancel()
	select {
	case <-started:
	case <-time.After(15 * time.Second):
		snapshot, _ := h.Snapshot(t.Context(), control.MarshalExecution{ID: "approval-run"})
		t.Fatalf("approved execution did not survive detach: %+v", snapshot.MarshalExecution)
	}
	if again, err := h.Submit(local.Context(t.Context()), command); err != nil || again != receipt {
		t.Fatalf("duplicate approval: %+v %v", again, err)
	}
	changed := command
	reviewed.TargetRef = "changed"
	changed.Operation = control.MarshalApprove{Reviewed: reviewed}
	if _, err := h.Submit(local.Context(t.Context()), changed); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("changed approval replay: %v", err)
	}
}

func TestExecutionHostUsePlanReportsBindingFailure(t *testing.T) {
	h, s := executionHostFixture(t)
	if err := h.BindMarshal("canonical-start", s); err != nil {
		t.Fatal(err)
	}
	command := control.Command{RequestID: "use-plan", IdempotencyKey: "use-plan", TargetID: "canonical-start", Operation: control.MarshalUsePlan{}}
	receipt, err := h.Submit(t.Context(), command)
	if err != nil || receipt.State != control.Accepted {
		t.Fatalf("start admission: %+v %v", receipt, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		snapshot, err := h.Snapshot(t.Context(), control.MarshalExecution{ID: "canonical-start"})
		if err != nil {
			t.Fatal(err)
		}
		if !snapshot.MarshalExecution.Running {
			if snapshot.MarshalExecution.Error == "" {
				t.Fatal("missing confirmed canonical plan was accepted")
			}
			if _, err := s.Snapshot(t.Context(), "canonical-start"); !errors.Is(err, model.ErrNotFound) {
				t.Fatalf("failed binding created a run: %v", err)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("start did not settle")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestExecutionHostCloseRequiresOwnerAndRevisionAndSurvivesDetach(t *testing.T) {
	h, s := executionHostFixture(t)
	run, err := executeToDelivery(t, s, t.Context(), "run", marshalBrief, nil)
	if err != nil || run.State != marshal.Verifying {
		t.Fatalf("execute: %s %v", run.State, err)
	}
	record, err := s.Store.GetMarshalRun(t.Context(), s.ProjectID, "run")
	if err != nil {
		t.Fatal(err)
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
	command := control.Command{RequestID: "close-host", IdempotencyKey: "close-host", ProjectID: h.runtime.ProjectIdentity(), TargetID: "run", ExpectedRevision: record.Revision, Operation: control.MarshalClose{}}
	if _, err := h.Submit(t.Context(), command); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("anonymous close: %v", err)
	}
	stale := command
	stale.ExpectedRevision++
	if _, err := h.Submit(local.Context(t.Context()), stale); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("stale close: %v", err)
	}
	unbound := command
	unbound.ExpectedRevision = 0
	if _, err := h.Submit(local.Context(t.Context()), unbound); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("unbound close: %v", err)
	}
	ctx, cancel := context.WithCancel(local.Context(t.Context()))
	defer cancel()
	var cardOwner context.Context
	if OwnerDeliveryRequired(run) {
		if _, err := h.Submit(ctx, command); !errors.Is(err, ErrOwnerDeliveryRequired) {
			t.Fatalf("host bypassed owner card: %v", err)
		}
		// Resume execution at verification. Detach before the owner answers.
		// Bind the owner's runtime so the card is published where the owner
		// can answer it (a store-only service would use the host's queue).
		s.runtime, cardOwner = deliveryOwner(t, s)
		if err := h.BindMarshal("run", s); err != nil {
			t.Fatal(err)
		}
		command.RequestID, command.IdempotencyKey = "deliver-host", "deliver-host"
		command.Operation = control.MarshalExecute{}
	}
	if _, err := h.Submit(ctx, command); err != nil {
		t.Fatal(err)
	}
	cancel()
	if cardOwner != nil {
		deadline := time.Now().Add(15 * time.Second)
		for {
			if card, confirmed := s.runtime.OwnerDeliveryStatus("run"); card.RunID == "run" && !confirmed {
				if err := s.runtime.ConfirmOwnerDelivery(cardOwner, card, "owner after detach"); err != nil {
					t.Fatal(err)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("no delivery card after detach")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	state := awaitHostExecution(t, h, false)
	if state.Error != "" || state.Run.State != marshal.Closed {
		t.Fatalf("close after detach: %+v", state)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		receipt, err := h.Receipt(t.Context(), command.RequestID)
		if err != nil {
			t.Fatal(err)
		}
		if receipt.State == control.Completed {
			break
		}
		if receipt.State == control.Failed || time.Now().After(deadline) {
			t.Fatalf("close receipt: %+v", receipt)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := h.Submit(local.Context(t.Context()), command); err != nil {
		t.Fatalf("duplicate close: %v", err)
	}
}

func TestExecutionHostStandingDeliverySurvivesDetach(t *testing.T) {
	h, s := executionHostFixture(t)
	run, rev, err := s.load(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	run.Settings.AcceptanceMode = marshal.AcceptMarshal
	run.CloseAuthorization = nil
	if err := s.save(t.Context(), "run", run, rev); err != nil {
		t.Fatal(err)
	}
	_, rev, err = s.load(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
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
	command := control.Command{RequestID: "standing-delivery", IdempotencyKey: "standing-delivery", ProjectID: h.runtime.ProjectIdentity(), TargetID: "run", ExpectedRevision: rev, Operation: control.MarshalAuthorizeDelivery{Digest: run.ApprovalScopeDigest}}
	if _, err := h.Submit(t.Context(), command); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("anonymous authorization: %v", err)
	}
	stale := command
	stale.ExpectedRevision--
	if _, err := h.Submit(local.Context(t.Context()), stale); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("stale authorization: %v", err)
	}
	// v0.9.1: an Auto run has no standing delivery; only the owner's Deliver
	// card delivers it, so the host refuses the standing authorization.
	if OwnerDeliveryRequired(run) {
		before := marshalGit(t, s.Repository, "rev-parse", "refs/heads/main")
		if _, err := h.Submit(local.Context(t.Context()), command); !errors.Is(err, ErrOwnerDeliveryRequired) {
			t.Fatalf("standing delivery admitted for an Auto run: %v", err)
		}
		if got := marshalGit(t, s.Repository, "rev-parse", "refs/heads/main"); got != before {
			t.Fatal("a refused standing delivery moved main")
		}
		return
	}
	started, release := make(chan struct{}), make(chan struct{})
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return nil, os.WriteFile(filepath.Join(req.Worktree, "a.txt"), []byte("done\n"), 0600)
	}}
	clientCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sub, err := h.Subscribe(clientCtx, control.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	marshalGit(t, s.Repository, "checkout", "--detach")
	before := marshalGit(t, s.Repository, "rev-parse", "refs/heads/main")
	receipt, err := h.Submit(local.Context(clientCtx), command)
	if err != nil || receipt.State != control.Accepted {
		t.Fatalf("authorization admission: %+v %v", receipt, err)
	}
	select {
	case <-started:
	case <-time.After(15 * time.Second):
		t.Fatal("authorized execution did not start")
	}
	cancel()
	sub.Close()
	close(release)
	final := awaitHostExecution(t, h, false)
	if final.Error != "" || final.Run.State != marshal.Closed || !final.Run.ValidCloseAuthorization() {
		t.Fatalf("detached delivery: %+v", final)
	}
	if got := marshalGit(t, s.Repository, "rev-parse", "refs/heads/main"); got == before || got != deliveredCommit(t, s, "run") {
		t.Fatal("standing delivery did not advance the target")
	}
	changed := command
	changed.Operation = control.MarshalAuthorizeDelivery{Digest: "changed-scope"}
	if _, err := h.Submit(local.Context(t.Context()), changed); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("changed replay: %v", err)
	}
	if _, err := h.Submit(t.Context(), command); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("anonymous replay: %v", err)
	}
}

// answerHostDeliveryCard answers the Deliver card a host-bound, store-only
// service published on the host's queue. The fixture runtime has no project
// row for the audited owner decision (see deliveryOwner), so the owner's
// confirmation is recorded on the card itself; the authority checks of
// ConfirmOwnerDelivery are tested with a full runtime elsewhere.
func answerHostDeliveryCard(t *testing.T, h *ExecutionHost, runID string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if value, ok := h.runtime.ownerDeliveries.Load(runID); ok {
			pending := value.(*pendingOwnerDelivery)
			pending.mu.Lock()
			if pending.actor == "" {
				pending.actor = "fixture-owner"
				close(pending.ready)
			}
			pending.mu.Unlock()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no delivery card on the host")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
