package vm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestConsoleGolden(t *testing.T) {
	for name, b := range map[string]Board{
		"ready": {Top: TopBar{WorkMode: "manual", State: "READY"}},
		"waiting": {
			Top:      TopBar{WorkMode: "auto", State: "YOUR TURN", Inbox: 2},
			Decision: &Decision{Kind: "ask"}, Inbox: Inbox{Count: 2},
			Plan:    Plan{Done: 1, Total: 3, TokensKnown: true, Tokens: 450},
			Marshal: Marshal{ContextWindow: 1000, ContextUsed: 200, ContextPct: 20},
		},
		"changed-core-copy": {
			Top:      TopBar{WorkMode: "auto", State: "YOUR TURN", Inbox: 2},
			Decision: &Decision{Kind: "ask"}, Inbox: Inbox{Count: 2},
			Home: HomeFacts{ChangedCoreCopy: new(CoreCapabilities)},
		},
		"paused": {
			Top:    TopBar{WorkMode: "auto", State: "PAUSED"},
			Paused: &Paused{Kind: "quota"}, Waiting: &Waiting{Code: WaitProvider},
			Marshal: Marshal{LimitsStale: true},
		},
		"done": {
			LastRun: true, Top: TopBar{WorkMode: "manual", State: "READY"},
			NowLine: NowLine{ManualDelivered: true, ManualDeliveryChecked: true, Work: "1 of 1 tasks merged · delivered · final check passed"},
			Plan:    Plan{Done: 1, Total: 1},
		},
	} {
		t.Run(name, func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join("testdata", "console", name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			got, err := json.MarshalIndent(ProjectConsole(b), "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if string(got)+"\n" != string(want) {
				t.Fatalf("got %s\nwant %s", got, want)
			}
		})
	}
}

func TestConsoleAttentionPriority(t *testing.T) {
	now := time.Unix(100, 0)
	b := Board{
		Now: now, Decision: &Decision{Resume: true}, Paused: &Paused{Kind: "auth"},
		Inbox: Inbox{Count: 2}, Top: TopBar{Inbox: 2}, NowLine: NowLine{ChatAsked: true},
		Approvals: []Approval{
			{Awaiting: "owner", Status: "requested", ExpiresAt: now.Add(time.Second)},
			{Awaiting: "owner", Status: "requested", ExpiresAt: now},
			{Awaiting: "marshal", Status: "requested"},
			{Awaiting: "owner", Status: "superseded"},
		},
	}
	check := func(kind AttentionKind, left *int) {
		t.Helper()
		got := ProjectConsole(b).Attention
		if got == nil || got.Kind != kind || !reflect.DeepEqual(got.Remaining, left) {
			t.Fatalf("got %+v, want %s and %v left", got, kind, left)
		}
	}
	approvals := b.Approvals
	check(AttentionDecision, nil)
	b.Approvals = nil
	check(AttentionDecision, new(1))
	b.Decision = nil
	check(AttentionPause, new(2))
	b.Approvals = approvals
	check(AttentionPause, nil)
	b.Paused = nil
	check(AttentionChat, nil)
	b.Approvals = nil
	check(AttentionChat, new(2))
	b.NowLine = NowLine{}
	b.Approvals = approvals
	check(AttentionApproval, nil)
	b.Inbox.Count, b.Top.Inbox = 0, 0
	check(AttentionApproval, new(0))
	b.Approvals = append(approvals, Approval{Awaiting: "owner", Status: "requested"})
	check(AttentionApproval, new(1))
	b.Approvals = approvals
	b.Inbox.Count, b.Top.Inbox = 2, 2
	b.Now = now.Add(time.Second)
	check(AttentionInbox, new(1))
	b.Decision = &Decision{AnswerPending: true}
	check(AttentionInbox, new(0))
	b.Inbox.Count, b.Top.Inbox = 1, 1
	if a := ProjectConsole(b).Attention; a != nil {
		t.Fatalf("answer already pending: %+v", a)
	}
}

func TestConsoleMissingFacts(t *testing.T) {
	for _, b := range []Board{
		{},
		{Top: TopBar{WorkMode: "auto", ChooseWorkMode: true}},
		{Top: TopBar{WorkMode: "unknown"}, Plan: Plan{Done: 2, Total: 1, Tokens: 100}, Marshal: Marshal{ContextPct: -1, ContextWindow: 100}, System: System{TempC: -1}},
	} {
		if c := ProjectConsole(b); c != (Console{}) {
			t.Fatalf("invented data: %+v", c)
		}
	}
}

func TestConsoleRunEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		b    Board
		want RunState
	}{
		{"working", Board{Top: TopBar{State: "RUNNING", Failed: 1}, Plan: Plan{Done: 2, Total: 2}}, RunWorking},
		{"checking", Board{Top: TopBar{Finalization: FinalCheck}}, RunWorking},
		{"waiting", Board{Waiting: &Waiting{Code: WaitOwner}}, RunNeedsYou},
		{"provider hold", Board{Waiting: &Waiting{Code: WaitProvider}}, RunBlocked},
		{"stopped", Board{Paused: &Paused{Kind: "stopped"}}, RunPaused},
		{"failed", Board{Top: TopBar{State: "FAILED"}}, RunFailed},
		{"cancelled", Board{LastRun: true, Plan: Plan{Stages: []Stage{{State: "cancelled"}}}}, RunCancelled},
		{"saved", Board{LastRun: true, NowLine: NowLine{NotDeliveredBranch: "work"}}, RunUndelivered},
		{"nothing merged", Board{LastRun: true, Home: HomeFacts{Undelivered: true}}, RunUndelivered},
		{"auto delivery checked", Board{LastRun: true, Home: HomeFacts{DeliveryChecked: true}}, RunDoneChecked},
		{"request over a finished run", Board{Top: TopBar{State: "DONE"}, Decision: &Decision{Kind: "inbox"}}, RunNeedsYou},
		{"what next over a finished run", Board{Top: TopBar{State: "DONE"}, Decision: &Decision{Kind: "next"}}, RunDoneUnchecked},
		{"old worker records over a finished run", Board{Top: TopBar{State: "DONE"}, Decision: &Decision{Kind: "old-workers"}}, RunDoneUnchecked},
		{"a request behind what next", Board{Top: TopBar{State: "DONE"}, Decision: &Decision{Kind: "next"}, Inbox: Inbox{Count: 2}}, RunNeedsYou},
		{"no evidence", Board{LastRun: true, Plan: Plan{Done: 1, Total: 1}, Tasks: []Task{{State: "merged", Reviewer: "worker", Note: "final check passed"}}}, RunDoneUnchecked},
		{"text alone", Board{Top: TopBar{State: "DONE"}, NowLine: NowLine{Work: "delivered · final check passed"}}, RunDoneUnchecked},
		{"unverified", Board{NowLine: NowLine{ManualDelivered: true, VerificationNext: "pending", Work: "delivered · final check passed"}}, RunDoneUnchecked},
		{"mismatched target", Board{NowLine: NowLine{ManualDelivered: true, DeliveryBranch: "next", Work: "1 task · delivered to other · final check passed"}}, RunDoneUnchecked},
		{"false suffix", Board{NowLine: NowLine{ManualDelivered: true, DeliveryBranch: "next", Work: "1 task · delivered to next · final check passed"}}, RunDoneUnchecked},
		{"composite summary", Board{LastRun: true, NowLine: NowLine{ManualDelivered: true, ManualDeliveryChecked: true, Work: "2 merged this session · final check passed · 1 active"}}, RunDoneChecked},
		{"verified target", Board{NowLine: NowLine{ManualDelivered: true, ManualDeliveryChecked: true, DeliveryBranch: "next", Work: "1 task · delivered to next · final check passed"}}, RunDoneChecked},
		{"manual merge", Board{NowLine: NowLine{ManualDelivered: true}}, RunDoneUnchecked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ProjectConsole(tc.b).Run; got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConsoleRunTransitions(t *testing.T) {
	for _, tc := range []struct {
		name string
		b    Board
		want RunState
	}{
		{"safety stop", Board{Top: TopBar{State: "RUNNING"}, Screen: ScreenRunning, Home: HomeFacts{AwaitingUser: true}}, RunPaused},
		{"runtime recovery", Board{Screen: ScreenRunning, Home: HomeFacts{AwaitingUser: true, RuntimeLimit: true}}, RunLimitPaused},
		{"approved amendment", Board{Top: TopBar{State: "PLANNING"}, Home: HomeFacts{AmendmentResume: true}}, RunPaused},
		{"new goal before retirement", Board{Home: HomeFacts{AmendmentResume: true, OwnerGoalSent: true}}, RunPlanning},
		{"first probe", Board{Top: TopBar{State: "CHECKING"}, Screen: ScreenReady}, ""},
		{"new goal after closure", Board{Top: TopBar{State: "PLANNING"}, NowLine: NowLine{NotDeliveredBranch: "work"}}, RunPlanning},
		{"new goal after cancellation", Board{Top: TopBar{State: "PLANNING"}, Plan: Plan{Stages: []Stage{{State: "cancelled"}}}}, RunPlanning},
		{"saved closure", Board{LastRun: true, Screen: ScreenReady, Top: TopBar{State: "CHECKING"}, NowLine: NowLine{NotDeliveredBranch: "work"}}, RunUndelivered},
		{"saved cancellation", Board{LastRun: true, Screen: ScreenReady, Plan: Plan{Stages: []Stage{{State: "cancelled"}}}}, RunCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if c := ProjectConsole(tc.b); c.Run != tc.want || c.Attention != nil {
				t.Fatalf("got %+v, want %q without owner action", c, tc.want)
			}
		})
	}
}

func TestConsoleHomeSelection(t *testing.T) {
	check := func(b Board, kind AttentionKind, remaining *int) {
		t.Helper()
		got := ProjectConsole(b).Attention
		if !reflect.DeepEqual(got, &Attention{Kind: kind, Remaining: remaining}) {
			t.Fatalf("got %+v, want %s with %v left", got, kind, remaining)
		}
	}
	for _, kind := range []string{"other", "auth", "quota"} {
		b := Board{Paused: &Paused{Kind: kind}, Top: TopBar{State: "YOUR TURN", Inbox: 1}, Inbox: Inbox{Fallback: true, Count: 1, Lines: []string{"same"}}}
		check(b, AttentionPause, new(0))
		b.Inbox.Fallback = false
		check(b, AttentionPause, new(1))
	}
	recovery := Board{Paused: &Paused{}, Inbox: Inbox{Count: 2, Lines: []string{"same", "same"}}, Home: HomeFacts{MergeResolvesPause: true}}
	check(recovery, AttentionPause, new(1))
	recovery.Home.MergeCheckAdvisory = true
	check(recovery, AttentionPause, new(0))
	recovery.Home.OtherDecisions = 1
	check(recovery, AttentionPause, new(1))
	recovery.Home.UnknownOverlap = true
	check(recovery, AttentionPause, nil)
	recovery.Home.UnknownOverlap = false
	recovery.Inbox = Inbox{Count: 1}
	check(recovery, AttentionPause, nil)

	b := Board{Decision: &Decision{Kind: "plan"}, Inbox: Inbox{Count: 2, Lines: []string{"plan", "request"}}, Home: HomeFacts{PlanDuplicates: 1}}
	check(b, AttentionDecision, new(0))
	b.Home = HomeFacts{AnswerPending: true}
	b.Inbox.Lines = b.Inbox.Lines[:1]
	check(b, AttentionDecision, new(0))
	b.Decision.Kind = "provider-homes"
	b.Home.DecisionOutsideInbox = true
	check(b, AttentionDecision, new(1))
	b.Home.UnknownOverlap = true
	check(b, AttentionDecision, nil)
	b.Home.UnknownOverlap = false
	b.Inbox.Inspecting = true
	check(b, AttentionDecision, nil)

	b = Board{Home: HomeFacts{Source: AttentionOwner}, NowLine: NowLine{FromYou: "build", ChatPrompt: "dialog"}, Inbox: Inbox{Fallback: true, Count: 1, Lines: []string{"build"}}}
	check(b, AttentionOwner, new(1))
	b.Home.Source = AttentionInbox
	b.Inbox.Fallback = false
	check(b, AttentionInbox, new(1))
	b.Home.Source = AttentionChat
	check(b, AttentionChat, new(1))
	b.Inbox.Fallback = true
	check(b, AttentionChat, new(0))
}

func TestConsoleFactsSetAside(t *testing.T) {
	// A sent plan gate waits for the Marshal: an independent request still
	// asks the owner, the gate alone does not.
	b := Board{Decision: &Decision{Kind: "plan", UncountedGate: true}, Home: HomeFacts{SentGate: true, DecisionOutsideInbox: true}}
	if c := ProjectConsole(b); c.Attention != nil || c.Run != "" {
		t.Fatalf("sent gate: %+v", c)
	}
	b.Inbox = Inbox{Count: 1, Lines: []string{"read"}}
	if a := ProjectConsole(b).Attention; !reflect.DeepEqual(a, &Attention{Kind: AttentionInbox, Remaining: new(0)}) {
		t.Fatalf("sent gate and request: %+v", a)
	}
	for _, selected := range []Decision{{Kind: "inbox"}, {Kind: "plan"}, {Kind: "architecture", UncountedGate: true}} {
		inspection := b
		inspection.Inbox.Inspecting = true
		inspection.Decision = &selected
		if a := ProjectConsole(inspection).Attention; !reflect.DeepEqual(a, &Attention{Kind: AttentionDecision}) {
			t.Fatalf("inspecting %s over sent plan: %+v", selected.Kind, a)
		}
	}
	b.Home.SentGate = false
	if a := ProjectConsole(b).Attention; !reflect.DeepEqual(a, &Attention{Kind: AttentionDecision, Remaining: new(1)}) {
		t.Fatalf("eligible gate and request: %+v", a)
	}

	// A Manual command outside the inbox behind the selected decision.
	b = Board{Decision: &Decision{Kind: "inbox"}, Inbox: Inbox{Count: 1, Lines: []string{"keep memory"}}, Home: HomeFacts{TurnAside: true}}
	if a := ProjectConsole(b).Attention; !reflect.DeepEqual(a, &Attention{Kind: AttentionDecision, Remaining: new(1)}) {
		t.Fatalf("turn aside: %+v", a)
	}
	b.Home.UnknownOverlap = true
	if a := ProjectConsole(b).Attention; !reflect.DeepEqual(a, &Attention{Kind: AttentionDecision}) {
		t.Fatalf("unknown overlap: %+v", a)
	}

	// A saved answer, shown or dismissed, keeps the state beneath it.
	for _, decision := range []*Decision{{Kind: "ask", AnswerPending: true}, nil} {
		screen := ScreenDecision
		if decision == nil {
			screen = ScreenRunning
		}
		b = Board{Top: TopBar{State: "YOUR TURN"}, Screen: screen, Decision: decision, Inbox: Inbox{Count: 1}, Home: HomeFacts{AnswerPending: true, StateAside: "RUNNING"}}
		if c := ProjectConsole(b); c.Run != RunWorking || c.Attention != nil {
			t.Fatalf("saved answer %v: %+v", decision, c)
		}
		b.Home.StateAside = "NOT RUNNING"
		if c := ProjectConsole(b); c.Run != RunBlocked || c.Attention != nil {
			t.Fatalf("saved answer, no worker %v: %+v", decision, c)
		}
	}
	b.Home = HomeFacts{StateAside: "RUNNING"}
	b.Inbox = Inbox{}
	if c := ProjectConsole(b); c.Run == RunWorking {
		t.Fatalf("state set aside without a saved answer: %+v", c)
	}
}

func TestConsoleDeferredArchitecture(t *testing.T) {
	b := Board{
		Top:     TopBar{State: "YOUR TURN", Inbox: 1},
		Inbox:   Inbox{Fallback: true, Count: 1, Lines: []string{"review"}},
		NowLine: NowLine{ArchitecturePending: true, FromYouArchitecture: true, FromYou: "review"},
		Home:    HomeFacts{DeferredArchitecture: true, StateAside: "PLANNING"},
	}
	if c := ProjectConsole(b); c.Attention != nil || c.Run != RunPlanning {
		t.Fatalf("deferred gate: %+v", c)
	}
	b.Decision = &Decision{Kind: "inbox"}
	b.Inbox.Fallback = false
	if a := ProjectConsole(b).Attention; !reflect.DeepEqual(a, &Attention{Kind: AttentionDecision, Remaining: new(0)}) {
		t.Fatalf("independent decision: %+v", a)
	}
	b.Decision, b.Home.DeferredArchitecture, b.Inbox.Fallback = nil, false, true
	if a := ProjectConsole(b).Attention; a == nil || a.Kind != AttentionOwner {
		t.Fatalf("eligible gate: %+v", a)
	}
}
