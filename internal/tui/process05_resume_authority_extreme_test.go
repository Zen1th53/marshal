//go:build linux && !governed

package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
)

// TestProcess05AuthenticatedResumeCompletesHeldAuthorityApplication was
// retired: it had the Marshal answer the run's resume question over MCP and
// checked that answer's application under held authority. Since 0.9.2
// (CHANGELOG "One Stop, one Continue": "Type `continue` or press **Continue**
// to pick it up") resuming is the owner's own step, and since 0.9.5 a bound
// parallel Process 05 run continues only through the owner's continuation
// card, so the Marshal is never asked to resume a run. The held-lease fences
// it also touched are kept by the two tests below.

func TestProcess05HeldLeaseProofExpiresAndCannotCrossWorkspace(t *testing.T) {
	w, lease, cfg := liveMCPFixture(t)
	submitMCP(t, cfg, `{"submission_id":"held-scope","proposal":{"action":"setting","key":"rework-limit","value":"3"}}`)
	requests := w.permissions.queue.Take(false)
	if len(requests) != 1 {
		t.Fatal("missing protected canonical request")
	}
	finish, err := w.beginProposalMCPApply(requests[0])
	if err != nil {
		t.Fatal(err)
	}
	ctx, expire := w.privateProposalMCPApplyContext(t.Context(), requests[0])
	defer finish(false, nil)
	defer expire()
	launch, owner, provider, live := w.privateProcess05ResumeLease(ctx)
	if !live || launch != lease.id || owner != lease.owner || provider != lease.provider {
		t.Fatal("held proof changed native launch authority")
	}
	foreign := &Workspace{}
	if _, _, _, live := foreign.privateProcess05ResumeLease(ctx); live {
		t.Fatal("held proof crossed workspace authority")
	}
	lease.revoked = true
	if _, _, _, live := w.privateProcess05ResumeLease(ctx); live {
		t.Fatal("held proof admitted stale native lease")
	}
	lease.revoked = false
	expire()
	if _, _, _, live := w.privateProcess05ResumeLease(ctx); live {
		t.Fatal("completed context retained held authority")
	}
	unbound, release := w.privateProposalMCPApplyContext(t.Context(), permission.Request{})
	release()
	if unbound != t.Context() {
		t.Fatal("unbound application minted held authority")
	}
}

func TestProcess05HeldLeaseBorrowFencesCompletionAndRevocation(t *testing.T) {
	w, lease, cfg := liveMCPFixture(t)
	// v0.9.2: an unchanged or tighter setting applies at once; a raise waits
	// for the owner and so holds a protected canonical request.
	submitMCP(t, cfg, `{"submission_id":"borrow-fence","proposal":{"action":"setting","key":"rework-limit","value":"3"}}`)
	requests := w.permissions.queue.Take(false)
	if len(requests) != 1 {
		t.Fatal("missing protected canonical request")
	}
	finish, err := w.beginProposalMCPApply(requests[0])
	if err != nil {
		t.Fatal(err)
	}
	ctx, expire := w.privateProposalMCPApplyContext(t.Context(), requests[0])
	proof := ctx.Value(privateHeldProposalLeaseKey{}).(*privateHeldProposalLease)
	// Stop the borrower inside real lease validation, after it owns the proof.
	w.chat.mu.Lock()
	borrowed := make(chan bool, 1)
	go func() { _, _, _, live := w.privateProcess05ResumeLease(ctx); borrowed <- live }()
	deadline := time.Now().Add(3 * time.Second)
	acquired := false
	for time.Now().Before(deadline) {
		if proof.mu.TryLock() {
			proof.mu.Unlock()
			time.Sleep(time.Millisecond)
		} else {
			acquired = true
			break
		}
	}
	if !acquired {
		w.chat.mu.Unlock()
		expire()
		_ = finish(false, nil)
		t.Fatal("borrow did not reach lease validation barrier")
	}
	finished := make(chan error, 1)
	go func() { expire(); finished <- finish(false, nil) }()
	revoked := make(chan struct{})
	go func() { w.revokeProposalLease(lease); close(revoked) }()
	select {
	case <-finished:
		w.chat.mu.Unlock()
		t.Fatal("application unlocked authority before retained-context borrow finished")
	case <-revoked:
		w.chat.mu.Unlock()
		t.Fatal("revocation raced a held lease borrow")
	case <-time.After(20 * time.Millisecond):
	}
	w.chat.mu.Unlock()
	if !<-borrowed {
		t.Fatal("live guarded borrow lost its exact lease")
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	<-revoked
	if _, _, _, live := w.privateProcess05ResumeLease(ctx); live {
		t.Fatal("retained completed context regained native authority")
	}
}

// One question per approval: queueing the same approve-task again (the run's
// state revision moved while the first waited) used to ask the Marshal
// twice, and its second answer expired as "turned down".
func TestProcess05ApprovalAskedOnce(t *testing.T) {
	w, original := process05QuestionFrontierFixture(t, false, false)
	if len(original) == 0 {
		t.Fatal("no approval questions")
	}
	id := strings.TrimPrefix(original[0].Object, "/marshal approve-task ")
	m := w.marshalSession()
	m.mu.Lock()
	service, runID := m.service, m.runID
	m.mu.Unlock()
	for range 2 {
		if err := w.queueMarshalRunProposal(marshalProposal{action: "approve-task", id: id, who: "MARSHAL runtime"}); err != nil {
			t.Fatal(err)
		}
		// The run is saved again (its pause, say): a new state revision.
		record, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, runID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, runID, record.Value, record.Revision); err != nil {
			t.Fatal(err)
		}
	}
	asked := 0
	for _, req := range w.permissions.queue.Take(false) {
		if req.Object == "/marshal approve-task "+id {
			asked++
		}
	}
	if asked != 1 {
		t.Fatalf("approval %s asked %d times, want once", id, asked)
	}
}

