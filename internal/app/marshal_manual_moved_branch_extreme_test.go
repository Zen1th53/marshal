//go:build !governed

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// ownerCommit is the owner's own commit on the project branch, as the free
// Manual chat makes one on a plain order.
func ownerCommit(t *testing.T, root, name, content string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", name)
	marshalGit(t, root, "commit", "-m", "owner: "+name)
	return marshalGit(t, root, "rev-parse", "HEAD")
}

func manualStageAt(t *testing.T, ctx context.Context, r *Runtime, service *MarshalService, runID, name, task string) (string, error) {
	t.Helper()
	row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return r.ManualRunStage(ctx, service, runID, row.Revision, name, task)
}

// The owner's bar: the branch moves in Manual mode (a plain order commits, or
// another order delivers), and an order saved before that still builds,
// merges and delivers, as the owner's own git work would.
func TestManualOrderBuildsAfterTheBranchMoved(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	root := r.ProjectRoot()
	ownerCommit(t, root, "owner.txt", "the owner's own commit\n")
	reply, err := manualStageAt(t, ctx, r, service, first.RunID, "build", first.TaskID)
	if err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build after the owner's commit = %q, %v", reply, err)
	}
	reply, err = manualStageAt(t, ctx, r, service, first.RunID, "merge", first.TaskID)
	if err != nil || !saysManualDelivered(reply) {
		t.Fatalf("merge after the owner's commit = %q, %v", reply, err)
	}
	for _, name := range []string{"owner.txt", "order-1.txt"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("%s is not on the owner's branch: %v", name, err)
		}
	}
}

// A task the review sent back is built again after the branch moved.
func TestManualReturnedOrderRebuildsAfterTheBranchMoved(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, first.RunID, "build", first.TaskID); err != nil {
		t.Fatal(err)
	}
	// The owner sends the hand-in back.
	if _, err := service.ReturnByUser(ctx, first.RunID, first.TaskID, "redo it"); err != nil {
		t.Fatal(err)
	}
	ownerCommit(t, r.ProjectRoot(), "owner.txt", "the owner's own commit\n")
	if reply, err := manualStageAt(t, ctx, r, service, first.RunID, "build", first.TaskID); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("rebuild of a returned task after the owner's commit = %q, %v", reply, err)
	}
	if reply, err := manualStageAt(t, ctx, r, service, first.RunID, "merge", first.TaskID); err != nil || !saysManualDelivered(reply) {
		t.Fatalf("merge of the rebuilt task = %q, %v", reply, err)
	}
}

// A branch rewritten so it no longer holds the order's starting commit (the
// owner reset or rebased it) refuses no build: the worker starts from the
// order's commit, and the merge puts the order's own work on top of the
// branch as it is now.
func TestManualOrderOnARewrittenBranchStillBuildsAndDelivers(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	root := r.ProjectRoot()
	old := marshalGit(t, root, "rev-parse", "HEAD")
	marshalGit(t, root, "commit", "--amend", "-m", "Add fixture metadata, reworded")
	ownerCommit(t, root, "owner.txt", "rewritten history\n")
	if reply, err := manualStageAt(t, ctx, r, service, first.RunID, "build", first.TaskID); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build on a rewritten branch = %q, %v", reply, err)
	}
	reply, err := manualStageAt(t, ctx, r, service, first.RunID, "merge", first.TaskID)
	if err != nil || !saysManualDelivered(reply) {
		t.Fatalf("merge on a rewritten branch = %q, %v", reply, err)
	}
	for _, name := range []string{"owner.txt", "order-1.txt"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("%s is not on the owner's branch: %v", name, err)
		}
	}
	if strings.Contains(marshalGit(t, root, "rev-list", "HEAD"), old) {
		t.Fatal("the rewritten commit is back in the branch's history")
	}
}

// Work that changes the same lines the rewrite changed does not fit: the
// merge says so in plain words and the branch is untouched.
func TestManualOrderOnARewrittenBranchSaysAConflict(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	root := r.ProjectRoot()
	if _, err := manualStageAt(t, ctx, r, service, first.RunID, "build", first.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "order-1.txt"), []byte("the owner's own version\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", "order-1.txt")
	marshalGit(t, root, "commit", "--amend", "-m", "Add fixture metadata and my own order-1.txt")
	before := marshalGit(t, root, "rev-parse", "HEAD")
	reply, err := manualStageAt(t, ctx, r, service, first.RunID, "merge", first.TaskID)
	if err != nil || !strings.Contains(reply, "was rewritten since this run started") || !strings.Contains(reply, "redo the order") || strings.Contains(reply, "exit status") {
		t.Fatalf("merge of work that does not fit = %q, %v", reply, err)
	}
	if got := marshalGit(t, root, "rev-parse", "HEAD"); got != before {
		t.Fatal("the branch moved although the delivery stopped")
	}
}

