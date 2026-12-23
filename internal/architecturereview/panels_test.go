package architecturereview

import (
	"os/exec"
	"testing"
)

func TestPagePanels(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/panels.cjs").CombinedOutput(); err != nil {
		t.Fatalf("the panels: %v\n%s", err, out)
	}
}
