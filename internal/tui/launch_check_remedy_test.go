package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/project"
)

// The Blocked screen's remedy for the permissions row never recurses into
// the state folder: the checkpoints' integrity digest covers each saved
// file's mode, so a recursive chmod would make every rollback fail. It runs
// on every platform; the Linux launch tests cover the whole gate.
func TestLaunchPermissionsRemedyIsNeverRecursive(t *testing.T) {
	lay := project.Layout{RuntimeDir: "/work/project/.marshal"}
	what, command, ok := launchTable("permissions", lay)
	if !ok || command != "chmod 700 /work/project/.marshal" {
		t.Fatalf("permissions remedy = %q, %v; want chmod 700 on the folder alone", command, ok)
	}
	if strings.Contains(command, "-R") || strings.Contains(what, "-R") {
		t.Fatalf("permissions remedy recurses: %q (%q)", command, what)
	}
}
