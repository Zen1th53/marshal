package vm

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A check that could not run is said with its reason, before and after the
// merge; it holds the merge only where the edition requires it, and a failed
// check always does.
func TestCheckThatCouldNotRunIsItsOwnState(t *testing.T) {
	const command, reason = "no-such-tool", "exit 127: command not found"
	task := marshal.Task{PlanTaskID: "order-1", State: marshal.HandedIn, ResultCommit: "abc",
		Checks:            []marshal.Check{{Command: command}},
		OwnerCheckCommand: command, OwnerCheckCommit: "abc", OwnerCheckState: marshal.OwnerCheckNotRun, OwnerCheckLine: reason}
	if got := CheckOf(task).Line(); got != "check not run: "+reason {
		t.Errorf("handed in: %q", got)
	}
	if refused := task.CheckMergeRefusedLine() != ""; refused != marshal.NotRunCheckBlocks {
		t.Errorf("merge refused = %v", refused)
	}
	merged := task
	merged.State = marshal.Merged
	merged.MergeCheckSkipped, merged.MergeChecksNotRun = true, []string{command + ": " + reason}
	if got := CheckOf(merged).Line(); got != "check not run: "+command+": "+reason {
		t.Errorf("merged: %q", got)
	}
	failed := task
	failed.OwnerCheckState, failed.OwnerCheckLine = marshal.OwnerCheckFailed, "exit 1"
	if c := CheckOf(failed); c.State != marshal.OwnerCheckFailed || c.Line() != "" || failed.OwnerCheckedMergeEligible() {
		t.Errorf("failed: %+v", c)
	}
}
