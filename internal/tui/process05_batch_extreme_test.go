//go:build linux && !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// Real queue/router + durable approval objects + a chat with no provider.
// This is model-free UI qualification, not a fabricated native approval.
func TestProcess05SamePollTransportQuestionsReachOneNativeTurn(t *testing.T) {
	w, requests := process05QuestionFixture(t)
	chat := openedChat(t, w)
	for _, req := range requests {
		w.queuePermission(req)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { w.runPermissionQueue(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		w.permissions.mu.Lock()
		delivered := 0
		for _, p := range w.permissions.build.pending {
			if p.delivered {
				delivered++
			}
		}
		w.permissions.mu.Unlock()
		if delivered == 4 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.permissions.mu.Lock()
	var ids []string
	for id, p := range w.permissions.build.pending {
		if !p.delivered {
			w.permissions.mu.Unlock()
			t.Fatalf("same-poll question %s was stranded behind first native turn", id)
		}
		if p.answer != nil {
			w.permissions.mu.Unlock()
			t.Fatal("question presentation manufactured decision")
		}
		ids = append(ids, id)
	}
	w.permissions.mu.Unlock()
	if len(ids) != 4 {
		t.Fatalf("original individually pending questions=%d", len(ids))
	}

	sent := chat.texts()
	if len(sent) != 1 {
		t.Fatalf("expected one message, got %q", sent)
	}
	payload := sent[0]
	for _, id := range ids {
		if !strings.Contains(payload, id) {
			t.Fatal("batch omitted original individual decision id")
		}
	}
}

// Production OpenTaskLane establishes every parent/child task binding. Approval
// objects are model-free fixture requests; no provider or native turn starts.
func process05QuestionFixture(t *testing.T) (*Workspace, []permission.Request) {
	t.Helper()
	return process05QuestionFrontierFixture(t, false, false)
}
func process05QuestionFrontierFixture(t *testing.T, missingWait, blocked bool, reviewOptions ...process05ReviewFixtureOptions) (*Workspace, []permission.Request) {
	t.Helper()
	w := startupCodexDecisionWorkspace(t)
	stubRoleModels(t, w, "codex")
	rt := w.runtime
	ctx := t.Context()
	goal := model.GoalContract{ID: "GOAL-four-questions", SessionID: w.sessionID, ProjectID: rt.ProjectIdentity(), Revision: 1, OriginalRequest: "bounded fixture", DesiredOutcome: "bounded fixture", Confirmation: model.ConfirmationApproved, ConstitutionVersion: constitution.Current.String(), Risk: model.R1, AuthoritySource: "fixture"}
	var review process05ReviewFixtureOptions
	if len(reviewOptions) > 0 {
		review = reviewOptions[0]
		goal.Constraints = review.constraints
		goal.DoNotDo = review.doNotDo
	}
	if err := rt.Store().SaveGoalContract(ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	e := rt.Execution().Engine()
	parent := execution.ExecutionRun{RunID: "parent-four-questions", ProjectID: projectid.ID(rt.ProjectIdentity()), SessionID: w.sessionID, GoalID: goal.ID, GoalRevision: 1, PlanID: "PLAN-four", PlanVersion: 2, Mode: plan.ModeUltra, Delivery: execution.DeliveryPreserveBranch, BaseCommit: "fixture-base", State: execution.RunReady, Tasks: map[string]execution.TaskExecution{}, Provenance: execution.RunProvenance{RepoRoot: rt.ProjectRoot()}}
	parent.StartedAt = review.started
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("task-%d", i)
		parent.Tasks[id] = execution.TaskExecution{RunID: parent.RunID, TaskID: id, CanonicalTaskID: fmt.Sprintf("TASK-fixture-%d", i), State: execution.TaskPending, AssignedHarness: "codex", AssignedModel: "gpt-6.2-sol", TargetFiles: []string{fmt.Sprintf("marker-%d.txt", i)}}
	}
	if blocked {
		task := parent.Tasks["task-3"]
		task.Dependencies = []string{"task-0"}
		parent.Tasks["task-3"] = task
	}
	if err := e.RunStore().CreateRun(ctx, parent); err != nil {
		t.Fatal(err)
	}
	service := rt.Marshal()
	run := marshal.Run{PlanID: parent.PlanID, PlanVersion: 2, Process05Bound: true, Process05Parallel: true, BaseCommit: parent.BaseCommit, Repository: rt.ProjectRoot(), Settings: marshal.DefaultSettings(), State: marshal.AwaitingUser}
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("task-%d", i)
		if missingWait && i == 3 {
			future := marshal.Task{PlanTaskID: id, Worker: "codex", Mode: marshal.Governed, State: marshal.Queued, BaseCommit: parent.BaseCommit}
			if blocked {
				future.DependsOn = []string{"task-0"}
			}
			run.Tasks = append(run.Tasks, future)
			continue
		}
		lane, err := e.OpenTaskLane(ctx, parent.RunID, id, parent.BaseCommit)
		if err != nil {
			t.Fatal(err)
		}
		ttl := time.Minute
		if review.ttl != 0 {
			ttl = review.ttl
		}
		a, err := e.ApprovalManager().RequestApproval(execution.ApprovalRequest{RunID: lane.RunID, TaskID: id, PlanID: parent.PlanID, PlanVersion: 2, OperationType: "PROVIDER_TRANSPORT", TargetResource: "chatgpt.com:443", Scope: "fixture exact binding " + id, TTL: ttl})
		if err != nil {
			t.Fatal(err)
		}
		task := lane.Tasks[id]
		task.State = execution.TaskNeedsApproval
		task.ApprovalID = a.ApprovalID
		lane.Tasks[id] = task
		lane.State = execution.RunNeedsApproval
		if err := e.RunStore().UpdateRun(ctx, *lane); err != nil {
			t.Fatal(err)
		}
		run.Tasks = append(run.Tasks, marshal.Task{PlanTaskID: id, Worker: "codex", Mode: marshal.Governed, State: marshal.Queued, BaseCommit: parent.BaseCommit, Process05WaitRunID: lane.RunID, Process05WaitApprovalID: a.ApprovalID})
	}
	revision, err := service.Store.SetMarshalRun(ctx, service.ProjectID, "RUN-four-questions", run, 0)
	if err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.service = service
	m.runID = "RUN-four-questions"
	m.provider = "codex"
	m.mu.Unlock()
	var requests []permission.Request
	for _, task := range run.Tasks {
		if task.Process05WaitApprovalID == "" {
			continue
		}
		req := permission.Request{Kind: "marshal-command", Object: "/marshal approve-task " + task.Process05WaitApprovalID, RunID: m.runID, TaskID: marshalRunProposalBinding(run.PlanVersion, revision, nil), Scope: "exact current run"}
		w.describePrivateTransportApproval(&req, task.Process05WaitApprovalID)
		requests = append(requests, req)
	}
	return w, requests
}

func TestProcess05PartialAppliedTransportCannotQueuePrematureResume(t *testing.T) {
	w, requests := process05QuestionFixture(t)
	a, err := w.runtime.Execution().Engine().ApprovalManager().GetApproval(strings.TrimPrefix(requests[0].Object, "/marshal approve-task "))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.runtime.Execution().Engine().DecideApproval(t.Context(), a.ApprovalID, true, "fixture-decider", "fixture, not native proof"); err != nil {
		t.Fatal(err)
	}
	w.queuePrivateProcess05Resume()
	for _, req := range w.permissions.queue.Take(false) {
		if req.Object == "/marshal resume" {
			t.Fatal("one of four approvals queued premature run resume without all applied native receipts")
		}
	}
}

// The local authenticated MCP protocol simulates independent native answers;
// these fixture answers are not real model judgments or release acceptance.
func TestProcess05AllAppliedNativeReviewsQueueOneCurrentResumeSnapshot(t *testing.T) {
	w, resume := appliedProcess05QuestionFixture(t, false, false)
	// v0.9.5 ("Continue works"): the owner's resume card reads in plain
	// words; the bound snapshot stays in the request.
	if resume.Object == "" || resume.ApprovalBinding == "" || !strings.Contains(resume.Detail, "ParentState") || resume.Reason != "Your confirmation resumes the approved lanes." {
		t.Fatalf("current readiness was not visible: %+v", resume)
	}
	var snapshot process05ResumeSnapshot
	if err := json.Unmarshal([]byte(resume.ApprovalBinding), &snapshot); err != nil || len(snapshot.Lanes) != 4 {
		t.Fatalf("snapshot failed: %+v %v", snapshot, err)
	}
	for _, lane := range snapshot.Lanes {
		if lane.State != string(execution.RunPaused) || lane.TaskState != string(execution.TaskReady) || lane.NativeReceipt == "" {
			t.Fatal("snapshot invented readiness")
		}
	}
	if err := w.validatePrivateProcess05Resume(t.Context(), resume, marshalProposal{action: "resume", who: "MARSHAL runtime"}); err != nil {
		t.Fatal(err)
	}
	w.queuePrivateProcess05Resume()
	if len(w.permissions.queue.Take(false)) != 0 {
		t.Fatal("unchanged question duplicated")
	}
	lane, err := w.runtime.Execution().Engine().GetRun(t.Context(), snapshot.Lanes[0].Run)
	if err != nil {
		t.Fatal(err)
	}
	lane.UpdatedAt = time.Now().UTC()
	if err := w.runtime.Execution().Engine().RunStore().UpdateRun(t.Context(), lane); err != nil {
		t.Fatal(err)
	}
	if err := w.applyMarshalProposal(t.Context(), resume); err == nil {
		t.Fatal("changed child state authorized stale run continuation")
	}
}

func appliedProcess05QuestionFixture(t *testing.T, missing, blocked bool) (*Workspace, permission.Request) {
	t.Helper()
	w, original := process05QuestionFrontierFixture(t, missing, blocked)
	cfg := bindWorkspaceMCP(t, w)
	for _, req := range original {
		if err := w.queueMarshalRunProposal(marshalProposal{action: "approve-task", id: strings.TrimPrefix(req.Object, "/marshal approve-task "), who: "MARSHAL runtime"}); err != nil {
			t.Fatal(err)
		}
	}
	questions := w.permissions.queue.Take(false)
	ctx := context.WithValue(t.Context(), privateDecisionRegistrationKey{}, true)
	for _, req := range questions {
		w.routeBuildPermission(ctx, req)
	}
	var resume permission.Request
	for i, req := range questions {
		id := ""
		w.permissions.mu.Lock()
		for candidate, p := range w.permissions.build.pending {
			if p.request.Key() == req.Key() {
				id = candidate
			}
		}
		w.permissions.mu.Unlock()
		if id == "" {
			t.Fatal("individual question missing")
		}
		submitMCP(t, cfg, fmt.Sprintf(`{"submission_id":"review-%d","proposal":{"action":"decide","id":%q,"allow":true,"reason":"model-free protocol fixture exact independent review"}}`, i, id))
		w.routeBuildPermission(ctx, req)
		approvalID := strings.TrimPrefix(req.Object, "/marshal approve-task ")
		if _, err := w.store.AppliedMCPTransportReview(t.Context(), w.projectID, approvalID); err != nil {
			t.Fatalf("actual protected application missing: %v", err)
		}
		batch := w.permissions.queue.Take(false)
		for _, q := range batch {
			if q.IsRunResume() {
				if !q.OwnerConfirmation {
					t.Fatal("continuation bypassed the owner")
				}
				if i != len(questions)-1 {
					t.Fatal("partial review queued resume")
				}
				if resume.Object != "" {
					t.Fatal("duplicate automatic resume question")
				}
				resume = q
			}
		}
	}

	return w, resume
}

func TestProcess05RunnableMissingWaitRefusesButBlockedFutureDoesNotDeadlock(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		t.Run(fmt.Sprintf("dependency_blocked_%v", blocked), func(t *testing.T) {
			w, resume := appliedProcess05QuestionFixture(t, true, blocked)
			_, ready := w.privateProcess05ResumeSnapshot(t.Context())
			if ready != blocked || (resume.Object != "") != blocked {
				t.Fatalf("ready=%v resume=%v blocked=%v", ready, resume.Object != "", blocked)
			}
		})
	}
}

func TestProcess05StaleTransportIntentNeverFallsBackToOrdinaryDelivery(t *testing.T) {
	w, requests := process05QuestionFixture(t)
	chat := openedChat(t, w)
	w.registerPrivateProcess05Questions(t.Context(), requests)
	w.permissions.mu.Lock()
	var id string
	var p *buildPendingDecision
	for key, value := range w.permissions.build.pending {
		id, p = key, value
		break
	}
	w.permissions.mu.Unlock()
	if p == nil || !w.privateProcess05Question(p.request) {
		t.Fatal("fixture missing original current transport")
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = "RUN-replacement"
	m.mu.Unlock()
	w.deliverDecision(t.Context(), id, p)
	if sent := chat.texts(); len(sent) != 0 {
		t.Fatalf("stale transport entered ordinary delivery: %q", sent)
	}
}

// A batch of questions exactly at the packet bound is one packet; one byte
// more falls back to fewer questions in the same order with the same IDs,
// leaving the rest pending for their own turn. Only a single question over
// the bound is refused, and only that one, without truncation.
func TestProcess05QuestionsLimitAtCap(t *testing.T) {
	w, requests := process05QuestionFixture(t)
	chat := openedChat(t, w)
	w.registerPrivateProcess05Questions(t.Context(), requests)
	w.permissions.mu.Lock()
	var id string
	var p *buildPendingDecision
	for key, value := range w.permissions.build.pending {
		if id == "" || key < id {
			id, p = key, value
		}
	}
	w.permissions.mu.Unlock()
	items, payload, bounded := w.privateDecisionPacket(id, p)
	if !bounded || len(items) != 4 || len(payload) > privateDecisionPacketBytes {
		t.Fatalf("fixture packet: %d items %d bytes", len(items), len(payload))
	}
	last := items[3].p
	w.permissions.mu.Lock()
	last.text += strings.Repeat("x", privateDecisionPacketBytes-len(payload))
	w.permissions.mu.Unlock()
	items, payload, bounded = w.privateDecisionPacket(id, p)
	if !bounded || len(items) != 4 || len(payload) != privateDecisionPacketBytes {
		t.Fatalf("at bound: %d items %d bytes", len(items), len(payload))
	}
	w.permissions.mu.Lock()
	last.text += "x"
	w.permissions.mu.Unlock()
	over, payload, bounded := w.privateDecisionPacket(id, p)
	if !bounded || len(over) != 3 || len(payload) > privateDecisionPacketBytes {
		t.Fatalf("one over: %d items %d bytes", len(over), len(payload))
	}
	for i := range over {
		if over[i].id != items[i].id || !strings.Contains(payload, over[i].id) {
			t.Fatal("fallback changed question order or IDs")
		}
	}
	if strings.Contains(payload, items[3].id) {
		t.Fatal("fallback packet carried the question that did not fit")
	}
	w.deliverDecision(t.Context(), id, p)
	if sent := chat.texts(); len(sent) != 1 || !strings.Contains(sent[0], over[2].id) || strings.Contains(sent[0], items[3].id) {
		t.Fatal("the message did not carry exactly the fitting questions")
	}
	w.permissions.mu.Lock()
	waiting := w.permissions.build.pending[items[3].id]
	w.permissions.mu.Unlock()
	if waiting == nil || waiting.delivered || waiting.answer != nil {
		t.Fatal("question that did not fit was not kept for its own turn")
	}

	// A single question over the bound alone is refused without truncation.
	w2, requests2 := process05QuestionFixture(t)
	requests2[0].Scope += "; exact detail " + strings.Repeat("x", privateDecisionPacketBytes)
	w2.registerPrivateProcess05Questions(t.Context(), requests2)
	w2.permissions.mu.Lock()
	var bigID string
	var big *buildPendingDecision
	for key, value := range w2.permissions.build.pending {
		if len(value.text) > privateDecisionPacketBytes {
			bigID, big = key, value
		}
	}
	w2.permissions.mu.Unlock()
	if big == nil {
		t.Fatal("fixture did not keep the exact oversized scope")
	}
	if items, _, bounded := w2.privateDecisionPacket(bigID, big); bounded || len(items) != 1 {
		t.Fatalf("single oversized question: %d items bounded=%v", len(items), bounded)
	}
	w2.deliverDecision(t.Context(), bigID, big)
	if sent := openedChat(t, w2).texts(); len(sent) != 0 {
		t.Fatal("oversized question was sent")
	}
	events, err := w2.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	denied := 0
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" && event.Data["reason"] == "decision packet too large" && event.Data["allow"] == false {
			denied++
		}
	}
	w2.permissions.mu.Lock()
	remaining := len(w2.permissions.build.pending)
	w2.permissions.mu.Unlock()
	if denied != 1 || remaining != 3 {
		t.Fatalf("oversize outcomes=%d remaining=%d", denied, remaining)
	}
	// Refusing an oversized decision question notifies both Boards (Activity)
	// and the Marshal chat inbox.
	inbox := readMarshalInboxText(t, w2)
	if !strings.Contains(inbox, "## MARSHAL limit reached · decision_question") || !strings.Contains(inbox, bigID) {
		t.Fatalf("oversize refusal missing marshal inbox notice:\n%s", inbox)
	}
	foundLimitActivity := false
	for _, ev := range w2.boardV2().Activity {
		if strings.Contains(ev.Text, "Limit reached:") && strings.Contains(ev.Text, bigID) {
			foundLimitActivity = true
		}
	}
	if !foundLimitActivity {
		t.Fatalf("oversize refusal missing Board Activity notice: %+v", w2.boardV2().Activity)
	}
}

