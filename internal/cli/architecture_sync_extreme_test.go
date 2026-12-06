//go:build !governed

package cli

import (
	"strings"
	"testing"
)

// With nothing accepted there is nothing to revise: the command says how
// the first architecture is drafted and registers nothing.
func TestArchitectureSyncNeedsAnAcceptedArchitecture(t *testing.T) {
	root := structureProject(t)
	for _, args := range [][]string{{"architecture", "sync"}, {"architecture", "sync", "--register"}} {
		stdout, stderr, code := runCLI(t, root, args...)
		if code == 0 || stdout != "" || !strings.Contains(stderr, "no architecture is accepted yet") || !strings.Contains(stderr, "marshal architecture create") {
			t.Fatalf("%v: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
}