// The Marshal's answer is applied although the run's state revision moved
// after the question was asked (the pause notice is saved right after it).
// v0.7.5 Kubernetes trial: every "decide allow" was refused as "Marshal
// proposal expired" until the approval timed out, and no task started.
func TestProcess05ApprovalAppliedAfterTheRevisionMoved(t *testing.T) {
	w, original := process05QuestionFrontierFixture(t, false, false)
	cfg := bindWorkspaceMCP(t, w)
	approvalID := strings.TrimPrefix(original[0].Object, "/marshal approve-task ")
	if err := w.queueMarshalRunProposal(marshalProposal{action: "approve-task", id: approvalID, who: "MARSHAL runtime"}); err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	service, runID := m.service, m.runID
	m.mu.Unlock()
	// Several saves while the question waits: a large repository moves
	// the revision many times before the Marshal answers.
	for range 3 {
		record, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, runID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, runID, record.Value, record.Revision); err != nil {
			t.Fatal(err)
		}
	}
	questions := w.permissions.queue.Take(false)
	if len(questions) != 1 {
		t.Fatalf("questions = %d", len(questions))
	}
	ctx := context.WithValue(t.Context(), privateDecisionRegistrationKey{}, true)
	w.routeBuildPermission(ctx, questions[0])
	id := ""
	w.permissions.mu.Lock()
	for candidate, p := range w.permissions.build.pending {
		if p.request.Key() == questions[0].Key() {
			id = candidate
		}
	}
	w.permissions.mu.Unlock()
	if id == "" {
		var keys []string
		w.permissions.mu.Lock()
		for k, p := range w.permissions.build.pending {
			keys = append(keys, k+" "+p.request.Key())
		}
		w.permissions.mu.Unlock()
		t.Fatalf("question missing: %s; pending %v; answer %q", questions[0].Key(), keys, w.state.LastOutput)
	}
	submitMCP(t, cfg, fmt.Sprintf(`{"submission_id":"moved-0","proposal":{"action":"decide","id":%q,"allow":true,"reason":"fixture"}}`, id))
	w.routeBuildPermission(ctx, questions[0])
	if _, err := w.store.AppliedMCPTransportReview(t.Context(), w.projectID, approvalID); err != nil {
		t.Fatalf("the Marshal's answer was not applied after the revision moved: %v", err)
	}
	// A plan of another version is not approved by an old question.
	if approvalStillOpen("1:4", 2, func() bool { return true }) || approvalStillOpen("2:4:abc", 2, func() bool { return true }) || approvalStillOpen("2:4", 2, func() bool { return false }) {
		t.Fatal("a stale question for another plan version or a decided approval was applied")
	}
}

// The same through the application of a decided question (a task approval
// that is not a provider transport goes this way): an older revision of
// the same plan version is no reason to call the answer expired.
func TestApproveTaskAppliesAtTheCurrentRevision(t *testing.T) {
	w, original := process05QuestionFrontierFixture(t, false, false)
	approvalID := strings.TrimPrefix(original[0].Object, "/marshal approve-task ")
	if err := w.queueMarshalRunProposal(marshalProposal{action: "approve-task", id: approvalID, who: "MARSHAL runtime"}); err != nil {
		t.Fatal(err)
	}
	questions := w.permissions.queue.Take(false)
	if len(questions) != 1 {
		t.Fatalf("questions = %d", len(questions))
	}
	m := w.marshalSession()
	m.mu.Lock()
	service, runID := m.service, m.runID
	m.mu.Unlock()
	record, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, runID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, runID, record.Value, record.Revision); err != nil {
		t.Fatal(err)
	}
	err = w.applyMarshalProposal(t.Context(), questions[0])
	if err != nil && strings.Contains(err.Error(), "expired") {
		t.Fatalf("the answer was refused as expired after the revision moved: %v", err)
	}
	a, gerr := w.runtime.Execution().Engine().ApprovalManager().GetApproval(approvalID)
	if gerr != nil || a.Status == "EXPIRED" {
		t.Fatalf("approval %s: %+v %v (apply: %v)", approvalID, a.Status, gerr, err)
	}
}

