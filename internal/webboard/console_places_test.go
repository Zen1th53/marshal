package webboard

import (
	"os/exec"
	"testing"
)

func TestConsolePlaces(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-places.cjs").CombinedOutput(); err != nil {
		t.Fatalf("Memory, Activity, Team and Report: %v\n%s", err, out)
	}
}
