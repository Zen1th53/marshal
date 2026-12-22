package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/verification"
)

// changeWorker appends to its file. Every worker launched afterwards must
// find the merged a.txt in its worktree.
func changeWorker(t *testing.T, s *MarshalService) {
	t.Helper()
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		if _, err := os.Stat(filepath.Join(req.Worktree, "a.txt")); err != nil {
			t.Errorf("worker of %s does not see the merged work: %v", req.Task.PlanTaskID, err)
		}
		name := filepath.Join(req.Worktree, req.Task.PlanTaskID+".txt")
		old, _ := os.ReadFile(name)
		return nil, os.WriteFile(name, append(old, []byte("changed\n")...), 0600)
	}}
}

// changeFixture is a run whose only task a is merged and that waits for its
// delivery.
func changeFixture(t *testing.T) *MarshalService {
	t.Helper()
	s := mergedRecoveryFixture(t)
	changeWorker(t, s)
	if result, err := s.VerifyMerged(t.Context(), "run", knownCharge()); err != nil || result != verification.VerifiedComplete {
		t.Fatalf("fixture verification: %s %v", result, err)
	}
	run, _, err := s.load(t.Context(), "run")
	if err != nil || run.State != marshal.Verifying || run.Tasks[0].State != marshal.Merged {
		t.Fatalf("fixture is not waiting for delivery: %+v %v", run, err)
	}
	return s
}

func addChangeTask(t *testing.T, d MarshalDraft, id string) MarshalDraft {
	t.Helper()
	d = cloneMarshalDraft(d)
	file, criterion := id+".txt", "file "+id+" exists"
	command := "test -f " + file
	d.Plan.Tasks = append(d.Plan.Tasks, plan.Task{ID: id, Title: "write " + file, Criteria: []string{criterion}, Paths: []string{file}, Mutating: true, Weight: 1, DependsOn: []string{"a"}})
	d.Tasks = append(d.Tasks, marshal.Task{PlanTaskID: id, Worker: "worker", Mode: marshal.Governed, Checks: []marshal.Check{{Command: command, Criteria: []string{criterion}}}, Files: []string{file}, Criteria: []string{criterion}, DependsOn: []string{"a"}})
	checks := map[string][]string{id: {command}}
	for k, v := range d.Plan.Checks {
		checks[k] = v
	}
	d.Plan.Checks = checks
	graph, err := plan.BuildGraph(d.Plan.Tasks)
	if err != nil {
		t.Fatal(err)
	}
	d.Plan.Graph = graph
	return d
}

func rewordFirstTask(d MarshalDraft) MarshalDraft {
	d = cloneMarshalDraft(d)
	d.Tasks[0].Instructions = "write a.txt again"
	d.Plan.Tasks[0].Instructions = d.Tasks[0].Instructions
	return d
}

func buildChange(t *testing.T, s *MarshalService, id string) {
	t.Helper()
	ctx := t.Context()
	d, err := s.Dispatch(ctx, "run", id, "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Review(ctx, "run", id, knownCharge()); err != nil || v != marshal.VerdictAccept {
		t.Fatalf("review %s: %s %v", id, v, err)
	}
	if err = s.Merge(ctx, "run", id); err != nil {
		t.Fatal(err)
	}
}