// In Auto the run continues by itself once the Marshal's approval is
// applied: "When the Marshal has decided, press Enter" left it paused.
// Manual keeps its own resume step.
func TestAutoRunContinuesAfterTheMarshalsApproval(t *testing.T) {
	w, _ := process05QuestionFrontierFixture(t, false, false)
	m := w.marshalSession()
	m.mu.Lock()
	service, runID := m.service, m.runID
	m.mu.Unlock()
	resumed := 0
	old := approvalResume
	approvalResume = func(*Workspace, context.Context) (string, error) { resumed++; return "", nil }
	defer func() { approvalResume = old }()
	// Since v0.9.5 (36efb65d) a bound parallel Process05 run continues only
	// through the owner's continuation card; any other Auto run continues by
	// itself.
	parallel := false
	setPause := func(code string) {
		record, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, runID)
		if err != nil {
			t.Fatal(err)
		}
		record.Value.Pause = &marshal.Pause{Code: code, Reason: "fixture"}
		record.Value.Process05Parallel = parallel
		if _, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, runID, record.Value, record.Revision); err != nil {
			t.Fatal(err)
		}
	}
	setPause(marshal.CodeApprovalWait)
	w.resumeAfterMarshalApproval(t.Context(), service, runID)
	if resumed != 1 {
		t.Fatalf("Auto run paused for the approval was resumed %d times, want 1", resumed)
	}
	parallel = true
	setPause(marshal.CodeApprovalWait)
	w.resumeAfterMarshalApproval(t.Context(), service, runID)
	if resumed != 1 {
		t.Fatal("a bound parallel run continued without the owner's continuation card")
	}
	parallel = false
	setPause(marshal.CodeBudget)
	w.resumeAfterMarshalApproval(t.Context(), service, runID)
	if resumed != 1 {
		t.Fatal("a run paused for another reason was resumed")
	}
}

// The Marshal's answer to a task's approval resumes the run as its own step,
// the owner's answer to the same card as the owner's.
func TestResumeAfterAnApprovalKnowsWhoApproved(t *testing.T) {
	for source, automatic := range map[string]bool{"marshal": true, "operator inbox": false} {
		t.Run(source, func(t *testing.T) {
			w, _ := process05QuestionFrontierFixture(t, false, false)
			m := w.marshalSession()
			m.mu.Lock()
			service, runID := m.service, m.runID
			m.mu.Unlock()
			// Without parallel lanes the question belongs to the main execution.
			engine := w.runtime.Execution().Engine()
			parent, err := engine.GetRun(t.Context(), "parent-four-questions")
			if err != nil {
				t.Fatal(err)
			}
			approval, err := engine.ApprovalManager().RequestApproval(execution.ApprovalRequest{RunID: parent.RunID, TaskID: "task-0", PlanID: parent.PlanID, PlanVersion: parent.PlanVersion, OperationType: "PROVIDER_TRANSPORT", TargetResource: "chatgpt.com:443", Scope: "fixture", TTL: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			task := parent.Tasks["task-0"]
			task.State, task.ApprovalID = execution.TaskNeedsApproval, approval.ApprovalID
			parent.Tasks["task-0"], parent.State = task, execution.RunNeedsApproval
			if err := engine.RunStore().UpdateRun(t.Context(), parent); err != nil {
				t.Fatal(err)
			}
			record, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, runID)
			if err != nil {
				t.Fatal(err)
			}
			record.Value.Pause = &marshal.Pause{Code: marshal.CodeApprovalWait, Reason: "fixture"}
			record.Value.Process05Parallel = false
			if _, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, runID, record.Value, record.Revision); err != nil {
				t.Fatal(err)
			}
			if err := w.queueMarshalRunProposal(marshalProposal{action: "approve-task", id: approval.ApprovalID, who: "MARSHAL runtime"}); err != nil {
				t.Fatal(err)
			}
			questions := w.permissions.queue.Take(false)
			if len(questions) != 1 {
				t.Fatalf("questions = %d", len(questions))
			}
			var resumed []bool
			old := approvalResume
			approvalResume = func(_ *Workspace, ctx context.Context) (string, error) {
				resumed = append(resumed, isAutomaticProposalContext(ctx))
				return "", nil
			}
			defer func() { approvalResume = old }()
			if err := w.decidePermission(t.Context(), questions[0], true, source); err != nil {
				t.Fatal(err)
			}
			if len(resumed) != 1 || resumed[0] != automatic {
				t.Fatalf("resumed as an automatic step: %v, want [%v]", resumed, automatic)
			}
		})
	}
}
