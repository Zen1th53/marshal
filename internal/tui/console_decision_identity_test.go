package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestConsoleDecisionApprovalIdentity(t *testing.T) {
	w := new(Workspace)
	now := time.Unix(100, 0)
	task := marshal.Task{PlanTaskID: "second", State: marshal.Dispatched, LaunchKey: "private-launch"}
	n := app.ApprovalNoticeView{ApprovalID: "private-id", DecisionDigest: "private-digest", Authority: "owner", Status: execution.ApprovalRequested, MarshalRunID: "run", TaskID: task.PlanTaskID, Attempt: 2}
	p := &MarshalPanel{RunID: "run", run: marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{{PlanTaskID: "first"}, task}}, approvals: []app.ApprovalNoticeView{n}}
	d := taskApprovalDecision(p.RunID, n, "first", app.TaskCommandDigest(task))
	card := w.boardDecisionCardFrom(d, nil, p, now)
	id := card.Identity
	if id == nil || id.TaskID != "second" || id.RunID != "run" || id.AttemptID != app.TaskCommandDigest(task) || id.Revision != card.Revision || id.ResultID != "" {
		t.Fatalf("wrong approval identity: %+v", id)
	}
	body, err := json.Marshal(webboard.FromBoard(vm.Board{Decision: card}).Console)
	if err != nil || !strings.Contains(string(body), id.AttemptID) || strings.Contains(string(body), "private-") {
		t.Fatal("missing identity or private binding disclosed")
	}
	replacement := n
	replacement.ApprovalID = "next"
	replacement.DecisionDigest = "next-digest"
	p.approvals[0] = replacement
	if w.decisionIdentity(d, p, now) != nil {
		t.Fatal("old card adopted replacement")
	}
	next := taskApprovalDecision(p.RunID, replacement, "first", app.TaskCommandDigest(task))
	if got := w.decisionIdentity(next, p, now); got == nil || got.Revision == id.Revision {
		t.Fatal("replacement lost revision")
	}
	for name, change := range map[string]func(*app.ApprovalNoticeView){
		"revoked":         func(a *app.ApprovalNoticeView) { a.Revoked = true },
		"expired":         func(a *app.ApprovalNoticeView) { a.ExpiresAt = &now },
		"superseded":      func(a *app.ApprovalNoticeView) { a.ReplacementID = "next" },
		"wrong run":       func(a *app.ApprovalNoticeView) { a.MarshalRunID = "other" },
		"unknown attempt": func(a *app.ApprovalNoticeView) { a.Attempt = 0 },
		"changed digest":  func(a *app.ApprovalNoticeView) { a.DecisionDigest = "changed" },
	} {
		a := n
		change(&a)
		p.approvals = []app.ApprovalNoticeView{a}
		if w.decisionIdentity(d, p, now) != nil {
			t.Errorf("%s still attached", name)
		}
	}
	p.approvals = []app.ApprovalNoticeView{n, n}
	if w.decisionIdentity(d, p, now) != nil {
		t.Fatal("ambiguous approval")
	}
	p.approvals = nil
	if w.decisionIdentity(d, p, now) != nil || w.decisionIdentity(d, nil, now) != nil {
		t.Fatal("missing source")
	}
}

