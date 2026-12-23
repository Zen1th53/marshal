//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// The owner's manual-build-minutes setting wins over the environment.
func TestManualBuildLimitSettingWinsOverEnvironment(t *testing.T) {
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	t.Setenv(marshalRoleTurnTimeoutEnv, "30m")
	rec, err := r.Store().GetMarshalSettings(ctx, r.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	next, err := settingscatalog.Apply(rec.Value, "manual-build-minutes", "90")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), next, rec.Revision, "owner"); err != nil {
		t.Fatal(err)
	}
	if got := service.manualBuildLimit(ctx); got != 90*time.Minute {
		t.Fatalf("Manual build limit with the setting at 90 = %s", got)
	}
}

// A build stopped at its time limit keeps the worker's unfinished work in
// the task's worktree, says so in one plain sentence, and the next build of
// the task continues in the same worktree with a brief that says so.
func TestManualBuildTimeoutKeepsWorkAndRebuildContinues(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	base := service.Drivers["codex"].(manualTestWorker).Governed
	held := base
	attempt := 0
	var firstTree, secondTree, secondBrief string
	held.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		attempt++
		if attempt == 1 {
			firstTree = req.Worktree
			if err := os.WriteFile(filepath.Join(req.Worktree, "order-1.txt"), []byte("half done\n"), 0o600); err != nil {
				return nil, err
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		secondTree, secondBrief = req.Worktree, req.Brief
		if _, err := os.Stat(filepath.Join(req.Worktree, "order-1.txt")); err != nil {
			return nil, errors.New("the kept work is missing from the rebuild's worktree")
		}
		return base.Run(ctx, req)
	}
	service.Drivers = map[string]driver.Driver{"codex": manualTestWorker{held}}
	stage := func(name string) (string, error) {
		t.Helper()
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), first.RunID)
		if err != nil {
			t.Fatal(err)
		}
		return r.ManualRunStage(ctx, service, first.RunID, row.Revision, name, first.TaskID)
	}
	text := buildPastItsLimit(t, func() bool { return attempt > 0 }, func() error { _, err := stage("build"); return err }).Error()
	relativeTree, relErr := filepath.Rel(service.Repository, firstTree)
	if relErr != nil {
		t.Fatal(relErr)
	}
	if strings.Contains(text, "deadline exceeded") || strings.Contains(text, firstTree) || !strings.Contains(text, relativeTree) || !strings.Contains(text, "continues from that work") || !strings.Contains(text, "manual-build-minutes") {
		t.Fatalf("timeout message = %q", text)
	}
	run, err := service.Snapshot(ctx, first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[0]
	if task.State != marshal.Queued || task.KeptWork != firstTree {
		t.Fatalf("task after the timeout = %s, kept %q (worktree %q)", task.State, task.KeptWork, firstTree)
	}
	if data, err := os.ReadFile(filepath.Join(firstTree, "order-1.txt")); err != nil || string(data) != "half done\n" {
		t.Fatalf("unfinished work after the timeout = %q, %v", data, err)
	}
	t.Setenv(marshalRoleTurnTimeoutEnv, "5m")
	if _, err := stage("build"); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if secondTree != firstTree {
		t.Fatalf("rebuild ran in %q, not in the kept worktree %q", secondTree, firstTree)
	}
	if !strings.Contains(secondBrief, "CONTINUE UNFINISHED WORK") {
		t.Fatalf("rebuild brief does not say to continue the kept work:\n%s", secondBrief)
	}
	run, err = service.Snapshot(ctx, first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if task := run.Tasks[0]; task.State != marshal.HandedIn || task.KeptWork != "" {
		t.Fatalf("task after the rebuild = %s, kept %q", task.State, task.KeptWork)
	}
	if out := marshalGit(t, firstTree, "show", "--name-only", "--format=", run.Tasks[0].ResultCommit); !strings.Contains(out, "order-1.txt") {
		t.Fatalf("hand-in does not carry the kept work: %q", out)
	}
}

// buildPastItsLimit builds until the time limit stops a worker that had begun,
// and returns that build's error. The limit counts from the order, so on a busy
// machine a short one can pass before the worker starts: such a build is tried
// again with twice the time.
func buildPastItsLimit(t *testing.T, began func() bool, build func() error) error {
	t.Helper()
	for limit := 2 * time.Second; limit < 5*time.Minute; limit *= 2 {
		t.Setenv(marshalRoleTurnTimeoutEnv, limit.String())
		err := build()
		if !errors.As(err, new(*ManualBuildTimeoutError)) {
			t.Fatalf("build past its limit = %v, want a ManualBuildTimeoutError", err)
		}
		if began() {
			return err
		}
	}
	t.Fatal("the worker never began")
	return nil
}

// keptWorkScenario times out the first build of order-1 (leaving "half done"
// in order-1.txt), then builds and merges an overlapping order-2 whose worker
// runs two. It returns the fixture and the kept worktree.
func keptWorkScenario(t *testing.T, two func(req driver.Request) error, second func(req driver.Request) error) (context.Context, *Runtime, *MarshalService, ManualOrderResult, ManualOrderResult, string) {
	t.Helper()
	manualReviewStub(t)
	ctx, r, service, first := manualOrderFixture(t, func() bool { return true })
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
	other, err := r.ManualOrder(ctx, service, envelope, first.RunID, "RUN-order-2", ManualOrder{Instructions: "Touch order-2.txt.", Files: []string{"order-1.txt", "order-2.txt"}})
	if err != nil || other.RunID != first.RunID {
		t.Fatalf("second order = %+v, %v", other, err)
	}
	base := service.Drivers["codex"].(manualTestWorker).Governed
	held := base
	attempt := 0
	kept := ""
	held.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		switch req.Task.PlanTaskID {
		case other.TaskID:
			if err := two(req); err != nil {
				return nil, err
			}
		default:
			attempt++
			if attempt == 1 {
				kept = req.Worktree
				if err := os.WriteFile(filepath.Join(req.Worktree, "order-1.txt"), []byte("half done\n"), 0o600); err != nil {
					return nil, err
				}
				<-ctx.Done()
				return nil, ctx.Err()
			}
			if err := second(req); err != nil {
				return nil, err
			}
		}
		return base.Run(ctx, req)
	}
	service.Drivers = map[string]driver.Driver{"codex": manualTestWorker{held}}
	stage := func(name, task string) (string, error) {
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), first.RunID)
		if err != nil {
			t.Fatal(err)
		}
		return r.ManualRunStage(ctx, service, first.RunID, row.Revision, name, task)
	}
	buildPastItsLimit(t, func() bool { return attempt > 0 }, func() error { _, err := stage("build", first.TaskID); return err })
	t.Setenv(marshalRoleTurnTimeoutEnv, "5m")
	if reply, err := stage("build.skip-tests", other.TaskID); err != nil {
		t.Fatalf("build of %s = %q, %v", other.TaskID, reply, err)
	}
	if reply, err := stage("merge", other.TaskID); err != nil || !strings.Contains(reply, "is merged") {
		t.Fatalf("merge of %s = %q, %v", other.TaskID, reply, err)
	}
	return ctx, r, service, first, other, kept
}

