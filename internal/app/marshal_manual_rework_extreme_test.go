//go:build !governed

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// manualTasksFixture is a default-edition Manual tasks run "two" with tasks
// a and b, approved and wired like TestManualTasksRunSecondTaskBuildsAfterTheBranchMoved.
// Both tasks may change shared.txt; each worker appends its task ID to it and
// writes <task>.txt.
func manualTasksFixture(t *testing.T) (context.Context, *Runtime, *MarshalService) {
	t.Helper()
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("/"+statepath.DirName+"/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "shared.txt"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", ".gitignore", "shared.txt", "CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml")
	marshalGit(t, root, "commit", "-m", "Add fixture metadata")
	if _, err := Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	local, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx = local.Context(ctx)
	goal, err := r.CommandCreateGoal(ctx, CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-two", IdempotencyKey: "two"}, "Write two files")
	if err != nil {
		t.Fatal(err)
	}
	fixture, _ := marshalFixture(t, 2)
	draft := fixture.Model.(marshalFakeModel).draft
	draft.Plan.ProjectID = projectid.ID(r.ProjectIdentity())
	for i := range draft.Tasks {
		id := draft.Tasks[i].PlanTaskID
		files := []string{"shared.txt", id + ".txt"}
		draft.Tasks[i].Mode = marshal.Native
		draft.Tasks[i].Files = files
		draft.Tasks[i].DependsOn = nil
		draft.Plan.Tasks[i].Paths = files
		draft.Plan.Tasks[i].DependsOn = nil
	}
	draft.Plan.Graph, _ = plan.BuildGraph(draft.Plan.Tasks)
	service := r.Marshal()
	service.Model = &manualPlanningSpy{draft: draft, MarshalModel: fixture.Model, direct: true}
	service.ApprovalActor = func(context.Context, string, string) (string, error) { return "owner", nil }
	if _, err := r.ManualTasks(ctx, service, "two", goal, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Approve(ctx, "two"); err != nil {
		t.Fatal(err)
	}
	service.GateState = fixture.GateState
	service.Reviewer, service.CrossReview = fixture.Reviewer, fixture.CrossReview
	service.Verify, service.VerifierProvider = fixture.Verify, fixture.VerifierProvider
	if service.ModelProvider == "" {
		service.ModelProvider = fixture.ModelProvider
	}
	service.IndependentVerify = fixture.IndependentVerify
	worker := driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		shared := filepath.Join(req.Worktree, "shared.txt")
		old, err := os.ReadFile(shared)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(shared, append(old, []byte(req.Task.PlanTaskID+"\n")...), 0o600); err != nil {
			return nil, err
		}
		return nil, os.WriteFile(filepath.Join(req.Worktree, req.Task.PlanTaskID+".txt"), []byte("done\n"), 0o600)
	}}
	service.Drivers = map[string]driver.Driver{draft.Tasks[0].Worker: manualTestWorker{worker}}
	return ctx, r, service
}

// The owner's bar: a Manual task that could not merge because another task
// changed the same file is built again on top of the merged work. Its new
// diff holds only its own change (it used to "delete" the merged code, so
// the merge failed again), and the merge then delivers both.
func TestManualReworkAfterMergeConflictStartsFromMergedWork(t *testing.T) {
	ctx, r, service := manualTasksFixture(t)
	for _, step := range []struct{ name, task string }{{"build.skip-tests", "a"}, {"build.skip-tests", "b"}, {"merge", "a"}} {
		if _, err := manualStageAt(t, ctx, r, service, "two", step.name, step.task); err != nil {
			t.Fatalf("%s %s: %v", step.name, step.task, err)
		}
	}
	reply, err := manualStageAt(t, ctx, r, service, "two", "merge", "b")
	if err != nil {
		t.Fatalf("merge b over a: %v", err)
	}
	if !strings.Contains(reply, "was not merged") || !strings.Contains(reply, "shared.txt") || strings.Contains(reply, "says why") {
		t.Fatalf("merge refusal reply does not say why in plain words: %q", reply)
	}
	if reply, err = manualStageAt(t, ctx, r, service, "two", "build.skip-tests", "b"); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("rebuild of b = %q, %v", reply, err)
	}
	run, err := service.Snapshot(ctx, "two")
	if err != nil {
		t.Fatal(err)
	}
	b := run.Tasks[taskIndex(run, "b")]
	if diff := marshalGit(t, r.ProjectRoot(), "diff", "--name-only", b.BaseCommit, b.ResultCommit); strings.Contains(diff, "a.txt") {
		t.Fatalf("rebuilt b's diff touches the merged a.txt:\n%s", diff)
	}
	if reply, err = manualStageAt(t, ctx, r, service, "two", "merge", "b"); err != nil || !strings.Contains(reply, "merged and delivered") {
		t.Fatalf("merge of the rebuilt b = %q, %v", reply, err)
	}
	root := r.ProjectRoot()
	if got, _ := os.ReadFile(filepath.Join(root, "shared.txt")); string(got) != "base\na\nb\n" {
		t.Fatalf("shared.txt on the owner's branch = %q", got)
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("%s is not on the owner's branch: %v", name, err)
		}
	}
}

// A merge whose delivery conflicts with the owner's branch says the reason
// and its ways on (redo the order, or merge again once the branch change is
// taken back), without git's own output.
func TestManualDeliveryConflictSaysRedoInPlainWords(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, first.RunID, "build", first.TaskID); err != nil {
		t.Fatal(err)
	}
	ownerCommit(t, r.ProjectRoot(), "order-1.txt", "the owner's own version\n")
	reply, err := manualStageAt(t, ctx, r, service, first.RunID, "merge", first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reply, "changed the same files") || !strings.Contains(reply, "redo the order") || !strings.Contains(reply, "merge it again") || strings.Contains(reply, "CONFLICT") {
		t.Fatalf("delivery conflict reply = %q", reply)
	}
}
