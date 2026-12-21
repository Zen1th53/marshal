//go:build !governed

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestAutoPolishPlanBeforeArchitecture(t *testing.T) {
	w := quitTestWorkspace(t)
	// A readiness blocker would take precedence over architecture in Inbox.Next.
	probedProvidersReady(w, "codex", "codex", "claude")
	w.gates.contract = &gateContract{ID: "arch", Revision: 3, Digest: "revision-3"}
	w.state.Goal = model.GoalContract{ID: "goal", Confirmation: model.ConfirmationApproved}
	now := time.Now()
	if d, ok := w.v2DecisionNow(now); ok && d.kind == decisionArchitecture {
		t.Error("architecture was asked before the plan was assessed")
	}
	w.permissions.inbox = []permission.Request{
		{Kind: "marshal-command", Object: "/marshal approve", RunID: "run", OwnerConfirmation: true},
	}
	b := w.boardV2()
	if b.Decision == nil || !strings.HasPrefix(b.Decision.Title, "Approve the plan") || b.Inbox.Next != "Review and Accept revision 3" {
		t.Fatalf("plan and next architecture not shown together: decision=%+v next=%q", b.Decision, b.Inbox.Next)
	}
	if line, _ := homeFromYou(b, homePrimary{}); !strings.Contains(line, "^K decide, then y to approve") || !strings.Contains(line, "n to decline") {
		t.Errorf("Board approval key missing: %q", line)
	}
	checkReview := func(stage string, deferred bool) {
		t.Helper()
		b := w.webBoardFrame()
		c, f := vm.ProjectConsole(b), webboard.FromBoard(b).Console
		if b.Home.DeferredArchitecture != deferred || f == nil || f.Run != string(c.Run) {
			t.Fatalf("%s: facts %+v, console %+v, frame %+v", stage, b.Home, c, f)
		}
		if deferred {
			if c.Attention != nil || f.Attention != nil || c.Run != vm.RunPlanning {
				t.Fatalf("%s: premature review %+v, frame %+v", stage, c, f)
			}
		} else if b.Decision == nil || b.Decision.Kind != decisionArchitecture ||
			c.Attention == nil || c.Attention.Kind != vm.AttentionDecision ||
			f.Attention == nil || f.Attention.Kind != "decision" || f.Attention.Remaining == nil || *f.Attention.Remaining != 0 {
			t.Fatalf("%s: missing review %+v, frame %+v", stage, c.Attention, f.Attention)
		}
	}
	w.state.Marshal = newMarshalPanel("run", "", marshal.Run{State: marshal.Drafting, PlanID: "plan"}, assessingPlanApproval)
	w.permissions.inbox = nil
	if d, ok := w.v2DecisionNow(now); ok && d.kind == decisionArchitecture {
		t.Error("architecture was asked during plan assessment")
	}
	checkReview("assessment", true)
	w.state.Marshal.Note = "plan ready"
	w.permissions.runProposals = map[string]marshalProposal{"queued": {action: "approve"}}
	w.permissions.outstanding = map[string]bool{"queued": true}
	if d, ok := w.v2DecisionNow(now); ok && d.kind == decisionArchitecture {
		t.Error("architecture was asked before the approval reached the inbox")
	}
	checkReview("queued approval", true)
	delete(w.permissions.outstanding, "queued")
	if d, ok := w.v2DecisionNow(now); !ok || d.kind != decisionArchitecture {
		t.Fatalf("settled plan question did not bring up architecture: %+v", d)
	}
	checkReview("eligible", false)
}

func TestAutoPolishArchitectureContinuationOnBoard(t *testing.T) {
	w := quitTestWorkspace(t)
	w.gates.contract = &gateContract{ID: "arch", Revision: 3, Digest: "revision-3"}
	state := control.MarshalExecutionState{
		RunID: "run", Running: true,
		Run: marshal.Run{State: marshal.Reviewing, ArchitectureProgress: marshal.ArchitectureContinuing},
	}
	w.state.Marshal = hostMarshalPanel(state, "claude")
	b := w.boardV2()
	if b.Paused != nil || b.Decision != nil || !b.NowLine.FromYouOK || homeNow(b) != marshal.ArchitectureContinuing {
		t.Fatalf("continuing run asks the owner to act: state=%s, now=%q, from you=%q", b.Top.State, homeNow(b), b.NowLine.FromYou)
	}

	state.Running = false
	state.Run.ArchitectureProgress = ""
	state.Error = "fresh review failed"
	w.gates.contract = nil
	w.state.Marshal = hostMarshalPanel(state, "claude")
	if b := w.boardV2(); b.Paused == nil || b.NowLine.FromYouOK {
		t.Fatal("a real review failure needs its stop card")
	}
}

func TestAutoBoundArchitectureBeforePlanAfterRestart(t *testing.T) {
	w := quitTestWorkspace(t)
	w.state.Goal = model.GoalContract{ID: "goal", Confirmation: model.ConfirmationApproved}
	w.gates.contract = &gateContract{ID: "arch", Revision: 1, Digest: "rev1", Launch: "rebound"}
	if d, ok := w.v2DecisionNow(time.Now()); !ok || d.kind != decisionArchitecture || d.gate.contractDigest != "rev1" {
		t.Fatalf("no review for the bound contract: %+v", d)
	}
	w.permissions.inbox = []permission.Request{{Kind: "marshal-command", Object: "/marshal approve", RunID: "run", OwnerConfirmation: true}}
	if !w.planApprovalBeforeArchitecture(nil) {
		t.Fatal("the actual plan decision lost priority")
	}
}

func TestAutoDependencyReturnIsNotAStall(t *testing.T) {
	w := quitTestWorkspace(t)
	run := marshal.Run{State: marshal.Reviewing, Tasks: []marshal.Task{
		{PlanTaskID: "bytes", State: marshal.HandedIn},
		{PlanTaskID: "docs", State: marshal.Returned, WaitForTask: "bytes"},
	}}
	if stop, ok := w.runStall(newMarshalPanel("run", "codex", run, "")); ok {
		t.Fatalf("offered a retry before the dependency merged: %+v", stop)
	}
	run.Tasks[1].WaitForTask = ""
	if _, ok := w.runStall(newMarshalPanel("run", "codex", run, "")); !ok {
		t.Fatal("unrelated stalled return went unnoticed")
	}
}

func TestConsoleBlockedChatDelivery(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	r := permission.Request{Kind: "read", Object: "file"}
	w.permissions.inbox = []permission.Request{r}
	w.permissions.build.pending = map[string]*buildPendingDecision{"first": {blocked: true}}
	check := func(kind vm.AttentionKind, remaining int) {
		t.Helper()
		in := w.flowInputs()
		b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in)}
		w.collectV2CardsFrom(&b, in)
		a := vm.ProjectConsole(b).Attention
		f := webboard.FromBoard(b).Console
		if a == nil || a.Kind != kind || a.Remaining == nil || *a.Remaining != remaining ||
			f == nil || f.Attention == nil || f.Attention.Kind != string(kind) || f.Attention.Remaining == nil || *f.Attention.Remaining != remaining {
			t.Fatalf("blocked %d: got %+v, frame %+v, want %s with %d remaining", in.chatBlocked, a, f, kind, remaining)
		}
	}
	check(vm.AttentionDecision, 1)
	w.permissions.build.pending["second"] = &buildPendingDecision{blocked: true}
	check(vm.AttentionDecision, 1)
	w.dismissV2Card(permissionCardKey(r))
	check(vm.AttentionOwner, 1)
	for _, p := range w.permissions.build.pending {
		p.blocked = false
	}
	check(vm.AttentionInbox, 0)
}
