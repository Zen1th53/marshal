//go:build governed && linux && (amd64 || arm64)

package workerlaunch_test

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/worker"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// The reader of a confined worker sees the supervisor's exit code. A worker
// ended by a signal must not look like one that failed by itself.
func TestSignalExitOfAWorker(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for script, want := range map[string]struct {
		code  int
		cause model.WorkerInterruption
	}{
		"kill -KILL $$": {137, model.WorkerCrash},
		"kill -TERM $$": {143, model.WorkerCrash},
		"kill -HUP $$":  {129, model.LostSession},
		"exit 7":        {7, 0},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", script)
		output, err := workerlaunch.CombinedOutput(cmd)
		cancel()
		if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want.code {
			t.Errorf("%s: %v %v %s", script, err, cmd.ProcessState, output)
			continue
		}
		if got := worker.ProcessInterruption(cmd.ProcessState, -1); got != want.cause {
			t.Errorf("%s reads as %v, want %v", script, got, want.cause)
		}
	}
}
