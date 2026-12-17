//go:build !governed

package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// manualSharedFileRun is one default-edition Manual run with two orders that
// both change shared.txt, a file of twelve lines on the owner's branch. The
// first order's worker rewrites line 1. The second order's worker rewrites
// line 11, which Git merges with the first change without a conflict, or
// line 1 too when conflict is set, which Git cannot merge. secondCheck is
// the second order's check.
func manualSharedFileRun(t *testing.T, secondCheck func(first string) string, conflict bool) (context.Context, *Runtime, *MarshalService, ManualOrderResult, ManualOrderResult) {
	t.Helper()
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	var base strings.Builder
	for i := 1; i <= 12; i++ {
		base.WriteString("line " + string(rune('a'+i-1)) + "\n")
	}
	ownerCommit(t, r.ProjectRoot(), "shared.txt", base.String())
	firstTask := ""
	service.Drivers = map[string]driver.Driver{"codex": manualTestWorker{driver.Governed{Provider: "codex",
		Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
			path := filepath.Join(req.Worktree, "shared.txt")
			old, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			lines := strings.Split(string(old), "\n")
			at := 10
			if conflict || req.Task.PlanTaskID == firstTask {
				at = 0
			}
			lines[at] = "changed by " + req.Task.PlanTaskID
			return nil, os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600)
		},
		Check: func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
			return fixtureCheckRunner(ctx, "", "", "", dir, command)
		}}}}
	first := placeManualOrder(t, ctx, r, service, "RUN-order", ManualOrder{Title: "Change the top of shared.txt", Instructions: "Change line 1 of shared.txt.", Acceptance: []string{"shared.txt names the task"}, Files: []string{"shared.txt"}, Check: "grep -q 'changed by' shared.txt"})
	firstTask = first.TaskID
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
	second, err := r.ManualOrder(ctx, service, envelope, first.RunID, "RUN-order-2", ManualOrder{Title: "Change the end of shared.txt", Instructions: "Change line 11 of shared.txt.", Acceptance: []string{"shared.txt names the task"}, Files: []string{"shared.txt"}, Check: secondCheck(first.TaskID)})
	if err != nil || second.RunID != first.RunID {
		t.Fatalf("second order = %+v, %v", second, err)
	}
	for _, id := range []string{first.TaskID, second.TaskID} {
		if reply, err := manualStageAt(t, ctx, r, service, first.RunID, "build", id); err != nil || !strings.Contains(reply, "Build finished") {
			t.Fatalf("build of %s = %q, %v", id, reply, err)
		}
	}
	return ctx, r, service, first, second
}

// manualCheckFailsOnMergedWork is a check that passes on the task's own
// build and fails, with sixty lines of output and exit 3, once the first
// task's change is in the tree too.
func manualCheckFailsOnMergedWork(first string) string {
	return "if grep -q 'changed by " + first + "' shared.txt; then i=0; while [ $i -lt 60 ]; do echo \"check output line $i\"; i=$((i+1)); done; echo CHECK-OUTPUT-END; exit 3; fi"
}

func manualCheckPasses(string) string { return "grep -q 'changed by' shared.txt" }

func manualTaskOf(t *testing.T, ctx context.Context, service *MarshalService, runID, taskID string) marshal.Task {
	t.Helper()
	run, err := service.Snapshot(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		t.Fatalf("task %s is not in run %s", taskID, runID)
	}
	return run.Tasks[i]
}

// manualMergeOutcome is the recorded outcome of the latest merge step of
// taskID: what the Activity line of that step says.
func manualMergeOutcome(t *testing.T, ctx context.Context, r *Runtime, runID, taskID string) string {
	t.Helper()
	attempts, err := r.Store().ManualAttempts(ctx, r.ProjectID(), runID)
	if err != nil {
		t.Fatal(err)
	}
	// Newest first.
	for _, a := range attempts {
		if a.Stage == "merge" && a.TaskID == taskID {
			return a.Outcome
		}
	}
	t.Fatalf("no merge step of %s was recorded", taskID)
	return ""
}

