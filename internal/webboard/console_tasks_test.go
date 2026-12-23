package webboard

import (
	"encoding/json"
	"os/exec"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

func TestConsoleTasksAndReviews(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	// Exercise the actual wire names and a display title distinct from the run ID.
	const blocker = "I cannot proceed because the required fixture is missing."
	board := vm.Board{
		Top:   vm.TopBar{Project: "example", Run: "Parser fixes"},
		Tasks: []vm.Task{{ID: "T1", Title: "Parse input", State: "waiting", Note: blocker, Returns: 1}},
	}
	reply := DetailsReply{Run: "r1", Scope: "r1", Tasks: []TaskEvidence{{
		Task: "T1", Title: "Parse input", State: "returned", Verdict: "return", Reviewer: "reviewer",
		Reasons: []string{"Handle empty input."}, Checks: []string{"Marshal: check failed: exit 7"},
		Base: "before", Result: "after",
	}}}
	data, err := json.Marshal([]any{FromBoard(board), reply})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, "testdata/console-tasks.cjs", string(data)).CombinedOutput(); err != nil {
		t.Fatalf("Console Tasks and Reviews: %v\n%s", err, out)
	}
}
