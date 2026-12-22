package webboard

import (
	"os/exec"
	"testing"
)

func TestConsoleComposer(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-composer.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console composer: %v\n%s", err, out)
	}
}
