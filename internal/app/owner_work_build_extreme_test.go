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
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// The owner gives a task back in Manual. Its build starts in a new folder with
// what the owner did there, saved or not; the owner's folder stays as it is.
func TestManualBuildStartsFromTheOwnersFolder(t *testing.T) {
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "test")
		t.Setenv("GIT_"+who+"_EMAIL", "test@example.invalid")
	}
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	order := placeManualOrder(t, ctx, r, service, "RUN-taken", ManualOrder{Instructions: "Create order-1.txt."})
	run, rev, err := service.load(ctx, order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	i := taskIndex(run, order.TaskID)
	base := marshalGit(t, r.ProjectRoot(), "rev-parse", "HEAD")
	taken, err := worktree.New(service.Repository, service.Worktrees).Prepare(ctx, model.WorktreeRequest{TaskID: "TASK-taken", Branch: "marshal/taken", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(taken.Path, name), []byte("by the owner\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("committed.txt")
	marshalGit(t, taken.Path, "add", "committed.txt")
	marshalGit(t, taken.Path, "commit", "-m", "by the owner")
	write("unsaved.txt")
	status, before := marshalGit(t, taken.Path, "status", "--porcelain"), run.Tasks[i].Branch
	run.Tasks[i].OwnerWork = &marshal.OwnerWork{Folders: []marshal.OwnerFolder{{Path: taken.Path, BaseCommit: base}}}
	if err := service.save(ctx, order.RunID, run, rev); err != nil {
		t.Fatal(err)
	}

	reply, err := manualStageAt(t, ctx, r, service, order.RunID, "build.skip-tests", order.TaskID)
	if err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build: %q, %v", reply, err)
	}
	if run, err = service.Snapshot(ctx, order.RunID); err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[i]
	if task.Branch == before || task.ResultCommit == "" {
		t.Errorf("the build used %q, before %q, result %q", task.Branch, before, task.ResultCommit)
	}
	for _, name := range []string{"committed.txt", "unsaved.txt", order.TaskID + ".txt"} {
		if !branchHas(t, r.ProjectRoot(), task.ResultCommit, name) {
			t.Errorf("%s is not in the hand-in", name)
		}
	}
	if after := marshalGit(t, taken.Path, "status", "--porcelain"); after != status {
		t.Errorf("the owner's folder was changed: %q, before %q", after, status)
	}
}

// In Auto a hand-in that came back is built again in a new lane. The worker of
// that lane gets what the owner did in the folder too, and is told so.
func TestReturnedAutoTaskGetsTheOwnersWorkAgain(t *testing.T) {
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "test")
		t.Setenv("GIT_"+who+"_EMAIL", "test@example.invalid")
	}
	ctx := t.Context()
	s, repo := marshalFixture(t, 1)
	var got []driver.Request
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		got = append(got, req)
		return nil, os.WriteFile(filepath.Join(req.Worktree, "a.txt"), []byte("done\n"), 0o600)
	}}
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	s.Model = marshalFakeModel{draft: s.Model.(marshalFakeModel).draft, review: marshal.Review{Verdict: marshal.VerdictReturn, Reviewer: "marshal", Reasons: []string{"not finished"}}}
	build := func() {
		t.Helper()
		d, err := s.Dispatch(ctx, "run", "a", "write")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CollectHandIn(ctx, "run", d); err != nil {
			t.Fatal(err)
		}
	}
	build()
	if _, err := s.Review(ctx, "run", "a", knownCharge()); err != nil {
		t.Fatal(err)
	}
	base := marshalGit(t, repo, "rev-parse", "HEAD")
	taken, err := worktree.New(repo, s.Worktrees).Prepare(ctx, model.WorktreeRequest{TaskID: "TASK-taken", Branch: "marshal/taken", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(taken.Path, "a.txt"), []byte("by the owner\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run, rev, err := s.load(ctx, "run")
	if err != nil || run.Tasks[0].State != marshal.Returned {
		t.Fatalf("the hand-in did not come back: %+v, %v", run.Tasks[0], err)
	}
	run.Settings.WorkMode, run.Process05Bound, run.Process05Parallel = marshal.WorkModeAuto, true, true
	run.Tasks[0].OwnerWork = &marshal.OwnerWork{Folders: []marshal.OwnerFolder{{Path: taken.Path, BaseCommit: base}}}
	if err := s.save(ctx, "run", run, rev); err != nil {
		t.Fatal(err)
	}
	build()
	if len(got) != 2 || got[0].Replay != nil {
		t.Fatalf("%d builds, the first with %+v", len(got), got[0].Replay)
	}
	again := got[1]
	if again.Replay == nil || !again.Replay.Owner || !strings.Contains(again.Brief, "The owner of this project worked on this task") {
		t.Fatalf("the new lane does not get the owner's work: %+v", again.Replay)
	}
	if text := marshalGit(t, repo, "show", again.Replay.Result+":a.txt"); text != "by the owner" {
		t.Errorf("the lane gets %q", text)
	}
}
