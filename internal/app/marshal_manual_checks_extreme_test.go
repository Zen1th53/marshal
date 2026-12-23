//go:build !governed

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/verification"
)

// manualFinalCheckRun is a Manual run ready for its final check: order "kept"
// is merged and order "dropped" was dropped by the owner after its hand-in.
// The kept order's check fails once the returned file exists.
func manualFinalCheckRun(t *testing.T) (ctx context.Context, r *Runtime, service *MarshalService, kept, dropped ManualOrderResult, refuse string) {
	t.Helper()
	manualReviewStub(t)
	ctx, r, service = manualOrderProject(t, func() bool { return true })
	service.IndependentVerify = func(_ context.Context, run marshal.Run, head string, session verification.Session) (marshal.VerifierEvidence, error) {
		return marshal.VerifierEvidence{SessionID: "fresh-verifier-session", FreshSession: true, Reviewer: "verifier:test", Provider: "test", Commit: head, Verdict: "pass", Findings: []string{"checked"}, InputDigest: verifierInputDigest(run, head, session)}, nil
	}
	refuse = filepath.Join(t.TempDir(), "refuse")
	dropped = placeManualOrder(t, ctx, r, service, "RUN-final", ManualOrder{Title: "Dropped", Instructions: "Create order-1.txt.", Acceptance: []string{"the dropped file exists"}, Files: []string{"order-1.txt"}, Check: "test -f order-1.txt"})
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
	kept, err := r.ManualOrder(ctx, service, envelope, dropped.RunID, "RUN-final-2", ManualOrder{Title: "Kept", Instructions: "Create order-2.txt.", Acceptance: []string{"the kept file exists"}, Files: []string{"order-2.txt"}, Check: "test -f order-2.txt && test ! -f " + refuse})
	if err != nil || kept.RunID != dropped.RunID {
		t.Fatalf("second order = %+v, %v", kept, err)
	}
	for _, step := range [][2]string{{"build", dropped.TaskID}, {"build", kept.TaskID}, {"merge", kept.TaskID}, {"drop", dropped.TaskID}} {
		if reply, err := manualStageAt(t, ctx, r, service, kept.RunID, step[0], step[1]); err != nil {
			t.Fatalf("%s %s = %q, %v", step[0], step[1], reply, err)
		}
	}
	if run, err := service.Snapshot(ctx, kept.RunID); err != nil || run.State != marshal.Verifying {
		t.Fatalf("run before the final check = %s, %v", run.State, err)
	}
	return ctx, r, service, kept, dropped, refuse
}