// A question deferred because a batch exceeded the packet byte cap keeps its
// original ID and deadline, stays queued while the first batch is open, and
// is delivered in a later batch once the first batch is answered.
func TestProcess05DeferredQuestionDeliveredInLaterBatch(t *testing.T) {
	w, requests := process05QuestionFixture(t)
	cfg := bindWorkspaceMCP(t, w)
	chat := openedChat(t, w)
	w.registerPrivateProcess05Questions(t.Context(), requests)

	w.permissions.mu.Lock()
	var firstID string
	var first *buildPendingDecision
	for key, value := range w.permissions.build.pending {
		if firstID == "" || key < firstID {
			firstID, first = key, value
		}
	}
	w.permissions.mu.Unlock()

	items, payload, bounded := w.privateDecisionPacket(firstID, first)
	if !bounded || len(items) != 4 {
		t.Fatalf("fixture packet: %d items bounded=%v", len(items), bounded)
	}
	// Push the 4-item batch 1 byte past the cap so items[3] is deferred.
	deferredItem := items[3]
	w.permissions.mu.Lock()
	deferredItem.p.text += strings.Repeat("x", privateDecisionPacketBytes-len(payload)+1)
	w.permissions.mu.Unlock()

	// Deliver the first batch (items[0..2]); items[3] stays deferred.
	w.deliverDecision(t.Context(), firstID, first)
	w.permissions.mu.Lock()
	waiting := w.permissions.build.pending[deferredItem.id]
	w.permissions.mu.Unlock()
	if waiting == nil || waiting.delivered || waiting.answer != nil || !waiting.deadline.Equal(deferredItem.deadline) {
		t.Fatalf("deferred question not preserved before later batch: %+v", waiting)
	}
	// Attempting delivery while the first batch is unanswered must not inject
	// into the active native turn.
	w.deliverDecision(t.Context(), deferredItem.id, waiting)
	if waiting.delivered {
		t.Fatal("deferred question was delivered before first batch settled")
	}

	// Answer the first batch so the native turn clears.
	for i, item := range items[:3] {
		submitMCP(t, cfg, fmt.Sprintf(`{"submission_id":"batch1-decline-%d","proposal":{"action":"decide","id":%q,"allow":false,"reason":"model-free fixture decline for batch 1"}}`, i, item.id))
		w.routeBuildPermission(context.WithValue(t.Context(), privateDecisionRegistrationKey{}, true), item.request)
	}
	endChatTurn(w)

	// Now deliver the deferred question in the next batch.
	w.deliverDecision(t.Context(), deferredItem.id, waiting)
	if !waiting.delivered || !waiting.deadline.Equal(deferredItem.deadline) {
		t.Fatalf("deferred question not delivered in later batch or deadline changed: delivered=%v", waiting.delivered)
	}

	batches := chat.texts()
	if len(batches) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(batches))
	}
	if strings.Contains(batches[0], deferredItem.id) {
		t.Fatal("first batch unexpectedly carried deferred question")
	}
	if !strings.Contains(batches[1], deferredItem.id) {
		t.Fatal("later batch omitted deferred question ID")
	}
	for _, item := range items[:3] {
		if strings.Contains(batches[1], item.id) {
			t.Fatalf("later batch repeated already-answered question %s", item.id)
		}
	}
}

