package webboard

import (
	"os/exec"
	"testing"
)

// The edges of the page's parts, each in a node program of its own.
func TestPageEdges(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	for _, name := range []string{"app-edges", "attention-frame-edges", "settings-order", "message-box-edges", "conversation-edges", "functions-edges", "page-parts-edges", "return-edges", "send-edges", "sessions-edges", "synthetic_thread"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if out, err := nodeCommand(t, node, "testdata/"+name+".cjs").CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}
