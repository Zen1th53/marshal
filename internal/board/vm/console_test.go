package vm

import (
	"encoding/json"
	"os"
	"path/filepath"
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
		"paused": {
			Top:    TopBar{WorkMode: "auto", State: "PAUSED"},
			Paused: &Paused{Kind: "quota"}, Waiting: &Waiting{Code: WaitProvider},
			Marshal: Marshal{LimitsStale: true},
		},
		"done": {
			LastRun: true, Top: TopBar{WorkMode: "manual", State: "READY"},
			NowLine: NowLine{ManualDelivered: true, Work: "1 of 1 tasks merged · delivered · final check passed"},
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
	check := func(kind AttentionKind, left int) {
		t.Helper()
		got := ProjectConsole(b).Attention
		if got == nil || *got != (Attention{kind, left}) {
			t.Fatalf("got %+v, want %s and %d left", got, kind, left)
		}
	}
	check(AttentionDecision, 1)
	b.Decision = nil
	check(AttentionPause, 2)
	b.Paused = nil
	check(AttentionChat, 2)
	b.NowLine = NowLine{}
	check(AttentionApproval, 1)
	b.Now = now.Add(time.Second)
	check(AttentionInbox, 1)
	b.Decision = &Decision{AnswerPending: true}
	check(AttentionInbox, 0)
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
		{"no evidence", Board{LastRun: true, Plan: Plan{Done: 1, Total: 1}, Tasks: []Task{{State: "merged", Reviewer: "worker", Note: "final check passed"}}}, RunDoneUnchecked},
		{"text alone", Board{Top: TopBar{State: "DONE"}, NowLine: NowLine{Work: "delivered · final check passed"}}, RunDoneUnchecked},
		{"unverified", Board{NowLine: NowLine{ManualDelivered: true, VerificationNext: "pending", Work: "delivered · final check passed"}}, RunDoneUnchecked},
		{"mismatched target", Board{NowLine: NowLine{ManualDelivered: true, DeliveryBranch: "next", Work: "1 task · delivered to other · final check passed"}}, RunDoneUnchecked},
		{"verified target", Board{NowLine: NowLine{ManualDelivered: true, DeliveryBranch: "next", Work: "1 task · delivered to next · final check passed"}}, RunDoneChecked},
		{"manual merge", Board{NowLine: NowLine{ManualDelivered: true}}, RunDoneUnchecked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ProjectConsole(tc.b).Run; got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