func TestConsoleDecisionProposalIdentity(t *testing.T) {
	w := new(Workspace)
	task := marshal.Task{PlanTaskID: "reviewed", State: marshal.HandedIn, ResultCommit: strings.Repeat("a", 40)}
	p := &MarshalPanel{RunID: "run", run: marshal.Run{State: marshal.Reviewing, Tasks: []marshal.Task{task}}}
	proposal := marshalProposal{action: "accept", id: task.PlanTaskID}
	r := permission.Request{Kind: "marshal-command", RunID: p.RunID, TaskID: "plan-revision", Object: proposal.command(), ApprovalBinding: app.TaskCommandDigest(task)}
	d := inboxDecision(boardmodel.NewInboxItem(r))
	get := func() *vm.DecisionIdentity { return w.decisionIdentity(d, p, time.Time{}) }
	if get() != nil {
		t.Fatal("derived task from command text")
	}
	w.permissions.runProposals = map[string]marshalProposal{r.Key(): proposal}
	other := proposal
	other.occurrence = "replacement"
	w.permissions.runProposals[r.Key()] = other
	if get() != nil {
		t.Fatal("reused a replacement proposal")
	}
	w.permissions.runProposals[r.Key()] = proposal
	first := get()
	if first == nil || first.TaskID != task.PlanTaskID || first.ResultID != task.ResultCommit {
		t.Fatalf("missing proposal evidence: %+v", first)
	}
	p.run.Tasks = append(p.run.Tasks, task)
	if get() != nil {
		t.Fatal("ambiguous task")
	}
	p.run.Tasks = p.run.Tasks[:1]
	p.run.Tasks[0].EvidenceAttemptBase++
	if get() != nil {
		t.Fatal("same commit but different attempt")
	}
	r.ApprovalBinding = app.TaskCommandDigest(p.run.Tasks[0])
	w.permissions.runProposals[r.Key()] = proposal
	d = inboxDecision(boardmodel.NewInboxItem(r))
	if second := get(); second == nil || second.AttemptID == first.AttemptID || second.Revision == first.Revision {
		t.Fatal("reused old attempt")
	}
	delete(w.permissions.runProposals, r.Key())
	if get() != nil {
		t.Fatal("withdrawn proposal")
	}
}

func TestConsoleManualTurnIdentity(t *testing.T) {
	w := new(Workspace)
	task := marshal.Task{PlanTaskID: "reviewed", State: marshal.HandedIn, EvidenceAttemptBase: 2, ResultCommit: strings.Repeat("b", 40)}
	run := marshal.Run{State: marshal.Reviewing, Settings: marshal.Settings{WorkMode: marshal.WorkModeManual}, Tasks: []marshal.Task{{PlanTaskID: "first", State: marshal.Merged}, task}}
	in := flowIn{hasRun: true, manual: true, panel: &MarshalPanel{RunID: "run", run: run}, run: run}
	in.manualTurn = w.manualTurnNow("run", run, in.v)
	b := vm.Board{Inbox: flowInbox(in)}
	applyFromYou(in, &b)
	want := vm.AttentionOwner
	if marshal.ManualSafeguardsOptional {
		want = vm.AttentionInbox
	}
	if b.Home.Source != want || b.OwnerTurn == nil || b.OwnerTurn.TaskID != task.PlanTaskID || b.OwnerTurn.ResultID != task.ResultCommit {
		t.Fatalf("wrong Manual turn: %+v, %+v", in.manualTurn, b.OwnerTurn)
	}
	a := webboard.FromBoard(b).Console.Attention
	if a == nil || a.AttemptID != b.OwnerTurn.AttemptID || a.TaskID != task.PlanTaskID {
		t.Fatal("lost Manual identity")
	}
	in.manualTurn = &manualTurn{step: "merge", task: task.PlanTaskID, runID: "run"}
	in.v.manualMerges = map[string]app.ManualCheckedMerge{task.PlanTaskID: {Attempt: 3}}
	run.Tasks[1].State = marshal.Returned
	run.Tasks[1].DependencyReturns = 1
	b.Inbox = flowInbox(in)
	b.Inbox.Refs[0] = "other-request"
	applyFromYou(in, &b)
	if b.OwnerTurn != nil {
		t.Fatal("merge evidence attached to unrelated inbox request")
	}
	b.Inbox = flowInbox(in)
	applyFromYou(in, &b)
	if b.OwnerTurn == nil {
		t.Fatal("checked previous hand-in lost")
	}
	in.v.manualMerges[task.PlanTaskID] = app.ManualCheckedMerge{Attempt: 4}
	applyFromYou(in, &b)
	if b.OwnerTurn != nil {
		t.Fatal("stale checked merge")
	}
	in.v.manualMerges = nil
	run.Tasks[1] = task
	run.Tasks[1].OwnerDropped = true
	applyFromYou(in, &b)
	if b.OwnerTurn != nil {
		t.Fatal("withdrawn task")
	}
	run.Tasks[1] = task
	run.Tasks[1].ResultCommit = ""
	applyFromYou(in, &b)
	if b.OwnerTurn != nil {
		t.Fatal("missing hand-in")
	}
}
