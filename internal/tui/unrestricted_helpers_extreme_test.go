//go:build !governed

package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
)

// marshalDecidesReads routes reads and network through the Marshal decision
// protocol for one test. Production applies them at once; the protocol itself
// (delivery, deadlines, authenticated answers) still serves memory and
// marshal-command requests, and these tests use reads as its vehicle.
func marshalDecidesReads(t *testing.T) {
	t.Helper()
	saved := automaticWorkKinds
	automaticWorkKinds = map[string]bool{}
	t.Cleanup(func() { automaticWorkKinds = saved })
}

// explicitReadGrant reports whether a recorded read decision allows folder.
// HasReadGrant also allows undecided folders in this edition.
func explicitReadGrant(rt *app.Runtime, folder string) bool {
	resolved, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return false
	}
	grants, err := rt.OperatorReadGrants(context.Background())
	if err != nil {
		return false
	}
	allowed, specificity := false, -1
	for _, grant := range grants {
		rel, err := filepath.Rel(grant.Folder, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			continue
		}
		if len(grant.Folder) > specificity {
			allowed, specificity = grant.Allowed, len(grant.Folder)
		}
	}
	return allowed
}
