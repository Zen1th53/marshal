//go:build !governed

package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// The owner changes the check of a built task and presses Stop while Marshal
// still tries the new check: the change is kept, the check has no result, and
// the pass of the check before it is not shown for it.
func TestStopDuringTheTrialOfAnEditedCheck(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	runner := func(ctx context.Context, _, _, _, dir, command string) marshal.CommandRecord {
		if command != "sleep 97" {
			return fixtureCheckRunner(ctx, "", "", "", dir, command)
		}
		<-ctx.Done()
		return marshal.CommandRecord{Command: command, ExitCode: -1, Output: "signal: killed"}
	}
	service.GovernedCheck = runner
	service.Drivers = map[string]driver.Driver{"codex": manualTestWorker{driver.Governed{Provider: "codex",
		Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
			return nil, os.WriteFile(filepath.Join(req.Worktree, "order-1.txt"), []byte("done\n"), 0o600)
		},
		Check: func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
			return fixtureCheckRunner(ctx, "", "", "", dir, command)
		}}}}
	order := placeManualOrder(t, ctx, r, service, "RUN-stop-check", ManualOrder{Instructions: "Create order-1.txt.", Files: []string{"order-1.txt"}, Acceptance: []string{"order-1.txt exists"}, Check: "test -f order-1.txt"})
	row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ManualRunStage(ctx, service, order.RunID, row.Revision, "build", order.TaskID); err != nil {
		t.Fatal(err)
	}
	task := func() marshal.Task {
		run, err := service.Snapshot(ctx, order.RunID)
		if err != nil {
			t.Fatal(err)
		}
		return run.Tasks[taskIndex(run, order.TaskID)]
	}
	if !task().CheckPassed() {
		t.Fatalf("the first check did not pass: %q", task().CheckLine())
	}
	type answer struct {
		text string
		err  error
	}
	edited := make(chan answer, 1)
	go func() {
		text, err := r.ManualEditTask(ctx, service, order.RunID, order.TaskID, ManualTaskEdit{Check: "sleep 97"})
		edited <- answer{text, err}
	}()
	var names []string
	for deadline := time.Now().Add(time.Minute); len(names) == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		names = r.StopChecks()
	}
	if len(names) != 1 || names[0] != order.TaskID {
		t.Fatalf("Stop names %v", names)
	}
	if got := <-edited; got.err != nil {
		t.Fatalf("the edit was refused: %v", got.err)
	}
	if got := task(); got.Checks[0].Command != "sleep 97" || got.CheckPassed() || got.CheckLine() != "check not run: stopped by you" {
		t.Fatalf("after Stop: %+v, %q", got.Checks, got.CheckLine())
	}
}
