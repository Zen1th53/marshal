//go:build !governed

package cli

import (
	"strings"
	"testing"
)

// Registering makes the draft the pending architecture once; with one
// waiting, nothing more is registered.
func TestArchitectureCreateRegistersThePendingDraftOnce(t *testing.T) {
	root := structureProject(t)
	stdout, stderr, code := runCLI(t, root, "architecture", "create", "--register")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "Registered as the pending architecture") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	stdout, stderr, code = runCLI(t, root, "architecture", "create", "--register")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "already accepted or waiting") {
		t.Fatalf("second register: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	// Nothing is accepted by a registration: the check still has nothing
	// to verify against.
	if stdout, _, code = runCLI(t, root, "architecture", "check"); code != architectureExitUnchecked || !strings.Contains(stdout, "Architecture UNCHECKED") {
		t.Fatalf("check after register: exit %d, %q", code, stdout)
	}
}
