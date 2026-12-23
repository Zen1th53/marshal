//go:build linux

package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/usage"
)

func TestLimitLowOffersAReadyEngine(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	in := v2MarshalIn{Now: now, Chat: v2Chat{Live: true, Provider: "claude"}, Quotas: map[string]usage.Quota{
		"claude": {Provider: "claude", Known: true, AsOf: now, Windows: []usage.Window{
			{Label: "5h", LeftPercent: 60, ResetsAt: now.Add(time.Hour)},
			{Label: "weekly", LeftPercent: 9, ResetsAt: now.Add(2*time.Hour + 20*time.Minute)},
		}},
	}}
	low := limitLowOf(in, now)
	if low == nil || low.provider != "claude" || low.window != "weekly" || low.left != 9 {
		t.Fatalf("low limit: %+v", low)
	}
	if low.next, low.nextKnown = nextEngine([]pickerCand{
		{provider: "claude", known: true, left: 80}, {provider: "agy", known: true, left: 5},
		{provider: "codex", known: true, left: 70},
	}, "claude"); low.next != "codex" {
		t.Fatalf("offers %q", low.next)
	}
	d := limitLowDecision(*low, now)
	if d.card.Title != "Claude Code is at 91% of the week" || !strings.Contains(d.card.Summary, "resets at 14:20") {
		t.Fatalf("card: %q %q", d.card.Title, d.card.Summary)
	}
	choices := decisionChoices(d)
	if len(choices) != 2 || choices[0].ID != limitLowContinue || choices[0].Value != "codex" || choices[1].ID != limitLowWait || choices[1].Label != "stay with Claude Code" {
		t.Fatalf("choices: %+v", choices)
	}
	// An old reading says nothing about now.
	q := in.Quotas["claude"]
	q.Stale = true
	in.Quotas["claude"] = q
	if limitLowOf(in, now) != nil {
		t.Fatal("an old reading raised the card")
	}
}

func TestFinishedCardUntilSeen(t *testing.T) {
	w, _ := boardWorkspace(t)
	defer w.Close()
	run := marshal.Run{GoalBinding: "Rate limiting", State: marshal.Closed, TargetRef: "refs/heads/main",
		Settings: marshal.Settings{WorkMode: marshal.WorkModeManual}, Tasks: []marshal.Task{{PlanTaskID: "T1", State: marshal.Merged}}}
	w.openFinished(run, w.marshalPanel().RunID)
	open := func() (console.AttentionItem, bool) {
		q := w.attentionQueue()
		i := slices.IndexFunc(q.items, func(it console.AttentionItem) bool { return it.Card.Kind == decisionFinished })
		if i < 0 {
			return console.AttentionItem{}, false
		}
		return q.items[i], true
	}
	it, ok := open()
	if !ok || it.Card.Title != "Rate limiting is done" || !strings.Contains(it.Card.ChangedNote, "did not run") || it.Tree == "" {
		t.Fatalf("card: %+v", it)
	}
	run.ManualVerificationCommit = "c0ffee"
	if got := finishedOf(run, "RUN-1"); got.title != "Rate limiting is done and checked" {
		t.Fatalf("checked run: %+v", got)
	}
	if _, err := w.decideStateCard(it.Card.Revision, finishedSeen, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := open(); ok {
		t.Fatal("the card stayed after it was seen")
	}
}
