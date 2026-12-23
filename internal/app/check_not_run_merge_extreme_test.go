//go:build !governed

package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/verification"
)

// A check that could not run on the hand-in and passes on the merged result
// reads as passed afterwards.
func TestCheckThatRunsOnlyAtTheMergeHasPassed(t *testing.T) {
	ctx, r, service, result, _ := ownerWorkerProject(t)
	worker := service.Drivers["codex"].(manualTestWorker)
	worker.Check = func(_ context.Context, _ driver.Request, _, command string) marshal.CommandRecord {
		return marshal.CommandRecord{Command: command, ExitCode: 127, Output: "sh: tool: not found"}
	}
	service.Drivers["codex"] = worker
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	if task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID); !task.CheckCouldNotRun() {
		t.Fatalf("after the build the check is %q, %q", task.OwnerCheckState, task.OwnerCheckLine)
	}
	reply, err := manualStageAt(t, ctx, r, service, result.RunID, "merge", result.TaskID)
	if err != nil || !strings.Contains(reply, "Your check passed again at merge.") {
		t.Fatalf("merge = %q, %v", reply, err)
	}
	task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID)
	if task.State != marshal.Merged || task.OwnerCheckOutcome() != marshal.OwnerCheckPassed || task.OwnerCheckLine != "" || len(task.MergeChecksNotRun) > 0 {
		t.Errorf("after the merge: %s, check %q, %q, not run %q", task.State, task.OwnerCheckOutcome(), task.OwnerCheckLine, task.MergeChecksNotRun)
	}
}

// The last run of the approved checks before a delivery records one that could
// not run with its reason; the delivery goes on, and the receipt does not call
// it passed.
func TestDeliveryReceiptOfACheckThatCouldNotRun(t *testing.T) {
	r, ctx, _, _, id, _ := completionRuntimeFixture(t, "complete")
	session, err := r.store.GetVerificationSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	r.requiredIntegrationSources.mu.Lock()
	source := r.requiredIntegrationSources.byRun[session.Binding.RunID]
	r.requiredIntegrationSources.mu.Unlock()
	service, runID := r.Marshal(), source.marshalRunID
	stored, err := r.store.GetMarshalRun(ctx, r.ProjectID(), runID)
	if err != nil {
		t.Fatal(err)
	}
	run := stored.Value
	seedChecksOnlyAcceptedReview(t, r, runID, run)
	run.Settings.ReviewPolicy.CrossReview = marshal.CrossReviewOff
	run.ReviewPolicy = marshal.NewReviewPolicySnapshot(run.Settings.ReviewPolicy, "", "owner", time.Now().UTC())
	if _, err := r.store.SetMarshalRun(ctx, r.ProjectID(), runID, run, stored.Revision); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		record  marshal.CommandRecord
		status  verification.Status
		deliver bool
	}{
		"not found": {marshal.CommandRecord{ExitCode: 127, Output: "sh: tool: not found"}, verification.StatusCouldNotRun, true},
		"timed out": {marshal.CommandRecord{ExitCode: -1, Cut: marshal.CheckCutTimedOut}, verification.StatusCouldNotRun, true},
		"failed":    {marshal.CommandRecord{ExitCode: 1, Output: "FAIL"}, verification.StatusFail, false},
	} {
		service.GovernedCheck = func(_ context.Context, _, _, _, _, command string) marshal.CommandRecord {
			record := tc.record
			record.Command = command
			return record
		}
		receipt, err := service.runChecksOnlyReceipt(ctx, runID, run, source.head, "owner-close")
		if err != nil || len(receipt.Observations) == 0 {
			t.Fatalf("%s: %+v, %v", name, receipt, err)
		}
		if o := receipt.Observations[0]; o.Status != tc.status || (o.Reason != "") != tc.deliver {
			t.Errorf("%s: recorded %s, %q", name, o.Status, o.Reason)
		}
		if receipt.DeliveryEligible() != tc.deliver || receipt.Passed() {
			t.Errorf("%s: deliverable %v, passed %v", name, receipt.DeliveryEligible(), receipt.Passed())
		}
	}
}
