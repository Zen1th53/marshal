package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Merging a task of a run with other open tasks lands on the run's
// integration branch; only the last merge reaches the owner's branch.
func TestManualMergeEffectNamesWhereTheWorkGoes(t *testing.T) {
	run := marshal.Run{Tasks: []marshal.Task{
		{PlanTaskID: "slugify", State: marshal.HandedIn},
		{PlanTaskID: "make-filename", State: marshal.Queued},
	}}
	if got := manualMergeEffect(run, "slugify"); !strings.Contains(got, "integration branch") {
		t.Fatalf("with another task open: %q", got)
	}
	run.Tasks[1].State = marshal.Merged
	if got := manualMergeEffect(run, "slugify"); !strings.Contains(got, "your branch") {
		t.Fatalf("for the last task: %q", got)
	}
	run.Tasks[1].State = marshal.Cancelled
	if manualOtherTasksOpen(run, "slugify") {
		t.Fatal("a cancelled task counted as open")
	}
}