func TestProcess05LateQuestionsWaitThenRetainOriginalIndependentDeadlines(t *testing.T) {
	w, requests := process05QuestionFixture(t)
	cfg := bindWorkspaceMCP(t, w)
	chat := openedChat(t, w)
	w.registerPrivateProcess05Questions(t.Context(), requests[:2])
	find := func(req permission.Request) (string, *buildPendingDecision) {
		w.permissions.mu.Lock()
		defer w.permissions.mu.Unlock()
		for id, p := range w.permissions.build.pending {
			if p.request.Key() == req.Key() {
				return id, p
			}
		}
		return "", nil
	}
	id, p := find(requests[0])
	w.deliverDecision(t.Context(), id, p)
	w.registerPrivateProcess05Questions(t.Context(), requests[2:])
	lateID, late := find(requests[2])
	deadline := late.deadline
	w.deliverDecision(t.Context(), lateID, late)
	if late.delivered || !late.deadline.Equal(deadline) {
		t.Fatal("late question injected into active native group or deadline extended")
	}
	for i, req := range requests[:2] {
		id, _ := find(req)
		submitMCP(t, cfg, fmt.Sprintf(`{"submission_id":"decline-%d","proposal":{"action":"decide","id":%q,"allow":false,"reason":"model-free fixture genuine protocol decline"}}`, i, id))
		w.routeBuildPermission(context.WithValue(t.Context(), privateDecisionRegistrationKey{}, true), req)
	}
	endChatTurn(w)
	w.deliverDecision(t.Context(), lateID, late)
	if !late.delivered || !late.deadline.Equal(deadline) {
		t.Fatal("late current group did not retain original deadline")
	}
	if sent := chat.texts(); len(sent) != 2 {
		t.Fatalf("groups sent=%d", len(sent))
	}
}

