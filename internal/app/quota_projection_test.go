package app

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

func TestPlanQuotaProjectionPreservesBudgetTotal(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	quotas := []usage.Quota{{
		Provider: "codex",
		Known:    true,
		Windows: []usage.Window{
			{Label: "5h", LeftPercent: 45, ResetsAt: now.Add(2 * time.Hour)},
			{Label: "wk", LeftPercent: 19, ResetsAt: time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC)},
		},
	}}
	got, low := PlanQuotaText(quotas, []string{"codex"}, 18, now)
	want := "Limits: codex weekly 19% left (resets Nov 21 09:00), 5h 45% left — this plan has 18 tasks. Below 20% left: codex weekly."
	if got != want || !low {
		t.Fatalf("projection = %q low=%v, want %q", got, low, want)
	}
}

func TestQuotaResumeWaitInvokesResumeOnce(t *testing.T) {
	until := time.Now().Add(time.Hour)
	now := time.Now()
	var resumes int
	resumed := AwaitQuotaResume(
		context.Background(),
		until,
		func() time.Time { return now },
		func(context.Context, time.Time) bool {
			now = until
			return true
		},
		func() bool { return false },
		func(context.Context) { resumes++ },
	)
	if !resumed || resumes != 1 {
		t.Fatalf("resumed=%v calls=%d, want one resume", resumed, resumes)
	}
}

func TestLowQuotaWarningsRemainDeduplicated(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	quotas := []usage.Quota{{
		Provider: "agy",
		Known:    true,
		Windows:  []usage.Window{{Label: "Claude and GPT 5h", LeftPercent: 12, ResetsAt: now.Add(2 * time.Hour)}},
	}}
	warned := map[string]LimitWarned{}
	if got := LowQuotaNotes(quotas, nil, warned, now); len(got) != 1 {
		t.Fatalf("first warning = %q", got)
	}
	if got := LowQuotaNotes(quotas, nil, warned, now.Add(time.Minute)); len(got) != 0 {
		t.Fatalf("duplicate warning = %q", got)
	}
}
