package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The task card shows what the worker was told, what it is judged against,
// where the work is and the last review (dogfood D3), scrollable in the
// Board's answer box.
func TestTaskCardShowsInstructionsCriteriaWhereAndReview(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 30, 0, 0, time.Local)
	d := taskDetail{
		task: marshal.Task{
			PlanTaskID: "order-1", Branch: "marshal/run-1/order-1", ResultCommit: "0123456789abcdef",
			Instructions:    "Make __init__.py export resolve.\nKeep the tests.",
			Criteria:        []string{"go test ./... passes", "resolve is exported"},
			Checks:          []marshal.Check{{Command: "go test ./..."}},
			WorkerSelection: &marshal.WorkerSelection{SelectedModel: "gpt-6.2"},
		},
		attempt:  &marshal.ManualAttempt{Stage: "review", Started: now.Add(-9 * time.Minute), Finished: now.Add(-5 * time.Minute), Outcome: "review advises changes"},
		review:   &marshal.Review{Verdict: "return", Reviewer: "claude", Reasons: []string{"The hand-in is a stub: " + strings.Repeat("only package archconform, ", 8)}},
		worktree: "/p/.marshal/worktrees/order-1",
	}
	b := vm.Board{Tasks: []vm.Task{{ID: "order-1", Title: "Export resolve", State: "review", Writer: "codex", Reviewer: "claude", Files: "pkg/__init__.py"}}}
	text := pageRowDetails(b, "task:order-1", now) + "\n" + strings.Join(d.lines(now), "\n")
	for _, want := range []string{"model: gpt-6.2", "Instructions\nMake __init__.py export resolve.\nKeep the tests.", "Acceptance criteria\n- go test ./... passes\n- resolve is exported",
		"Check\n$ go test ./...", "branch: marshal/run-1/order-1", "worktree: /p/.marshal/worktrees/order-1", "hand-in commit: 0123456789ab",
		"Last step\nreview ended " + now.Add(-5*time.Minute).Format("15:04") + " (5m ago) · review advises changes", "Last review\nreturn · by claude\n- The hand-in is a stub"} {
		if !strings.Contains(text, want) {
			t.Fatalf("card text lacks %q:\n%s", want, text)
		}
	}
	v := boardVisual{}
	lines, more := v.answerOverlay(text, false, 60, 14, 0)
	got := StripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(got, "order-1 · Export resolve") || !strings.Contains(got, "INSTRUCTIONS") || more == 0 || !strings.Contains(got, "j/k scroll") || !strings.Contains(got, "Esc closes") {
		t.Fatalf("card box (more %d):\n%s", more, got)
	}
	all, _ := v.answerOverlay(text, false, 60, 200, 0)
	full := StripANSI(strings.Join(all, "\n"))
	if !strings.Contains(full, "LAST REVIEW") || !strings.Contains(full, "only package archconform, only") {
		t.Fatalf("card box lost the review:\n%s", full)
	}
	for _, l := range all {
		if VisibleLen(l) > 60 {
			t.Fatalf("row wider than the box: %q", StripANSI(l))
		}
	}
}
