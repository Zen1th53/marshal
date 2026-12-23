package webboard

import (
	"os/exec"
	"testing"
)

func TestTeamPageOpensTheAddressInAReason(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := nodeCommand(t, node, "testdata/team-reason-links.cjs").CombinedOutput(); err != nil {
		t.Fatalf("links in the Team page's reasons: %v\n%s", err, out)
	}
}
