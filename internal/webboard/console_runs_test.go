package webboard

import (
	"os/exec"
	"testing"
)

func TestConsoleRuns(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-runs.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console runs: %v\n%s", err, out)
	}
}
