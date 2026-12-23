package webboard

import (
	"os/exec"
	"testing"
)

func TestConsoleFeedbackMount(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-feedback-mount.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console feedback mount: %v\n%s", err, out)
	}
}
