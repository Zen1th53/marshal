//go:build !governed

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// placeManualOrder saves a chat order using the fixture's worker, which writes <task>.txt.
func placeManualOrder(t *testing.T, ctx context.Context, r *Runtime, service *MarshalService, runID string, order ManualOrder) ManualOrderResult {
	t.Helper()
	result, err := r.ManualOrder(ctx, service, CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-" + strings.TrimPrefix(runID, "RUN-"), IdempotencyKey: "GOAL-" + strings.TrimPrefix(runID, "RUN-")}, "", runID, order)
	if err != nil {
		t.Fatalf("order %s: %v", runID, err)
	}
	return result
}

func branchHas(t *testing.T, root, branch, name string) bool {
	t.Helper()
	return strings.Contains("\n"+marshalGit(t, root, "ls-tree", "-r", "--name-only", branch)+"\n", "\n"+name+"\n")
}

// An order given while the owner is on his own branch is built from that
// branch and delivered to it: the project's first branch does not move, and
// the reply names the branch the work is on.
func TestManualOrderDeliversToTheBranchTheOwnerIsOn(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	root := r.ProjectRoot()
	first := marshalGit(t, root, "symbolic-ref", "--short", "HEAD")
	before := marshalGit(t, root, "rev-parse", first)
	marshalGit(t, root, "checkout", "-b", "feature")
	// The owner's own commit on his branch: the order starts from it.
	ownerCommit(t, root, "owner.txt", "on the feature branch\n")
	order := placeManualOrder(t, ctx, r, service, "RUN-feature", ManualOrder{Instructions: "Create order-1.txt.", Files: []string{"order-1.txt"}})
	if reply, err := manualStageAt(t, ctx, r, service, order.RunID, "build.skip-tests", order.TaskID); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build on the owner's branch = %q, %v", reply, err)
	}
	reply, err := manualStageAt(t, ctx, r, service, order.RunID, "merge", order.TaskID)
	// "Delivered." and the settings hint once per project are the v0.8.6
	// wording of a delivery without a final check; the reply still names the
	// branch the work is on (v0.4.13).
	if err != nil || !saysManualDelivered(reply) || !strings.Contains(reply, "The work is on your branch feature") ||
		!strings.Contains(reply, manualFinalCheckSetup) {
		t.Fatalf("merge on the owner's branch = %q, %v", reply, err)
	}
	if _, err := os.Stat(filepath.Join(root, "order-1.txt")); err != nil {
		t.Fatalf("the work is not in the owner's checkout: %v", err)
	}
	if !branchHas(t, root, "feature", "order-1.txt") || !branchHas(t, root, "feature", "owner.txt") {
		t.Fatal("feature does not hold the delivered work on top of the owner's commit")
	}
	if got := marshalGit(t, root, "rev-parse", first); got != before {
		t.Fatalf("%s moved from %s to %s behind the owner's back", first, before, got)
	}
}

// The owner switched to another branch between the order and the merge: the
// work goes to the branch the order was given on, and the reply says which
// branch that is and that the checkout does not have it. It never says
// "your branch" for a branch the owner is not on.
func TestManualMergeNamesTheBranchWhenTheCheckoutIsElsewhere(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	root := r.ProjectRoot()
	first := marshalGit(t, root, "symbolic-ref", "--short", "HEAD")
	marshalGit(t, root, "checkout", "-b", "feature")
	order := placeManualOrder(t, ctx, r, service, "RUN-feature", ManualOrder{Instructions: "Create order-1.txt.", Files: []string{"order-1.txt"}})
	if _, err := manualStageAt(t, ctx, r, service, order.RunID, "build.skip-tests", order.TaskID); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "checkout", first)
	reply, err := manualStageAt(t, ctx, r, service, order.RunID, "merge", order.TaskID)
	if err != nil || !strings.Contains(reply, "The work is on the branch feature") || !strings.Contains(reply, "your checkout is on "+first) || strings.Contains(reply, "on your branch") {
		t.Fatalf("merge with the checkout elsewhere = %q, %v", reply, err)
	}
	if !branchHas(t, root, "feature", "order-1.txt") || branchHas(t, root, first, "order-1.txt") {
		t.Fatal("the work is not on feature alone")
	}
}

