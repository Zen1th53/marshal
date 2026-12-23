package webboard

import (
	"os/exec"
	"testing"
)

func TestConsoleSettingsAfterOwnSave(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-settings-own-save.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console settings after an own save: %v\n%s", err, out)
	}
}