// The run is replaced while the packet for it waits for the chat's turn to
// end: the packet is never sent.
func TestProcess05CanonicalChangeWhileWaitingIsNotSent(t *testing.T) {
	w, requests := process05QuestionFixture(t)
	chat := openedChat(t, w)
	w.noteNativeTurn("owner-turn", true, "Explain the plan")
	w.registerPrivateProcess05Questions(t.Context(), requests)
	w.permissions.mu.Lock()
	var id string
	var p *buildPendingDecision
	for key, value := range w.permissions.build.pending {
		id, p = key, value
		break
	}
	w.permissions.mu.Unlock()
	w.deliverDecision(t.Context(), id, p)
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = "RUN-replacement"
	m.mu.Unlock()
	endChatTurn(w)
	w.deliverDecision(t.Context(), id, p)
	if sent := chat.texts(); len(sent) != 0 {
		t.Fatalf("changed canonical binding sent a packet: %q", sent)
	}
}

func TestProcess05UnavailableDurableEngineCannotQueueResume(t *testing.T) {
	w := startupCodexDecisionWorkspace(t)
	runDir := filepath.Join(w.runtime.StateDirectory(), "execution", "runs")
	if err := os.MkdirAll(filepath.Dir(runDir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runDir, []byte("unreadable run-store directory"), 0600); err != nil {
		t.Fatal(err)
	}
	service := w.runtime.Marshal()
	run := marshal.Run{PlanID: "PLAN-unavailable", PlanVersion: 2, Process05Bound: true, Process05Parallel: true, State: marshal.AwaitingUser, Settings: marshal.DefaultSettings()}
	run.Budget = run.Settings.Budget
	run.Tasks = []marshal.Task{{PlanTaskID: "task-unavailable", Worker: "codex", Mode: marshal.Governed, State: marshal.Queued, Process05WaitRunID: "lane-unavailable", Process05WaitApprovalID: "approval-unavailable"}}
	if _, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, "RUN-unavailable", run, 0); err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.service = service
	m.runID = "RUN-unavailable"
	m.mu.Unlock()
	if w.runtime.Execution().Engine() != nil {
		t.Fatal("fixture did not fail durable store initialization")
	}
	w.queuePrivateProcess05Resume()
	if _, ready := w.privateProcess05ResumeSnapshot(t.Context()); ready {
		t.Fatal("unavailable execution engine invented readiness")
	}
	if len(w.permissions.queue.Take(false)) != 0 {
		t.Fatal("unavailable engine queued resume authority")
	}
}

