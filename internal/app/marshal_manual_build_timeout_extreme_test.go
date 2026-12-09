//go:build !governed

package app

import (
	"context"
	"errors"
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
	t.Setenv(marshalRoleTurnTimeoutEnv, "2s")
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
	_, err := stage("build")
	var timeout *ManualBuildTimeoutError
	if !errors.As(err, &timeout) {
		t.Fatalf("build past its limit = %v, want a ManualBuildTimeoutError", err)
	}
	text := err.Error()
	if strings.Contains(text, "deadline exceeded") || !strings.Contains(text, firstTree) || !strings.Contains(text, "continues from that work") || !strings.Contains(text, "manual-build-minutes") {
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
