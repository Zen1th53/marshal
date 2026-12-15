//go:build !governed

package marshal

import (
	"strings"
	"testing"
)

func TestHandInNoteNamesEmptyAndUntestedHandIns(t *testing.T) {
	task := Task{Checks: []Check{{Command: `go test ./... -run "A|B"`}}}
	if got := HandInNote(task, HandIn{}); !strings.Contains(got, "no changes handed in") || !strings.Contains(got, "did not run the check itself") {
		t.Fatalf("empty hand-in note = %q", got)
	}
	ran := HandIn{Diff: "d", FilesTouched: []string{"a.go"}, WorkerReported: []CommandRecord{{Command: `Bash {"command":"go test ./... -run \"A|B\""}`}}}
	if got := HandInNote(task, ran); got != "" {
		t.Fatalf("plain hand-in note = %q", got)
	}
	var cleared = Task{PlanTaskID: "t", State: Returned, HandInNote: "x"}
	if err := SetTaskState(&cleared, Dispatched); err != nil || cleared.HandInNote != "" {
		t.Fatalf("dispatch kept note %q (%v)", cleared.HandInNote, err)
	}
}
