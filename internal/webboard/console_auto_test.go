package webboard

import (
	"os/exec"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// Exercise the same projection and wire names used by a live page.
func TestConsoleAuto(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	b := vm.Board{
		Top:     vm.TopBar{WorkMode: "auto", State: "RUNNING", Run: "run"},
		NowLine: vm.NowLine{Work: "Building the parser."},
		Plan:    vm.Plan{Title: "3 tasks", Done: 1, Total: 3},
		Activity: []vm.Event{
			{Kind: "review", Text: "T1 accepted", Detail: "check not run"},
			{Kind: "plan", Text: "Plan approved"},
		},
	}
	for i, name := range []string{"goal", "reqs", "design", "arch", "tasks", "build", "review", "merge"} {
		s := vm.Stage{Name: name, State: "todo"}
		switch {
		case i < 5:
			s.State = "done"
		case i == 5:
			s.State, s.Note = "current", "1/3"
		}
		b.Plan.Stages = append(b.Plan.Stages, s)
	}
	body, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, "testdata/console-auto.cjs", string(body)).CombinedOutput(); err != nil {
		t.Fatalf("Auto interactions: %v\n%s", err, out)
	}
}
