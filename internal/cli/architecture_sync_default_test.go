//go:build governed

package cli

import (
	"strings"
	"testing"
)

// The governed edition keeps no accepted architecture, so it writes no
// revision of one.
func TestArchitectureSyncWritesNothingInTheGovernedEdition(t *testing.T) {
	root := structureProject(t)
	for _, args := range [][]string{{"architecture", "sync"}, {"architecture", "sync", "--register"}} {
		stdout, stderr, code := runCLI(t, root, args...)
		if code == 0 || stdout != "" || !strings.Contains(stderr, "no accepted-architecture store") {
			t.Fatalf("%v: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
}