// With no branch checked out the order still runs: it is delivered to the
// project's branch and the reply says so.
func TestManualOrderOnADetachedCheckoutSaysWhereTheWorkWent(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	root := r.ProjectRoot()
	first := marshalGit(t, root, "symbolic-ref", "--short", "HEAD")
	marshalGit(t, root, "checkout", "--detach")
	order := placeManualOrder(t, ctx, r, service, "RUN-detached", ManualOrder{Instructions: "Create order-1.txt.", Files: []string{"order-1.txt"}})
	if reply, err := manualStageAt(t, ctx, r, service, order.RunID, "build.skip-tests", order.TaskID); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build on a detached checkout = %q, %v", reply, err)
	}
	reply, err := manualStageAt(t, ctx, r, service, order.RunID, "merge", order.TaskID)
	if err != nil || !strings.Contains(reply, "The work is on the branch "+first) || !strings.Contains(reply, "your checkout is on no branch") {
		t.Fatalf("merge on a detached checkout = %q, %v", reply, err)
	}
	if !branchHas(t, root, first, "order-1.txt") {
		t.Fatalf("%s does not hold the work", first)
	}
}

// The owner amended his last commit after the build (and took a file out of
// it): the merge still delivers. Only the order's own work lands, the file
// the amend removed does not come back, and the commit from before the
// amend does not return to the branch's history.
func TestManualOrderDeliversAfterTheOwnerAmended(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	root := r.ProjectRoot()
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("should not have been committed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", "secret.txt")
	old := ownerCommit(t, root, "owner.txt", "the owner's commit\n")
	order := placeManualOrder(t, ctx, r, service, "RUN-amend", ManualOrder{Instructions: "Create order-1.txt.", Files: []string{"order-1.txt"}})
	if _, err := manualStageAt(t, ctx, r, service, order.RunID, "build.skip-tests", order.TaskID); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "rm", "-q", "secret.txt")
	marshalGit(t, root, "commit", "-q", "--amend", "-m", "owner: owner.txt, reworded")
	reply, err := manualStageAt(t, ctx, r, service, order.RunID, "merge", order.TaskID)
	if err != nil || !saysManualDelivered(reply) || !strings.Contains(reply, "The work is on your branch") ||
		!strings.Contains(reply, manualFinalCheckSetup) {
		t.Fatalf("merge after an amend = %q, %v", reply, err)
	}
	for name, want := range map[string]bool{"order-1.txt": true, "owner.txt": true, "secret.txt": false} {
		_, err := os.Stat(filepath.Join(root, name))
		if (err == nil) != want {
			t.Fatalf("%s in the checkout after the delivery: present=%v, want %v", name, err == nil, want)
		}
	}
	if out := marshalGit(t, root, "rev-list", "HEAD"); strings.Contains(out, old) {
		t.Fatal("the commit from before the amend is back in the branch's history")
	}
	if out := marshalGit(t, root, "log", "-1", "--format=%s", "HEAD~1"); out != "owner: owner.txt, reworded" {
		t.Fatalf("the delivered commit is not on top of the amended one: %q", out)
	}
}

// A build asked for again after the merge, while the delivery still waits,
// says what is left instead of "dispatch is paused".
func TestManualBuildOfAMergedTaskSaysWhatIsLeft(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	root := r.ProjectRoot()
	if _, err := manualStageAt(t, ctx, r, service, first.RunID, "build", first.TaskID); err != nil {
		t.Fatal(err)
	}
	// The owner's own untracked file is in the way of the delivered one.
	if err := os.WriteFile(filepath.Join(root, "order-1.txt"), []byte("the owner's own\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reply, err := manualStageAt(t, ctx, r, service, first.RunID, "merge", first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"Press Enter", "exit status", "git merge", "--ff-only"} {
		if strings.Contains(reply, bad) {
			t.Fatalf("the stopped delivery's reply carries %q: %q", bad, reply)
		}
	}
	if !strings.Contains(reply, "order-1.txt") || !strings.Contains(reply, ManualMergeAction) {
		t.Fatalf("the stopped delivery's reply does not name the file in the way: %q", reply)
	}
	// Asked again with the file still there: the same plain reply, not a
	// raw error.
	again, err := manualStageAt(t, ctx, r, service, first.RunID, "merge", first.TaskID)
	if err != nil || !strings.Contains(again, "order-1.txt") || strings.Contains(again, "exit status") || strings.Contains(again, "Press Enter") {
		t.Fatalf("the repeated merge = %q, %v", again, err)
	}
	_, err = manualStageAt(t, ctx, r, service, first.RunID, "build", first.TaskID)
	if err == nil || strings.Contains(err.Error(), "dispatch is paused") || !strings.Contains(err.Error(), "already built and merged") {
		t.Fatalf("build of a merged task = %v", err)
	}
	if err := os.Remove(filepath.Join(root, "order-1.txt")); err != nil {
		t.Fatal(err)
	}
	done, err := manualStageAt(t, ctx, r, service, first.RunID, "merge", first.TaskID)
	// A delivery without a final check reads "Delivered." (v0.8.6) and, when
	// the task's own check passed again at the merge, says so (v0.8.13).
	if err != nil || !manualDelivered(done) || !strings.Contains(done, manualTaskCheckPassedAtMerge) {
		t.Fatalf("merge once the file is gone = %q, %v", done, err)
	}
}