// The Marshal answers before the send returns, and the send then reports a
// failure: the answer stands.
func TestProcess05PresentationFailurePreservesAuthenticatedAnswer(t *testing.T) {
	for _, failure := range []error{nil, chattransport.ErrRefused, errors.New("connection lost")} {
		t.Run(fmt.Sprint(failure), func(t *testing.T) { process05AnswerBeforeSendReturns(t, failure) })
	}
}

func process05AnswerBeforeSendReturns(t *testing.T, failure error) {
	w, requests := process05QuestionFixture(t)
	cfg := bindWorkspaceMCP(t, w)
	w.registerPrivateProcess05Questions(t.Context(), requests[:1])
	id, p := pendingCodexDecision(t, w)
	openedChat(t, w).sendWith(func(context.Context, chattransport.Turn) error {
		submitMCP(t, cfg, fmt.Sprintf(`{"submission_id":"answered-before-submit","proposal":{"action":"decide","id":%q,"allow":false,"reason":"independent fixture denial"}}`, id))
		return failure
	})
	w.deliverDecision(t.Context(), id, p)
	w.routeBuildPermission(t.Context(), requests[0])
	events, err := w.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" && event.Data["request_id"] == id {
			if event.Data["decision_reason"] != "independent fixture denial" || event.Data["allow"] != false {
				t.Fatal("presentation failure overwrote authenticated native judgment")
			}
			found = true
		}
	}
	if !found {
		t.Fatal("authenticated answer not applied")
	}
}

