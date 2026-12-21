package tui

import (
	"encoding/json"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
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

func TestNamedReviewRestartAfterMerge(t *testing.T) {
	ctx := t.Context()
	w, _ := receiptTestWorkspace(t, "review-restart")
	target := app.MarshalChatMergeTarget{RunID: "RUN-review", TaskID: "a"}
	task := marshal.Task{PlanTaskID: "a", State: marshal.HandedIn, ResultCommit: "head"}
	b := app.OwnerSequenceTask{PlanID: "PLAN-review", PlanVersion: 1, Attempt: 1, Commit: "head", Digest: app.TaskCommandDigest(task), Reviewer: "codex"}
	seq := ownerSequence{Steps: []ownerSequenceStep{{MarshalChatMergeTarget: target, Binding: b, Stage: "review", Reviewer: "codex"}, {MarshalChatMergeTarget: target, Binding: b, Stage: "merge"}}}
	task.State, task.EvidenceAttemptBase = marshal.Accepted, 1
	run := marshal.Run{PlanID: b.PlanID, PlanVersion: 1, State: marshal.Reviewing, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{task}}
	_, rev := seedMarshalRunForReceiptTest(t, w, target.RunID, run)
	if _, err := w.store.SetMarshalHandIn(ctx, target.RunID, "a", 2, marshal.HandIn{ResultCommit: "head"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.store.SetMarshalReview(ctx, target.RunID, "a", 2, marshal.Review{Reviewer: "marshal:codex", Verdict: marshal.VerdictAccept}); err != nil {
		t.Fatal(err)
	}
	result, err := w.runOwnerSequenceStep(ctx, seq, 0, false, "review")
	if err != nil || !result.OK {
		t.Fatal(result, err)
	}
	seq.Results, seq.Running = []ownerSequenceResult{result}, true
	data, err := json.Marshal(seq)
	if err != nil {
		t.Fatal(err)
	}
	var saved ownerSequence
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	for _, attempt := range []int{2, 1, 3} {
		run.Tasks[0].State, run.Tasks[0].EvidenceAttemptBase = marshal.Merged, attempt-1
		rev, err = w.store.SetMarshalRun(ctx, w.projectID, target.RunID, run, rev)
		if err != nil {
			t.Fatal(err)
		}
		got, err := w.runOwnerSequenceStep(ctx, saved, 1, true, "merge")
		if err != nil || got.OK != (attempt == 2) {
			t.Errorf("attempt %d: %+v %v", attempt, got, err)
		}
	}
}
