//go:build governed

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/execution"
)

// One Manual build through the owner's whole path on a hot machine: the owner is
// told, and the worker starts.
func TestGovernedManualBuildOnAHotMachine(t *testing.T) {
	launches := 0
	f := newFailedBuildFixture(t, func(_ execution.TaskExecution, dir string) (execution.TaskResult, error) {
		launches++
		return execution.TaskResult{Success: true}, os.WriteFile(filepath.Join(dir, "README.md"), []byte("fixed\n"), 0o600)
	})
	polling, play := tracedPolling(t)
	f.r.pollingService.Store(polling)
	play(calmReading(), 40)
	hot := calmReading()
	hot.temp = 96
	play(hot, 40)
	var warnings []string
	f.ctx = WithManualBuildHooks(f.ctx, nil, func(line string) {
		if strings.Contains(line, "The machine is") {
			warnings = append(warnings, line)
		}
	})
	if err := f.build("build"); err == nil {
		t.Fatal("the build did not ask for approval")
	}
	if launches != 0 {
		t.Fatal("a worker started before the approval")
	}
	f.approve()
	warnings = nil
	_ = f.build("build")
	if launches != 1 {
		t.Fatalf("%d workers were started on a hot machine, want 1", launches)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "CPU at 96 °C. The build of "+failedBuildTask+" starts as you ordered") {
		t.Errorf("the owner reads %q", warnings)
	}
}