// The second task of a Manual tasks run builds after the owner committed
// between the first task's merge and the second build, and the last merge
// delivers both on top of the owner's commit.
func TestManualTasksRunSecondTaskBuildsAfterTheBranchMoved(t *testing.T) {
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("/"+statepath.DirName+"/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", ".gitignore", "CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml")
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
		draft.Tasks[i].Mode = marshal.Native
	}
	service := r.Marshal()
	strongFixtureProviders(t, r, service, "worker")
	service.Model = &manualPlanningSpy{draft: draft, MarshalModel: fixture.Model, direct: true}
	service.ApprovalActor = func(context.Context, string, string) (string, error) { return "owner", nil }
	if _, _, err := r.ManualTasks(ctx, service, "two", goal, "", nil); err != nil {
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
	worker := fixture.Drivers["worker"].(driver.Governed)
	worker.Check = func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
		return fixtureCheckRunner(ctx, "", "", "", dir, command)
	}
	service.Drivers = map[string]driver.Driver{draft.Tasks[0].Worker: manualTestWorker{worker}}
	for _, step := range []struct{ name, task string }{{"build.skip-tests", "a"}, {"merge", "a"}} {
		if _, err := manualStageAt(t, ctx, r, service, "two", step.name, step.task); err != nil {
			t.Fatalf("%s %s: %v", step.name, step.task, err)
		}
	}
	ownerCommit(t, root, "owner.txt", "between the tasks\n")
	if _, err := manualStageAt(t, ctx, r, service, "two", "build.skip-tests", "b"); err != nil {
		t.Fatalf("second task after the owner's commit: %v", err)
	}
	reply, err := manualStageAt(t, ctx, r, service, "two", "merge", "b")
	if err != nil || !saysManualDelivered(reply) {
		t.Fatalf("last merge = %q, %v", reply, err)
	}
	for _, name := range []string{"owner.txt", "a.txt", "b.txt"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("%s is not on the owner's branch: %v", name, err)
		}
	}
}

// Auto keeps its gate: a branch that moved after approval refuses the build.
func TestAutoBuildStillRefusesAMovedBranch(t *testing.T) {
	f, repo := marshalFixture(t, 1)
	ctx := t.Context()
	if _, err := f.StartPlanning(ctx, "auto", "goal", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Approve(ctx, "auto"); err != nil {
		t.Fatal(err)
	}
	ownerCommit(t, repo, "owner.txt", "moved\n")
	_, err := f.Dispatch(ctx, "auto", "a", "write")
	var refusal *LaunchBaseRefusalError
	if err == nil || !(errors.As(err, &refusal) || strings.Contains(err.Error(), "approved delivery base changed")) {
		t.Fatalf("Auto dispatch on a moved branch = %v", err)
	}
}

// The owner's bar: instruction, CI and agent-settings files are the owner's
// to edit in Manual mode, committed or not, as with the provider's own CLI.
// Neither a build nor a merge stops for them, and the integrity monitor
// raises no alert for the run.
func TestManualOrderIgnoresGoverningFileEdits(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	root := r.ProjectRoot()
	ownerCommit(t, root, "CLAUDE.md", "the owner's rules\n")
	if reply, err := manualStageAt(t, ctx, r, service, first.RunID, "build", first.TaskID); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build after a committed CLAUDE.md = %q, %v", reply, err)
	}
	if err := os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte("edited, not committed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".claude", "settings.local.json"), []byte(`{"permissions":{"allow":["Bash(go test:*)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := service.CheckGoverningIntegrity(ctx, first.RunID); err != nil {
		t.Fatalf("integrity monitor on a Manual run = %v", err)
	}
	reply, err := manualStageAt(t, ctx, r, service, first.RunID, "merge", first.TaskID)
	if err != nil || !saysManualDelivered(reply) {
		t.Fatalf("merge after governing edits = %q, %v", reply, err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "CLAUDE.md")); string(got) != "edited, not committed\n" {
		t.Fatalf("the owner's uncommitted CLAUDE.md changed: %q", got)
	}
}

// Auto keeps its governing-file baseline.
func TestAutoBuildStillRefusesGoverningFileEdits(t *testing.T) {
	f, repo := marshalFixture(t, 1)
	ctx := t.Context()
	if _, err := f.StartPlanning(ctx, "auto", "goal", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Approve(ctx, "auto"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "CLAUDE.md"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.CheckGoverningIntegrity(ctx, "auto"); err == nil || !strings.Contains(err.Error(), "governing files changed") {
		t.Fatalf("Auto integrity check = %v", err)
	}
	if _, err := f.Dispatch(ctx, "auto", "a", "write"); err == nil || !strings.Contains(err.Error(), "governing files changed") {
		t.Fatalf("Auto dispatch after a governing edit = %v", err)
	}
}

// An order given without files never takes the configuration the owner's
// tools or the free chat load and run; an order may still name it.
func TestManualOrderDefaultScopeLeavesToolConfigurationOut(t *testing.T) {
	_, r, _, _ := manualOrderFixture(t, func() bool { return true })
	root := r.ProjectRoot()
	for _, name := range []string{".mcp.json", ".envrc", "opencode.json", ".vscode/settings.json", ".husky/pre-commit", ".githooks/pre-push", "notes.md"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		marshalGit(t, root, "add", "-f", name)
	}
	marshalGit(t, root, "commit", "-m", "tool configuration")
	files, err := manualOrderScope(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if marshal.UnnamedOrderOnly(f) {
			t.Fatalf("default scope takes %q", f)
		}
	}
	if !strings.Contains(strings.Join(files, ","), "notes.md") {
		t.Fatalf("default scope lost an ordinary file: %q", files)
	}
	if err := (ManualOrder{Instructions: "Add the MCP server.", Files: []string{".mcp.json"}}).Validate(); err != nil {
		t.Fatalf("an order naming .mcp.json = %v", err)
	}
}

// saysManualDelivered reports a Manual merge reply that says the run was
// delivered. Since v0.8.6 a delivery with no final check reads "Delivered."
// (with the settings hint once per project); one with a final check says
// "<task> is merged and delivered" and where the work is.
func saysManualDelivered(reply string) bool {
	return strings.HasPrefix(reply, ManualDeliveryNoFinalCheck) || strings.Contains(reply, " "+ManualDeliveryNoFinalCheck) || strings.Contains(reply, "merged and delivered")
}