func manualRefusedFinalCheck(t *testing.T) (context.Context, *Runtime, *MarshalService, string) {
	t.Helper()
	ctx, r, service, kept, _, refuse := manualFinalCheckRun(t)
	if err := os.WriteFile(refuse, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	reply, err := manualStageAt(t, ctx, r, service, kept.RunID, "check", "")
	if err != nil || !strings.Contains(reply, marshal.VerificationNotAccepted) {
		t.Fatalf("refused final check = %q, %v", reply, err)
	}
	if !strings.Contains(reply, "/marshal close") {
		t.Errorf("the refusal does not say how to deliver anyway: %q", reply)
	}
	return ctx, r, service, kept.RunID
}

// A task the owner dropped is not in the run: the final check judges only
// what was merged.
func TestManualFinalCheckLeavesOutADroppedTask(t *testing.T) {
	ctx, r, service, kept, _, _ := manualFinalCheckRun(t)
	reply, err := manualStageAt(t, ctx, r, service, kept.RunID, "check", "")
	if err != nil || !strings.Contains(reply, "Final check passed") {
		t.Fatalf("final check after a drop = %q, %v", reply, err)
	}
	if reply, err := manualStageAt(t, ctx, r, service, kept.RunID, "close", ""); err != nil || !strings.Contains(reply, "Run delivered") || strings.Contains(reply, "no passing final check") {
		t.Fatalf("delivery after a passed final check = %q, %v", reply, err)
	}
}

// A final check the owner chose to run never traps the delivery, and the
// record never reads as if the check had accepted the result.
func TestManualDeliveryAfterARefusedFinalCheck(t *testing.T) {
	ctx, r, service, runID := manualRefusedFinalCheck(t)
	reply, err := manualStageAt(t, ctx, r, service, runID, "close", "")
	if err != nil || !strings.Contains(reply, "Run delivered") || !strings.Contains(reply, "the final check did not accept") {
		t.Fatalf("delivery after a refused final check = %q, %v", reply, err)
	}
	if !branchHas(t, r.ProjectRoot(), "HEAD", "order-2.txt") {
		t.Fatal("the merged work did not reach the owner's branch")
	}
	run, err := service.Snapshot(ctx, runID)
	if err != nil || run.State != marshal.Closed || run.Pause != nil || run.DeliveryKind != "manual_unverified" || run.ManualVerificationCommit != "" {
		t.Fatalf("delivered run = %s, pause %+v, kind %q, verified %q, %v", run.State, run.Pause, run.DeliveryKind, run.ManualVerificationCommit, err)
	}
	if notice := ManualDeliveryNotice(ctx, r.Store(), r.ProjectID(), runID, run); !strings.Contains(notice, "the final check did not accept") {
		t.Fatalf("delivery notice = %q", notice)
	}
	history, err := service.Store.MarshalDecisions(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	recorded := false
	for _, e := range history {
		if e.Type == events.EventTypeMarshalRunClosed {
			reason, _ := e.Data["final_check_reason"].(string)
			recorded = e.Data["final_check"] == "not accepted" && strings.Contains(reason, "the kept file exists")
		}
	}
	if !recorded {
		t.Fatal("the delivery record does not say the final check refused the result")
	}
}

// A check that passed once and then refused the same commit on a rerun counts
// as refused: the earlier pass does not make the delivery look checked.
func TestManualDeliveryAfterAPassThenARefusal(t *testing.T) {
	ctx, r, service, kept, _, refuse := manualFinalCheckRun(t)
	if reply, err := manualStageAt(t, ctx, r, service, kept.RunID, "check", ""); err != nil || !strings.Contains(reply, "Final check passed") {
		t.Fatalf("first final check = %q, %v", reply, err)
	}
	if err := os.WriteFile(refuse, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if reply, err := manualStageAt(t, ctx, r, service, kept.RunID, "check", ""); err != nil || !strings.Contains(reply, marshal.VerificationNotAccepted) {
		t.Fatalf("second final check = %q, %v", reply, err)
	}
	if reply, err := manualStageAt(t, ctx, r, service, kept.RunID, "close", ""); err != nil || !strings.Contains(reply, "the final check did not accept") {
		t.Fatalf("delivery = %q, %v", reply, err)
	}
	if run, err := service.Snapshot(ctx, kept.RunID); err != nil || run.DeliveryKind != "manual_unverified" || run.ManualVerificationCommit != "" {
		t.Fatalf("the delivery reads as checked: kind %q, verified %q, %v", run.DeliveryKind, run.ManualVerificationCommit, err)
	}
}

// A check that stopped before a verdict is not called a refusal.
func TestManualDeliveryAfterAStoppedFinalCheck(t *testing.T) {
	ctx, r, service, kept, _, _ := manualFinalCheckRun(t)
	service.VerifierProvider = nil
	if reply, err := manualStageAt(t, ctx, r, service, kept.RunID, "check", ""); err == nil {
		t.Fatalf("a check with no checker answered %q", reply)
	}
	reply, err := manualStageAt(t, ctx, r, service, kept.RunID, "close", "")
	if err != nil || !strings.Contains(reply, "Run delivered") || !strings.Contains(reply, "the final check did not finish") || strings.Contains(reply, "did not accept") {
		t.Fatalf("delivery after a stopped final check = %q, %v", reply, err)
	}
}

// A run paused for anything else is not delivered by close.
func TestManualCloseDoesNotDeliverAnotherPause(t *testing.T) {
	ctx, r, service, kept, _, _ := manualFinalCheckRun(t)
	run, rev, err := service.load(ctx, kept.RunID)
	if err != nil {
		t.Fatal(err)
	}
	pauseMarshal(&run, marshal.Pause{Reason: "operator requested stop", ResumeState: marshal.Verifying, Action: marshal.PauseResume})
	if err := service.save(ctx, kept.RunID, run, rev); err != nil {
		t.Fatal(err)
	}
	if reply, err := manualStageAt(t, ctx, r, service, kept.RunID, "close", ""); err == nil {
		t.Fatalf("a run the owner stopped was delivered: %q", reply)
	}
	if branchHas(t, r.ProjectRoot(), "HEAD", "order-2.txt") {
		t.Fatal("the stopped run reached the owner's branch")
	}
}

// A merge refused for its check leaves the review state alone, so the build
// the Board advises next is admitted.
func TestManualRefusedMergeKeepsTheReviewState(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first, second := manualSharedFileRun(t, manualCheckFailsOnMergedWork, false)
	runID := first.RunID
	if _, err := manualStageAt(t, ctx, r, service, runID, "merge", first.TaskID); err != nil {
		t.Fatal(err)
	}
	if reply, err := manualStageAt(t, ctx, r, service, runID, "merge", second.TaskID); err != nil || !strings.Contains(reply, "was not merged") {
		t.Fatalf("merge = %q, %v", reply, err)
	}
	if got := manualTaskOf(t, ctx, service, runID, second.TaskID).State; got != marshal.HandedIn {
		t.Fatalf("a refused merge left the task %s, want %s", got, marshal.HandedIn)
	}
	history, err := service.Store.MarshalDecisions(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range history {
		if e.TaskID == second.TaskID && e.Type == events.EventTypeMarshalTaskAccepted {
			t.Fatalf("a refused merge recorded an acceptance: %v", e.Data)
		}
	}
	if reply, err := manualStageAt(t, ctx, r, service, runID, "build", second.TaskID); err != nil {
		t.Fatalf("the advised rebuild was refused: %q, %v", reply, err)
	}
}

// A hand-in built with --skip-tests can be reviewed, and the reviewer is told
// that no check ran.
func TestManualReviewOfASkippedCheckHandIn(t *testing.T) {
	for _, tt := range []struct{ name, check, reason string }{
		{"no check set", "", "no check set"},
		{"check set", "test -f order-1.txt", "checks skipped (--skip-tests)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := manualReviewStub(t)
			ctx, r, service := manualOrderProject(t, func() bool { return true })
			// Keep each prompt the reviewer reads.
			stub := strings.TrimSuffix(calls, ".calls")
			script, err := os.ReadFile(stub)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(stub, []byte(strings.Replace(string(script), "cat >/dev/null", `cat >> "$0.prompt"`, 1)), 0o700); err != nil {
				t.Fatal(err)
			}
			order := placeManualOrder(t, ctx, r, service, "RUN-skip", ManualOrder{Title: "Skip", Instructions: "Create order-1.txt.", Acceptance: []string{"order-1.txt exists"}, Files: []string{"order-1.txt"}, Check: tt.check})
			if _, err := manualStageAt(t, ctx, r, service, order.RunID, "build.skip-tests", order.TaskID); err != nil {
				t.Fatal(err)
			}
			reply, err := manualStageAt(t, ctx, r, service, order.RunID, "review", order.TaskID)
			if err != nil || !strings.Contains(reply, "Review passed") {
				t.Fatalf("review = %q, %v", reply, err)
			}
			prompt, err := os.ReadFile(stub + ".prompt")
			if err != nil || !strings.Contains(string(prompt), "No check was run on this hand-in: "+tt.reason) {
				t.Fatalf("the reviewer was not told that no check ran (%v)", err)
			}
			if task := manualTaskOf(t, ctx, service, order.RunID, order.TaskID); task.CheckPassed() || !strings.Contains(task.CheckLine(), "check not run: "+tt.reason) {
				t.Fatalf("after the review the check reads %q", task.CheckLine())
			}
		})
	}
}

// A review cut off when Marshal's process ended says so after the restart and
// can be ordered again.
func TestManualReviewInterruptedByARestartIsDescribedAndOfferedAgain(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, order.RunID, "build", order.TaskID); err != nil {
		t.Fatal(err)
	}
	// The process dies while the review runs: its attempt stays unfinished.
	now := time.Now().UTC()
	if err := r.Store().StartManualAttempt(ctx, r.ProjectID(), marshal.ManualAttempt{RequestID: "killed-review", RunID: order.RunID, TaskID: order.TaskID, Stage: "review", Phase: "reviewing hand-in", Started: now, Deadline: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	root := r.ProjectRoot()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	run, err := r.Store().GetMarshalRun(t.Context(), r.ProjectID(), order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := run.Value.Tasks[0]
	wait := task.PendingReviewWait(MarshalReviewAttempt(task))
	if task.State != marshal.HandedIn || wait == nil || wait.Provider != "" || !strings.Contains(wait.Description(), "review stopped: Marshal was closed") {
		t.Fatalf("after the restart: state %s, review %+v", task.State, wait)
	}
}

// After a restart a chat order resumes its review by itself while the Boards
// also offer "review again": together they are still one review.
func TestManualReviewAgainAndAResumedChatOrderReviewOnce(t *testing.T) {
	calls := manualReviewStub(t)
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, order.RunID, "build", order.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := service.recordClosedReview(ctx, marshal.ManualAttempt{RunID: order.RunID, TaskID: order.TaskID, Stage: "review"}); err != nil {
		t.Fatal(err)
	}
	run, rev, err := service.load(ctx, order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[taskIndex(run, order.TaskID)]
	if task.PendingReviewWait(MarshalReviewAttempt(task)) == nil {
		t.Fatal("the closed review left no notice")
	}
	resumed := WithOwnerSequenceTask(WithMarshalChatOrder(ctx), OwnerSequenceTask{PlanID: run.PlanID, PlanVersion: run.PlanVersion, Digest: TaskCommandDigest(task), Attempt: 1, Commit: task.ResultCommit})
	again := WithManualReviewTarget(ctx, TaskCommandDigest(task)) // as the Boards order it
	type answer struct {
		reply string
		err   error
	}
	answers := make(chan answer, 2)
	for _, c := range []context.Context{resumed, again} {
		go func() {
			reply, err := r.ManualRunStage(c, service, order.RunID, rev, "review", order.TaskID)
			answers <- answer{reply, err}
		}()
	}
	already := 0
	for range 2 {
		a := <-answers
		if a.err != nil {
			t.Errorf("review = %q, %v", a.reply, a.err)
		}
		if strings.Contains(a.reply, "already reviewed; no new review ran") {
			already++
			if !strings.Contains(a.reply, "is accepted") {
				t.Errorf("the second order's answer hides the acceptance: %q", a.reply)
			}
		}
	}
	if already != 1 {
		t.Errorf("%d of two orders were answered with the existing review, want one", already)
	}
	// One review is the Marshal's turn and the cross-review's.
	turns, err := os.ReadFile(calls)
	if err != nil || strings.Count(string(turns), "turn") != 2 {
		t.Fatalf("model turns = %q, %v; want those of one review", turns, err)
	}
	if after := manualTaskOf(t, ctx, service, order.RunID, order.TaskID); after.State != marshal.Accepted || after.ReviewWait != nil {
		t.Fatalf("after the review: state %s, notice %+v", after.State, after.ReviewWait)
	}
}

// An owner stop and a deadline are not reported as Marshal closing.
func TestManualReviewStoppedByTheOwnerIsNotCalledAShutdown(t *testing.T) {
	calls := manualReviewStub(t)
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, order.RunID, "build", order.TaskID); err != nil {
		t.Fatal(err)
	}
	stub := strings.TrimSuffix(calls, ".calls")
	if err := os.WriteFile(stub, []byte(fixtureProbes+"exec sleep 60\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	go func() {
		for i := 0; i < 600; i++ {
			if ok, _ := r.StopManualAttempt(context.WithoutCancel(ctx), order.RunID, "stop-review"); ok {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	if reply, err := manualStageAt(t, WithManualAttemptRequest(ctx, "stop-review"), r, service, order.RunID, "review", order.TaskID); !IsManualAttemptStopped(err) {
		t.Fatalf("stopped review = %q, %v", reply, err)
	}
	task := manualTaskOf(t, ctx, service, order.RunID, order.TaskID)
	wait := task.PendingReviewWait(MarshalReviewAttempt(task))
	if wait == nil || !strings.Contains(wait.Description(), "stopped by owner") || strings.Contains(wait.Description(), "closed") {
		t.Fatalf("review wait after the owner's stop = %+v", wait)
	}
}

// A checker that answers "fail" has refused the result: it is not a check that
// stopped, before the delivery and after it.
func TestManualCheckerRefusalIsAVerdict(t *testing.T) {
	ctx, r, service, kept, _, _ := manualFinalCheckRun(t)
	service.IndependentVerify = func(_ context.Context, run marshal.Run, head string, session verification.Session) (marshal.VerifierEvidence, error) {
		finding := "The kept file is empty"
		return marshal.VerifierEvidence{SessionID: "fresh-verifier-session", FreshSession: true, Reviewer: "verifier:test", Provider: "test", Commit: head, Verdict: "fail", Findings: []string{finding}, InputDigest: verifierInputDigest(run, head, session)},
			&finalCheckRefusedError{head: head, findings: []string{finding}, text: "independent verification refused"}
	}
	reply, err := manualStageAt(t, ctx, r, service, kept.RunID, "check", "")
	if err != nil || !strings.Contains(reply, marshal.VerificationNotAccepted+" The kept file is empty.") || !strings.Contains(reply, "/marshal close") {
		t.Fatalf("refused final check = %q, %v", reply, err)
	}
	reply, err = manualStageAt(t, ctx, r, service, kept.RunID, "close", "")
	if err != nil || !strings.Contains(reply, "the final check did not accept the result. The kept file is empty.") {
		t.Fatalf("delivery after the refusal = %q, %v", reply, err)
	}
}
