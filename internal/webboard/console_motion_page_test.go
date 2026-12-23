package webboard

import (
	"os/exec"
	"testing"
)

func TestConsoleMotion(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-motion.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console motion: %v\n%s", err, out)
	}
}
