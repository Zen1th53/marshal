//go:build !governed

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
)

// D5/D12/D20: a hand-in that touches a file outside the task's list is not
// kept, and the reply says why, where the work is and how to widen the task.
// The owner's edit widens the very list the scope gate checks, and the next
// build of the same task is kept. A return whose reason names a file widens
// the list too.
func TestManualOwnerEditWidensTheScopeTheGateChecks(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	var worktree string
	service.Drivers = map[string]driver.Driver{"codex": manualTestWorker{driver.Governed{Provider: "codex",
		Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
			worktree = req.Worktree
			if err := os.WriteFile(filepath.Join(req.Worktree, req.Task.PlanTaskID+".txt"), []byte("done\n"), 0o600); err != nil {
				return nil, err
			}
			// The fix needs a test file the plan forgot.
			if err := os.MkdirAll(filepath.Join(req.Worktree, "tests"), 0o700); err != nil {
				return nil, err
			}
			return nil, os.WriteFile(filepath.Join(req.Worktree, "tests", "expect.txt"), []byte(req.Task.PlanTaskID+"\n"), 0o600)
		},
		Check: func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
			return fixtureCheckRunner(ctx, "", "", "", dir, command)
		}}}}
	order := placeManualOrder(t, ctx, r, service, "RUN-edit", ManualOrder{Instructions: "Create order-1.txt.", Files: []string{"order-1.txt"}, Acceptance: []string{"order-1.txt exists"}, Check: "test -f order-1.txt"})
	runID, taskID := order.RunID, order.TaskID
	stage := func(name string) (string, error) {
		t.Helper()
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), runID)
		if err != nil {
			t.Fatal(err)
		}
		return r.ManualRunStage(ctx, service, runID, row.Revision, name, taskID)
	}
	_, err := stage("build")
	if err == nil || !strings.Contains(err.Error(), "out of scope file: tests/expect.txt") || !strings.Contains(err.Error(), "kept: commit") || !strings.Contains(err.Error(), "/marshal files "+taskID) {
		t.Fatalf("out-of-scope hand-in = %v", err)
	}
	relativeTree, relErr := filepath.Rel(service.Repository, worktree)
	if relErr != nil {
		t.Fatal(relErr)
	}
	if strings.Contains(err.Error(), worktree) || !strings.Contains(err.Error(), relativeTree) {
		t.Fatal("returned hand-in should identify the worktree relative to the project")
	}
	// The work the reply names is really there.
	_, rest, _ := strings.Cut(err.Error(), "kept: commit ")
	commit, rest, _ := strings.Cut(rest, " on branch ")
	branch, _, _ := strings.Cut(rest, " (")
	marshalGit(t, r.ProjectRoot(), "merge-base", "--is-ancestor", commit, branch)
	reply, err := r.ManualEditTask(ctx, service, runID, taskID, ManualTaskEdit{AddFiles: []string{"tests/expect.txt"}, AddCriteria: []string{"tests/expect.txt names the task"}, Note: "coordinate with order-2"})
	if err != nil || !strings.Contains(reply, "tests/expect.txt") {
		t.Fatalf("edit = %q, %v", reply, err)
	}
	run, err := service.Snapshot(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[taskIndex(run, taskID)]
	brief := MarshalTaskBrief(task, BriefContext{})
	if !strings.Contains(brief, "tests/expect.txt") || !strings.Contains(brief, "names the task") || !strings.Contains(brief, "coordinate with order-2") {
		t.Fatalf("the worker's brief does not carry the edited contract:\n%s", brief)
	}
	if _, err := stage("build"); err != nil {
		t.Fatalf("build after widening: %v", err)
	}
	run, err = service.Snapshot(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if st := run.Tasks[taskIndex(run, taskID)].State; st != marshal.HandedIn {
		t.Fatalf("task after the widened build = %s", st)
	}
	// A return that names a new file widens the scope for the rework.
	if err := os.WriteFile(filepath.Join(r.ProjectRoot(), "later.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ReturnByUser(ctx, runID, taskID, "You may also edit `later.txt`."); err != nil {
		t.Fatal(err)
	}
	run, err = service.Snapshot(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if files := run.Tasks[taskIndex(run, taskID)].Files; !slices.Contains(files, "later.txt") {
		t.Fatalf("return did not widen the scope: %v", files)
	}
}

func TestManualReasonFilesNamesOnlyProjectPaths(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "pkg"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	task := marshal.Task{Files: []string{"a.go"}}
	got := manualReasonFiles(root, task, "Edit main.go, pkg/new_test.go and a.go (e.g. see https://x.y/z.go); not ../etc.go or nothere/x.go.")
	if !slices.Equal(got, []string{"main.go", "pkg/new_test.go"}) {
		t.Fatalf("files = %v", got)
	}
}

// A reason never adds a reserved or excluded path, Git's or Marshal's
// folder, a path outside the project, or a file named after a negation.
func TestManualReasonFilesSkipsReservedOutsideAndNegated(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	for _, dir := range []string{".github/workflows", ".git", ".marshal", "pkg"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{".github/workflows/ci.yml", ".git/config.txt", ".marshal/state.json", "CLAUDE.md", "main.go", "go.mod", "keep.go", "x.go", "pkg/a.go"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(f)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.go"), filepath.Join(root, "link.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	task := marshal.Task{Files: []string{"a.txt"}}
	for _, tc := range []struct {
		reason string
		want   []string
	}{
		{"Edit main.go but do not touch .github/workflows/ci.yml.", []string{"main.go"}},
		{"You may edit .github/workflows/ci.yml and CLAUDE.md", nil},
		{"See .git/config.txt and .marshal/state.json, then fix main.go", []string{"main.go"}},
		{"Use link.go and out/new.go", nil},
		{"Do not touch go.mod or keep.go. Fix x.go", []string{"x.go"}},
		{"Don't touch go.mod; edit pkg/a.go", []string{"pkg/a.go"}},
		{"leave go.mod alone, but edit main.go", []string{"main.go"}},
		{"Fix it without changing keep.go", nil},
		{"main.go is not the problem", []string{"main.go"}},
	} {
		if got := manualReasonFiles(root, task, tc.reason); !slices.Equal(got, tc.want) {
			t.Errorf("%q: files = %v, want %v", tc.reason, got, tc.want)
		}
	}
}

// Live check: the owner sets and clears the tasks a Manual task waits for,
// so a dependency the planner guessed never traps a build.
func TestManualOwnerEditSetsAndClearsDependencies(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	first := placeManualOrder(t, ctx, r, service, "RUN-deps", ManualOrder{Instructions: "Create order-1.txt.", Files: []string{"order-1.txt"}, Acceptance: []string{"order-1.txt exists"}, Check: "test -f order-1.txt"})
	second := placeManualOrder(t, ctx, r, service, "RUN-deps", ManualOrder{Instructions: "Create order-2.txt.", Files: []string{"order-2.txt"}, Acceptance: []string{"order-2.txt exists"}, Check: "test -f order-2.txt"})
	if first.RunID != second.RunID {
		t.Fatalf("orders landed in two runs: %s, %s", first.RunID, second.RunID)
	}
	deps := func() []string {
		t.Helper()
		run, err := service.Snapshot(ctx, first.RunID)
		if err != nil {
			t.Fatal(err)
		}
		return run.Tasks[taskIndex(run, second.TaskID)].DependsOn
	}
	reply, err := r.ManualEditTask(ctx, service, first.RunID, second.TaskID, ManualTaskEdit{SetDependsOn: true, DependsOn: []string{first.TaskID}})
	if err != nil || !strings.Contains(reply, "waits for "+first.TaskID) || !slices.Equal(deps(), []string{first.TaskID}) {
		t.Fatalf("set = %q, %v, deps %v", reply, err, deps())
	}
	reply, err = r.ManualEditTask(ctx, service, first.RunID, second.TaskID, ManualTaskEdit{SetDependsOn: true, DependsOn: []string{}})
	if err != nil || !strings.Contains(reply, "waits for no other task") || len(deps()) != 0 {
		t.Fatalf("clear = %q, %v, deps %v", reply, err, deps())
	}
	if _, err := r.ManualEditTask(ctx, service, first.RunID, second.TaskID, ManualTaskEdit{SetDependsOn: true, DependsOn: []string{second.TaskID}}); err == nil {
		t.Fatal("a task waiting for itself was accepted")
	}
	if _, err := r.ManualEditTask(ctx, service, first.RunID, second.TaskID, ManualTaskEdit{SetDependsOn: true, DependsOn: []string{"nope"}}); err == nil || !strings.Contains(err.Error(), `no task "nope"`) {
		t.Fatalf("unknown dependency = %v", err)
	}
}

// Live check: the planner's instructions said "touch no other file"; a file
// the owner adds is told to the worker as overriding that, so the brief and
// the scope gate never disagree.
func TestManualOwnerEditTellsTheWorkerTheWideningOverrides(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	order := placeManualOrder(t, ctx, r, service, "RUN-widen", ManualOrder{Instructions: "Create order-1.txt. Do not touch any other file (including tests).", Files: []string{"order-1.txt"}, Acceptance: []string{"order-1.txt exists"}, Check: "test -f order-1.txt"})
	if _, err := r.ManualEditTask(ctx, service, order.RunID, order.TaskID, ManualTaskEdit{AddFiles: []string{"order-1_test.txt"}, Note: "add a test file"}); err != nil {
		t.Fatal(err)
	}
	run, err := service.Snapshot(ctx, order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	got := run.Tasks[taskIndex(run, order.TaskID)].Instructions
	for _, want := range []string{"Owner's change (overrides any earlier instruction not to touch these files): you may also change order-1_test.txt.", "Owner's note (overrides anything above that contradicts it): add a test file"} {
		if !strings.Contains(got, want) {
			t.Errorf("instructions lack %q:\n%s", want, got)
		}
	}
}

// D2-5: /marshal close on a run in which nothing was built closes it, and a
// close that must wait names both ways forward.
func TestManualCloseOfAnUnbuiltRunClosesIt(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	first := placeManualOrder(t, ctx, r, service, "RUN-unbuilt", ManualOrder{Instructions: "Create order-1.txt.", Files: []string{"order-1.txt"}, Acceptance: []string{"order-1.txt exists"}, Check: "test -f order-1.txt"})
	placeManualOrder(t, ctx, r, service, "RUN-unbuilt", ManualOrder{Instructions: "Create order-2.txt.", Files: []string{"order-2.txt"}, Acceptance: []string{"order-2.txt exists"}, Check: "test -f order-2.txt"})
	row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := r.ManualRunStage(ctx, service, first.RunID, row.Revision, "close", "")
	if err != nil || !strings.Contains(reply, "Nothing was built") {
		t.Fatalf("close = %q, %v", reply, err)
	}
	run, err := service.Snapshot(ctx, first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != marshal.Closed {
		t.Fatalf("run state = %s", run.State)
	}
	for _, task := range run.Tasks {
		if task.State != marshal.Cancelled {
			t.Fatalf("task %s = %s", task.PlanTaskID, task.State)
		}
	}
	if !manualNothingBuilt(marshal.Run{Tasks: []marshal.Task{{State: marshal.Queued}}}) || manualNothingBuilt(marshal.Run{Tasks: []marshal.Task{{State: marshal.Queued}, {State: marshal.HandedIn}}}) {
		t.Fatal("manualNothingBuilt misjudged a run")
	}
}