// The owner changes the goal while the delivery card waits. The published
// plan continues the same run on its merged work, one approval is enough,
// the delivery carries both results, and no run stays open behind it.
func TestChangedPlanBeforeDeliveryContinuesTheRun(t *testing.T) {
	ctx := t.Context()
	s := changeFixture(t)
	before, _, _ := s.load(ctx, "run")
	d := addChangeTask(t, s.Model.(marshalFakeModel).draft, "c")
	d.Plan.ID, d.Plan.Goal.Revision = "PLAN-revised", 2
	run, err := s.StartPlanningFromDraft(ctx, "run", "write files", d, marshal.Budget{})
	if err != nil {
		t.Fatalf("the changed plan was refused before delivery: %v", err)
	}
	if run.State != marshal.Drafting || !run.AmendmentPendingResume || run.Pause == nil || run.Pause.Code != "owner_change" {
		t.Fatalf("the run does not wait for approval of the change: %+v", run)
	}
	snapshot, err := s.PlanApprovalSnapshot(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	run, err = s.ApproveAndResumeAmendment(ctx, "run", snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != marshal.Approved || run.Pause != nil || run.Tasks[0].State != marshal.Merged || run.Tasks[0].ResultCommit != before.Tasks[0].ResultCommit || run.Tasks[1].State != marshal.Queued {
		t.Fatalf("one approval did not continue the run on its merged work: %+v", run)
	}
	buildChange(t, s, "c")
	assertChangeDelivers(t, s, "a.txt", "c.txt")
}

func assertChangeDelivers(t *testing.T, s *MarshalService, files ...string) {
	t.Helper()
	ctx := t.Context()
	if result, err := s.VerifyMerged(ctx, "run", knownCharge()); err != nil || result != verification.VerifiedComplete {
		t.Fatalf("verify the changed run: %s %v", result, err)
	}
	marshalGit(t, s.Repository, "checkout", "--detach")
	if err := deliverAsOwner(t, s, "run"); err != nil {
		t.Fatal(err)
	}
	delivered := strings.Fields(marshalGit(t, s.Repository, "ls-tree", "--name-only", "main"))
	for _, name := range files {
		if !slices.Contains(delivered, name) {
			t.Fatalf("%s was not delivered: %v", name, delivered)
		}
	}
	id, latest, err := s.Store.LatestMarshalRun(ctx, s.ProjectID)
	if err != nil || id != "run" || latest.Value.State != marshal.Closed {
		t.Fatalf("a run stayed open after the delivery: %s %s %v", id, latest.Value.State, err)
	}
}

// An amendment that changes a merged task builds the change on the merged
// work. It used to start the integration over from the base commit.
func TestAmendedMergedTaskBuildsOnTheMergedWork(t *testing.T) {
	ctx := t.Context()
	s := changeFixture(t)
	before, _, _ := s.load(ctx, "run")
	changed := rewordFirstTask(s.Model.(marshalFakeModel).draft)
	s.Model = marshalFakeModel{draft: s.Model.(marshalFakeModel).draft, review: s.Model.(marshalFakeModel).review, amend: changed}
	d, major, err := s.ProposeAmend(ctx, "run", "a say it differently")
	if err != nil || !major {
		t.Fatalf("a change to merged work must wait for the owner: major=%v %v", major, err)
	}
	if _, err = s.ApplyAmendDraft(ctx, "run", "a say it differently", d); err != nil {
		t.Fatal(err)
	}
	run, err := s.Approve(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	if run.State != marshal.Approved || run.Tasks[0].State != marshal.Queued || run.ArtifactRevision != before.ArtifactRevision {
		t.Fatalf("the change does not continue on the merged work: %+v", run)
	}
	if !slices.Contains(run.Tasks[0].PriorMergedResults, before.Tasks[0].ResultCommit) {
		t.Fatalf("the merged result is not the start of the change: %+v", run.Tasks[0])
	}
	buildChange(t, s, "a")
	assertChangeDelivers(t, s, "a.txt")
	if got := marshalGit(t, s.Repository, "show", "main:a.txt"); got != "done\nchanged" {
		t.Fatalf("the merged work was replaced, not changed: %q", got)
	}
}

// A changed plan that no longer names a merged task would leave the owner's
// merged work behind. It is refused by name and the delivery still stands.
func TestChangedPlanMustKeepMergedWork(t *testing.T) {
	ctx := t.Context()
	s := changeFixture(t)
	_, rev, _ := s.load(ctx, "run")
	d := addChangeTask(t, s.Model.(marshalFakeModel).draft, "c")
	d.Tasks, d.Plan.Tasks = d.Tasks[1:], d.Plan.Tasks[1:]
	d.Tasks[0].DependsOn, d.Plan.Tasks[0].DependsOn = nil, nil
	delete(d.Plan.Checks, "a")
	graph, err := plan.BuildGraph(d.Plan.Tasks)
	if err != nil {
		t.Fatal(err)
	}
	d.Plan.Graph = graph
	if _, err := s.StartPlanningFromDraft(ctx, "run", "write files", d, marshal.Budget{}); err == nil || !strings.Contains(err.Error(), "must keep merged task a") {
		t.Fatalf("dropping merged work: %v", err)
	}
	run, after, err := s.load(ctx, "run")
	if err != nil || after != rev || run.State != marshal.Verifying {
		t.Fatalf("a refused plan changed the run: %s rev %d->%d %v", run.State, rev, after, err)
	}
}
