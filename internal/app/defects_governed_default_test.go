//go:build governed

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/execution"
)

// On a hot machine the owner reads that the build starts when it does, and not
// already when Marshal asks for the approval.
func TestHotMachineLineComesWithTheWorker(t *testing.T) {
	var warnings []string
	atStart := -1
	f := newFailedBuildFixture(t, func(_ execution.TaskExecution, dir string) (execution.TaskResult, error) {
		atStart = len(warnings)
		return execution.TaskResult{Success: true}, os.WriteFile(filepath.Join(dir, "README.md"), []byte("fixed\n"), 0o600)
	})
	polling, play := tracedPolling(t)
	f.r.pollingService.Store(polling)
	play(calmReading(), 40)
	hot := calmReading()
	hot.temp = 96
	play(hot, 40)
	f.ctx = WithManualBuildHooks(f.ctx, nil, func(line string) {
		if strings.Contains(line, "starts as you ordered") {
			warnings = append(warnings, line)
		}
	})
	if err := f.build("build"); err == nil {
		t.Fatal("the build did not ask for approval")
	}
	if len(warnings) != 0 {
		t.Errorf("nothing started, and the owner reads %q", warnings)
	}
	f.approve()
	_ = f.build("build")
	if len(warnings) != 1 || atStart != 1 {
		t.Errorf("the owner reads %q, %d of them when the worker started", warnings, atStart)
	}
}