func manualStage(t *testing.T, ctx context.Context, r *Runtime, service *MarshalService, runID, name, task string) (string, error) {
	t.Helper()
	row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return r.ManualRunStage(ctx, service, runID, row.Revision, name, task)
}

// Kept work whose base moved (an overlapping task merged meanwhile) is
// carried onto the merged work by Marshal and the build continues there.
func TestManualKeptWorkCarriedOntoMergedWork(t *testing.T) {
	var brief, kept0 string
	ctx, r, service, first, other, kept := keptWorkScenario(t, func(driver.Request) error { return nil }, func(req driver.Request) error {
		brief = req.Brief
		if data, err := os.ReadFile(filepath.Join(req.Worktree, "order-1.txt")); err != nil || string(data) != "half done\n" {
			return fmt.Errorf("kept work missing: %q, %v", data, err)
		}
		if _, err := os.Stat(filepath.Join(req.Worktree, "order-2.txt")); err != nil {
			return fmt.Errorf("the merged work is not under the continued build: %v", err)
		}
		if req.Worktree != "" && filepath.Clean(req.Worktree) != filepath.Clean(kept0) {
			return fmt.Errorf("continued in %q, not in the kept worktree %q", req.Worktree, kept0)
		}
		return nil
	})
	kept0 = kept
	if reply, err := manualStage(t, ctx, r, service, first.RunID, "build", first.TaskID); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build of %s after %s merged = %q, %v", first.TaskID, other.TaskID, reply, err)
	}
	if !strings.Contains(brief, "CONTINUE UNFINISHED WORK") || strings.Contains(brief, "MERGE CONFLICT") {
		t.Fatalf("continued brief:\n%s", brief)
	}
	if reply, err := manualStage(t, ctx, r, service, first.RunID, "merge", first.TaskID); err != nil || !saysManualDelivered(reply) {
		t.Fatalf("merge of %s = %q, %v", first.TaskID, reply, err)
	}
	for _, name := range []string{"order-1.txt", "order-2.txt"} {
		if _, err := os.Stat(filepath.Join(r.ProjectRoot(), name)); err != nil {
			t.Fatalf("%s is not delivered: %v", name, err)
		}
	}
}