// Marshal is killed while the Marshal decides about a task's approval, or
// after its answer and before that was applied. The next start approves
// nothing by itself, asks its own chat, and applies only that answer.
func TestApproveTaskDecisionAcrossAKilledHost(t *testing.T) {
	for _, answered := range []bool{false, true} {
		t.Run(fmt.Sprintf("answered_%v", answered), func(t *testing.T) {
			w, original := process05QuestionFixture(t)
			cfg := bindWorkspaceMCP(t, w)
			approvalID := strings.TrimPrefix(original[0].Object, "/marshal approve-task ")
			ask := func(w *Workspace) string {
				t.Helper()
				if err := w.queueMarshalRunProposal(marshalProposal{action: "approve-task", id: approvalID, who: "MARSHAL runtime"}); err != nil {
					t.Fatal(err)
				}
				batch := w.permissions.queue.Take(false)
				if len(batch) != 1 || !w.routeBuildPermission(t.Context(), batch[0]) {
					t.Fatalf("not asked: %+v", batch)
				}
				id, _ := pendingCodexDecision(t, w)
				w.permissions.queue.Take(false)
				if sent := openedChat(t, w).texts(); len(sent) != 1 || !strings.Contains(sent[0], id) {
					t.Fatalf("sent %q", sent)
				}
				return id
			}
			approved := func(w *Workspace) bool {
				_, err := w.store.AppliedMCPTransportReview(t.Context(), w.projectID, approvalID)
				return err == nil
			}
			oldID := ask(w)
			if answered {
				if r, err := answerDecision(t, cfg, "before-the-kill", oldID); err != nil || r.State != "answer_accepted" {
					t.Fatalf("answer: %+v %v", r, err)
				}
			}
			killHost(w)

			next := restartedHost(t, w)
			from, to := w.marshalSession(), next.marshalSession()
			to.mu.Lock()
			to.service, to.runID, to.provider = from.service, from.runID, from.provider
			to.mu.Unlock()
			next.recoverMarshalProposals()
			if approved(next) {
				t.Fatal("the restart approved the task")
			}
			nextCfg := bindWorkspaceMCP(t, next)
			id := ask(next)
			if id == oldID {
				t.Fatal("another chat's request ID was used again")
			}
			if _, err := answerDecision(t, nextCfg, "old-request", oldID); err == nil || approved(next) {
				t.Fatal("the request of the killed host was answered")
			}
			if r, err := answerDecision(t, nextCfg, "new-request", id); err != nil || r.State != "answer_accepted" {
				t.Fatalf("answer: %+v %v", r, err)
			}
			_, p := pendingCodexDecision(t, next)
			routed := next.routeBuildPermission(t.Context(), p.request)
			if _, err := next.store.AppliedMCPTransportReview(t.Context(), next.projectID, approvalID); !routed || err != nil {
				t.Fatalf("the answer was not applied: routed=%v %v\n%+v", routed, err, next.noteList())
			}
		})
	}
}
