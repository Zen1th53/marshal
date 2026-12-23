package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// Marshal ended while an approved run started its first task: the run is still
// recorded as approved, and Continue takes it on. A plan that was only approved
// is left alone.
func TestContinueTakesOnACutOffFirstStart(t *testing.T) {
	_, w, ctx := acceptanceWorkspace(t)
	dir := filepath.Join(w.workDir, statepath.DirName, "execution", "runs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	part, err := json.Marshal(execution.ExecutionRun{RunID: "part", PlanID: "begun", PlanVersion: 1, State: execution.RunRunning})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "part.json"), part, 0o600); err != nil {
		t.Fatal(err)
	}
	auto := marshal.DefaultSettings()
	auto.WorkMode = marshal.WorkModeAuto
	run := marshal.Run{Process05Bound: true, PlanID: "begun", PlanVersion: 1, State: marshal.Approved, Settings: auto}
	if !w.firstStartCutOff(ctx, run) {
		t.Error("a cut-off first start is not continued")
	}
	approved, paused, manual := run, run, run
	approved.PlanVersion = 2
	paused.Pause = &marshal.Pause{}
	manual.Settings.WorkMode = marshal.WorkModeManual
	for name, other := range map[string]marshal.Run{"only approved": approved, "paused": paused, "manual": manual} {
		if w.firstStartCutOff(ctx, other) {
			t.Errorf("%s: taken for a cut-off start", name)
		}
	}
}
