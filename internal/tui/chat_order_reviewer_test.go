package tui

import (
	"encoding/json"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestPlainChatNamedReviewer(t *testing.T) {
	steps := parseChatOrder("Review order-1 with Codex")
	if len(steps) != 1 || steps[0].stage != "review" || steps[0].name != "order-1" || steps[0].reviewer != "codex" {
		t.Fatalf("named review = %+v", steps)
	}
	for _, text := range []string{"review it with Codex", "do not review order-1 with Codex", "review order-1 with unknown", "review order-1 with Codex if ready"} {
		if got := parseChatOrder(text); len(got) != 0 {
			t.Errorf("unexpected local order for %q: %+v", text, got)
		}
	}
}

// A compound order keeps the reviewer the owner named on its review clause,
// and "merge it" still binds to the reviewed task, not to "order-1 with Codex".
func TestCompoundOrderKeepsTheNamedReviewer(t *testing.T) {
	steps := parseChatOrder("Review order-1 with Codex then merge it")
	if len(steps) != 2 || steps[0].stage != "review" || steps[0].name != "order-1" || steps[0].reviewer != "codex" ||
		steps[1].stage != "merge" || steps[1].name != "order-1" || steps[1].reviewer != "" {
		t.Fatalf("compound named review = %+v", steps)
	}
	steps = parseChatOrder("review order-1 and order-2 using claude, then merge them")
	if len(steps) != 4 || steps[0].reviewer != "claude" || steps[1].reviewer != "claude" || steps[0].name != "order-1" || steps[1].name != "order-2" {
		t.Fatalf("two named reviews = %+v", steps)
	}
	// Words that name no provider stay part of the task reference.
	if task, reviewer := splitNamedReviewer("the task with tests"); task != "the task with tests" || reviewer != "" {
		t.Fatalf("split = %q, %q", task, reviewer)
	}
}

// The saved review-then-merge order binds the task without the reviewer words
// and keeps the reviewer on the review step only, through its saved JSON.
func TestSavedOrderKeepsTheNamedReviewer(t *testing.T) {
	parts := parseOwnerSequence("Review order-1 with Codex then merge it")
	if len(parts) == 0 {
		t.Fatal("not a saved review sequence")
	}
	runs := map[string]marshal.Run{"RUN-1": {PlanID: "plan", PlanVersion: 1, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "order-1", State: marshal.HandedIn, ResultCommit: "abc"}}}}
	seq, err := bindOwnerSequence(parts, "RUN-1", runs)
	if err != nil || len(seq.Steps) != 2 {
		t.Fatalf("bound sequence = %+v, %v", seq, err)
	}
	review, merge := seq.Steps[0], seq.Steps[1]
	if review.Stage != "review" || review.TaskID != "order-1" || review.RunID != "RUN-1" || review.Refusal != "" || review.Reviewer != "codex" {
		t.Fatalf("review step = %+v", review)
	}
	if merge.Stage != "merge" || merge.TaskID != "order-1" || merge.Reviewer != "" || merge.Binding.Reviewer != "codex" || review.Binding.Reviewer != "codex" {
		t.Fatalf("merge step = %+v", merge)
	}
	raw, err := json.Marshal(seq)
	if err != nil {
		t.Fatal(err)
	}
	var saved ownerSequence
	if err := json.Unmarshal(raw, &saved); err != nil || saved.Steps[0].Reviewer != "codex" {
		t.Fatalf("saved sequence = %s, %v", raw, err)
	}
}