// A check that fails at the merge refuses the merge with the whole reason and
// the check's whole output, in the answer and in the step's Activity outcome,
// and the finished hand-in stays a finished hand-in: nothing is sent back for
// rework.
func TestManualMergeCheckFailureKeepsHandInAndSaysWhy(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first, second := manualSharedFileRun(t, manualCheckFailsOnMergedWork, false)
	runID := first.RunID
	built := manualTaskOf(t, ctx, service, runID, second.TaskID)
	if reply, err := manualStageAt(t, ctx, r, service, runID, "merge", first.TaskID); err != nil || !strings.Contains(reply, "is merged") {
		t.Fatalf("merge of %s = %q, %v", first.TaskID, reply, err)
	}
	reply, err := manualStageAt(t, ctx, r, service, runID, "merge", second.TaskID)
	if err != nil {
		t.Fatalf("a refused merge is an answer, not an error: %v", err)
	}
	for _, want := range []string{second.TaskID + " was not merged", "(exit 3)", "check output line 0", "check output line 59", "CHECK-OUTPUT-END", "/marshal edit " + second.TaskID + " check"} {
		if !strings.Contains(reply, want) {
			t.Fatalf("merge answer lacks %q: %q", want, reply)
		}
	}
	if strings.Contains(reply, "…") {
		t.Fatalf("merge answer is cut off: %q", reply)
	}
	// The first line alone is the whole reason: it is what one Activity line shows.
	if line, _, _ := strings.Cut(reply, "\n"); !strings.Contains(line, "check output line 59 CHECK-OUTPUT-END") {
		t.Fatalf("the first line of the answer does not hold the check's whole output: %q", line)
	}
	outcome := manualMergeOutcome(t, ctx, r, runID, second.TaskID)
	if !strings.HasPrefix(outcome, "not merged: ") || !strings.Contains(outcome, "(exit 3)") || !strings.Contains(outcome, "check output line 0 ") || !strings.Contains(outcome, "check output line 59 CHECK-OUTPUT-END") || strings.Contains(outcome, "\n") {
		t.Fatalf("Activity outcome of the refused merge = %q", outcome)
	}
	after := manualTaskOf(t, ctx, service, runID, second.TaskID)
	if after.State != marshal.Accepted || after.ResultCommit != built.ResultCommit || after.ResultCommit == "" || len(after.ReturnsByAgent) != 0 {
		t.Fatalf("the hand-in did not stay a finished hand-in: state %s, result %q (built %q), returns %v", after.State, after.ResultCommit, built.ResultCommit, after.ReturnsByAgent)
	}
	history, err := service.Store.MarshalDecisions(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range history {
		if e.TaskID == second.TaskID && (e.Type == events.EventTypeMarshalTaskReturned || e.Type == events.EventTypeMarshalTaskReassigned) {
			t.Fatalf("the failed merge-time check sent the hand-in back: %s %v", e.Type, e.Data)
		}
	}
}

// After a merge refused for its check, the owner changes the check and merges
// the same hand-in: no rebuild and no replacement task.
func TestManualMergeAfterCheckEditMergesTheKeptHandIn(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first, second := manualSharedFileRun(t, manualCheckFailsOnMergedWork, false)
	runID := first.RunID
	built := manualTaskOf(t, ctx, service, runID, second.TaskID)
	if reply, err := manualStageAt(t, ctx, r, service, runID, "merge", first.TaskID); err != nil || !strings.Contains(reply, "is merged") {
		t.Fatalf("merge of %s = %q, %v", first.TaskID, reply, err)
	}
	if reply, err := manualStageAt(t, ctx, r, service, runID, "merge", second.TaskID); err != nil || !strings.Contains(reply, "was not merged") {
		t.Fatalf("merge with the failing check = %q, %v", reply, err)
	}
	reply, err := r.ManualEditTask(ctx, service, runID, second.TaskID, ManualTaskEdit{Check: "grep -q 'changed by " + second.TaskID + "' shared.txt"})
	if err != nil || !strings.Contains(reply, "is now checked with") {
		t.Fatalf("edit of the check = %q, %v", reply, err)
	}
	run, err := service.Snapshot(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	edited := run.Tasks[taskIndex(run, second.TaskID)]
	if len(run.Tasks) != 2 || edited.State != marshal.Accepted || edited.ResultCommit != built.ResultCommit {
		t.Fatalf("the check edit changed more than the check: %d tasks, state %s, result %q (built %q)", len(run.Tasks), edited.State, edited.ResultCommit, built.ResultCommit)
	}
	if reply, err := manualStageAt(t, ctx, r, service, runID, "merge", second.TaskID); err != nil || !manualDelivered(reply) {
		t.Fatalf("merge after the check edit = %q, %v", reply, err)
	}
	got, err := os.ReadFile(filepath.Join(r.ProjectRoot(), "shared.txt"))
	if err != nil || !strings.Contains(string(got), "changed by "+first.TaskID) || !strings.Contains(string(got), "changed by "+second.TaskID) {
		t.Fatalf("shared.txt on the owner's branch = %q, %v", got, err)
	}
}

// Another task merged first and changed the same file, but Git merges the two
// changes without a conflict and the task's check passes on the result:
// MARSHAL merges the hand-in itself, with the review it already has and no
// new one.
func TestManualMergeOfCleanSameFileChangeIsMergedWithItsReview(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first, second := manualSharedFileRun(t, manualCheckPasses, false)
	runID := first.RunID
	if _, err := manualStageAt(t, ctx, r, service, runID, "review", second.TaskID); err != nil {
		t.Fatalf("review of %s: %v", second.TaskID, err)
	}
	reviewed, err := r.Store().GetMarshalReview(ctx, runID, second.TaskID, MarshalReviewAttempt(manualTaskOf(t, ctx, service, runID, second.TaskID)))
	if err != nil {
		t.Fatalf("the review of %s was not stored: %v", second.TaskID, err)
	}
	if reply, err := manualStageAt(t, ctx, r, service, runID, "merge", first.TaskID); err != nil || !strings.Contains(reply, "is merged") {
		t.Fatalf("merge of %s = %q, %v", first.TaskID, reply, err)
	}
	// A review of the merged result would come through the cross-review.
	fresh := 0
	cross := service.CrossReview
	service.CrossReview = func(ctx context.Context, task marshal.Task, h marshal.HandIn, c marshal.Control) (marshal.Review, string, error) {
		fresh++
		return cross(ctx, task, h, c)
	}
	reply, err := manualStageAt(t, ctx, r, service, runID, "merge", second.TaskID)
	if err != nil || !manualDelivered(reply) {
		t.Fatalf("merge of the cleanly merging %s = %q, %v", second.TaskID, reply, err)
	}
	merged := manualTaskOf(t, ctx, service, runID, second.TaskID)
	if merged.State != marshal.Merged || len(merged.ReturnsByAgent) != 0 {
		t.Fatalf("%s after its merge: state %s, returns %v", second.TaskID, merged.State, merged.ReturnsByAgent)
	}
	if fresh != 0 {
		t.Fatalf("the merge asked for %d new review(s) of a hand-in whose check passed on the merged work", fresh)
	}
	kept, err := r.Store().GetMarshalReview(ctx, runID, second.TaskID, MarshalReviewAttempt(merged))
	if err != nil || kept.Value.Verdict != reviewed.Value.Verdict || kept.Value.Reviewer != reviewed.Value.Reviewer {
		t.Fatalf("the review was not kept: %+v, %v (was %+v)", kept.Value, err, reviewed.Value)
	}
	got, err := os.ReadFile(filepath.Join(r.ProjectRoot(), "shared.txt"))
	if err != nil || !strings.Contains(string(got), "changed by "+first.TaskID) || !strings.Contains(string(got), "changed by "+second.TaskID) {
		t.Fatalf("shared.txt on the owner's branch = %q, %v", got, err)
	}
}

// Two changes of the same line are a real conflict: the merge is refused with
// the file named and asks for a rebuild on the merged work.
func TestManualMergeRealConflictAsksForRebuild(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first, second := manualSharedFileRun(t, manualCheckPasses, true)
	runID := first.RunID
	if reply, err := manualStageAt(t, ctx, r, service, runID, "merge", first.TaskID); err != nil || !strings.Contains(reply, "is merged") {
		t.Fatalf("merge of %s = %q, %v", first.TaskID, reply, err)
	}
	reply, err := manualStageAt(t, ctx, r, service, runID, "merge", second.TaskID)
	if err != nil {
		t.Fatalf("merge of the conflicting %s: %v", second.TaskID, err)
	}
	// v0.9.7: a refused merge says so ("The merge of X was refused: ...").
	for _, want := range []string{"The merge of " + second.TaskID + " was refused", "shared.txt", "conflict", "/marshal build " + second.TaskID} {
		if !strings.Contains(reply, want) {
			t.Fatalf("conflict answer lacks %q: %q", want, reply)
		}
	}
	if state := manualTaskOf(t, ctx, service, runID, second.TaskID).State; state != marshal.Returned && state != marshal.Reassigned {
		t.Fatalf("%s after a real conflict = %s, want it back for a rebuild", second.TaskID, state)
	}
	// v0.9.7: Activity also says the merge was refused and why.
	if outcome := manualMergeOutcome(t, ctx, r, runID, second.TaskID); !strings.HasPrefix(outcome, "The merge of "+second.TaskID+" was refused") || !strings.Contains(outcome, "shared.txt") {
		t.Fatalf("Activity outcome of the conflicting merge = %q", outcome)
	}
}

// The owner changes the check of a task that is not merged: the task, its
// hand-in and its plan entry stay and only the check is new. A merged task's
// check can no longer change.
func TestManualEditCheckChangesTheCheckOfAnUnmergedTask(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	runID, taskID := order.RunID, order.TaskID
	if reply, err := manualStageAt(t, ctx, r, service, runID, "build", taskID); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build = %q, %v", reply, err)
	}
	built := manualTaskOf(t, ctx, service, runID, taskID)
	if _, err := r.ManualEditTask(ctx, service, runID, taskID, ManualTaskEdit{Check: "  "}); err == nil {
		t.Fatal("an edit with an empty check was taken")
	}
	reply, err := r.ManualEditTask(ctx, service, runID, taskID, ManualTaskEdit{Check: "test -s order-1.txt"})
	if err != nil || !strings.Contains(reply, taskID+" is now checked with: test -s order-1.txt") || !strings.Contains(reply, "hand-in is kept") {
		t.Fatalf("edit of the check = %q, %v", reply, err)
	}
	run, err := service.Snapshot(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	edited := run.Tasks[taskIndex(run, taskID)]
	if len(run.Tasks) != 1 || edited.State != marshal.HandedIn || edited.ResultCommit != built.ResultCommit || edited.Branch != built.Branch {
		t.Fatalf("the check edit changed more than the check: %d tasks, state %s, result %q, branch %q", len(run.Tasks), edited.State, edited.ResultCommit, edited.Branch)
	}
	if len(edited.Checks) != 1 || edited.Checks[0].Command != "test -s order-1.txt" || !slices.Equal(edited.Checks[0].Criteria, edited.Criteria) || !slices.Equal(edited.Criteria, built.Criteria) {
		t.Fatalf("checks after the edit = %+v, criteria %v (were %v)", edited.Checks, edited.Criteria, built.Criteria)
	}
	p, err := service.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil || !slices.Equal(p.Checks[taskID], []string{"test -s order-1.txt"}) {
		t.Fatalf("the plan's checks for %s = %v, %v", taskID, p.Checks[taskID], err)
	}
	if reply, err := r.ManualEditTask(ctx, service, runID, taskID, ManualTaskEdit{Check: "test -s order-1.txt"}); err != nil || !strings.Contains(reply, "nothing changed") {
		t.Fatalf("the same check again = %q, %v", reply, err)
	}
	if reply, err := manualStageAt(t, ctx, r, service, runID, "merge", taskID); err != nil || !manualDelivered(reply) {
		t.Fatalf("merge after the check edit = %q, %v", reply, err)
	}
	// The build ran the earlier check, not this one: the acceptance must not
	// say the task's checks passed.
	history, err := service.Store.MarshalDecisions(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	accepted := false
	for _, e := range history {
		if e.Type == events.EventTypeMarshalTaskAccepted && e.TaskID == taskID {
			accepted = true
			if got, _ := e.Data[AcceptedChecksKey].(string); got != AcceptedChecksNotRun {
				t.Fatalf("acceptance after the check edit records checks %q, want %q", got, AcceptedChecksNotRun)
			}
		}
	}
	if !accepted {
		t.Fatal("the merge order recorded no acceptance")
	}
	if _, err := r.ManualEditTask(ctx, service, runID, taskID, ManualTaskEdit{Check: "true"}); err == nil || !strings.Contains(err.Error(), "can no longer change") {
		t.Fatalf("check edit of a merged task = %v, want a refusal", err)
	}
}

// An acceptance record says how the worker's checks ended, so Activity can
// say "checks passed" only when they did: a hand-in built without its checks
// is recorded as not run, one whose checks passed as passed.
func TestManualAcceptanceRecordsHowTheChecksEnded(t *testing.T) {
	for _, tc := range []struct{ stage, want string }{{"build", AcceptedChecksPassed}, {"build.skip-tests", AcceptedChecksNotRun}} {
		t.Run(tc.stage, func(t *testing.T) {
			manualReviewStub(t)
			ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
			if reply, err := manualStageAt(t, ctx, r, service, order.RunID, tc.stage, order.TaskID); err != nil || !strings.Contains(reply, "Build finished") {
				t.Fatalf("%s = %q, %v", tc.stage, reply, err)
			}
			if reply, err := manualStageAt(t, ctx, r, service, order.RunID, "merge", order.TaskID); err != nil || !manualDelivered(reply) {
				t.Fatalf("merge = %q, %v", reply, err)
			}
			history, err := service.Store.MarshalDecisions(ctx, order.RunID)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, e := range history {
				if e.Type == events.EventTypeMarshalTaskAccepted && e.TaskID == order.TaskID {
					found = true
					if got, _ := e.Data[AcceptedChecksKey].(string); got != tc.want {
						t.Fatalf("acceptance after %s records checks %q, want %q", tc.stage, got, tc.want)
					}
				}
			}
			if !found {
				t.Fatal("the merge order recorded no acceptance")
			}
		})
	}
}

func TestManualMergeRunsEditedCheckOnUnchangedBase(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	runID, taskID := order.RunID, order.TaskID
	for _, stage := range []string{"build", "accept-unreviewed"} {
		if reply, err := manualStageAt(t, ctx, r, service, runID, stage, taskID); err != nil {
			t.Fatalf("%s = %q, %v", stage, reply, err)
		}
	}
	before := manualTaskOf(t, ctx, service, runID, taskID)
	if before.State != marshal.Accepted || before.ResultCommit == "" {
		t.Fatalf("missing accepted hand-in: %+v", before)
	}
	command := "printf '%s\\n' '/Users/checkuser/work /home/checkuser/log checkuser@example.org CHECK-FAILED'; exit 17"
	if _, err := r.ManualEditTask(ctx, service, runID, taskID, ManualTaskEdit{Check: command}); err != nil {
		t.Fatal(err)
	}
	reply, err := manualStageAt(t, ctx, r, service, runID, "merge", taskID)
	if err != nil || !strings.Contains(reply, "was not merged") {
		t.Fatalf("merge = %q, %v", reply, err)
	}
	for _, got := range []string{reply, manualMergeOutcome(t, ctx, r, runID, taskID)} {
		if !strings.Contains(got, "(exit 17)") || !strings.Contains(got, "The check's output: ~/work ~/log <email> CHECK-FAILED") || strings.Contains(got, "checkuser") {
			t.Fatalf("incorrect failure output: %q", got)
		}
	}
	after := manualTaskOf(t, ctx, service, runID, taskID)
	if after.State != marshal.Accepted || after.ResultCommit != before.ResultCommit || len(after.ReturnsByAgent) != 0 {
		t.Fatalf("failed check changed the accepted hand-in: %+v", after)
	}
}

// manualDelivered reports whether a Manual merge or close reply says the work
// was delivered: "<task> is merged and delivered" after a verified run, or,
// since v0.8.6, a line "Delivered." (with the settings hint once per project)
// when the run has no final check; a review advice line may come first.
func manualDelivered(reply string) bool {
	if strings.Contains(reply, "merged and delivered") {
		return true
	}
	for _, line := range strings.Split(reply, "\n") {
		if line == ManualDeliveryNoFinalCheck || strings.HasPrefix(line, ManualDeliveryNoFinalCheck+" ") || strings.HasPrefix(line, ManualDeliveryNoFinalCheck+"|") {
			return true
		}
	}
	return false
}
