//go:build governed

package cli

import (
	"strings"
	"testing"
)

// The governed edition shows the draft and registers nothing.
func TestArchitectureCreateRegistersNothingInTheGovernedEdition(t *testing.T) {
	root := structureProject(t)
	stdout, stderr, code := runCLI(t, root, "architecture", "create", "--register")
	if code == 0 || stdout != "" || !strings.Contains(stderr, "no accepted-architecture store") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}