// When the merged work conflicts with the kept work, the conflict is left in
// the kept worktree for the worker, whose brief says so; the resolved build
// carries both tasks' work.
func TestManualKeptWorkConflictLeftForWorker(t *testing.T) {
	var brief string
	ctx, r, service, first, _, _ := keptWorkScenario(t, func(req driver.Request) error {
		return os.WriteFile(filepath.Join(req.Worktree, "order-1.txt"), []byte("from two\n"), 0o600)
	}, func(req driver.Request) error {
		brief = req.Brief
		data, err := os.ReadFile(filepath.Join(req.Worktree, "order-1.txt"))
		if err != nil || !strings.Contains(string(data), "<<<<<<<") {
			return fmt.Errorf("no conflict left for the worker: %q, %v", data, err)
		}
		// The worker resolves the conflict; the fixture worker then writes its file.
		return nil
	})
	if reply, err := manualStage(t, ctx, r, service, first.RunID, "build", first.TaskID); err != nil {
		t.Fatalf("build with a conflict to resolve = %q, %v", reply, err)
	}
	if !strings.Contains(brief, "MERGE CONFLICT TO RESOLVE FIRST") {
		t.Fatalf("brief does not name the conflict:\n%s", brief)
	}
	run, err := service.Snapshot(ctx, first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[taskIndex(run, first.TaskID)]
	if task.State != marshal.HandedIn {
		t.Fatalf("%s after resolving = %s", first.TaskID, task.State)
	}
	if reply, err := manualStage(t, ctx, r, service, first.RunID, "merge", first.TaskID); err != nil || !saysManualDelivered(reply) {
		t.Fatalf("merge after resolving = %q, %v", reply, err)
	}
	if _, err := os.Stat(filepath.Join(r.ProjectRoot(), "order-2.txt")); err != nil {
		t.Fatalf("the other task's work was lost: %v", err)
	}
}

// Kept work the owner removed (or that holds nothing unfinished) no longer
// blocks the task: it starts again from the merged work.
func TestManualKeptWorkGoneStartsAfresh(t *testing.T) {
	var tree string
	ctx, r, service, first, _, kept := keptWorkScenario(t, func(driver.Request) error { return nil }, func(req driver.Request) error {
		tree = req.Worktree
		if _, err := os.Stat(filepath.Join(req.Worktree, "order-2.txt")); err != nil {
			return fmt.Errorf("the fresh build does not start from the merged work: %v", err)
		}
		return nil
	})
	if err := os.RemoveAll(kept); err != nil {
		t.Fatal(err)
	}
	if reply, err := manualStage(t, ctx, r, service, first.RunID, "build", first.TaskID); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build after the kept folder was removed = %q, %v", reply, err)
	}
	if tree == kept {
		t.Fatalf("fresh build reused the removed folder %q", tree)
	}
	run, err := service.Snapshot(ctx, first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if task := run.Tasks[taskIndex(run, first.TaskID)]; task.KeptWork != "" || task.State != marshal.HandedIn {
		t.Fatalf("%s after a fresh build = %s, kept %q", first.TaskID, task.State, task.KeptWork)
	}
}
