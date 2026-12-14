package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
)

// openReviewForTest makes a live review of the pending contract digest the
// workspace's review: P70 offers an Accept only for a revision whose review
// is up, so a test of that Accept opens one first.
func openReviewForTest(t *testing.T, w *Workspace, digest string) *app.ArchitectureReviewSession {
	t.Helper()
	s := &app.ArchitectureReviewSession{URL: architectureReviewFixtureURL, Done: make(chan struct{}), SourceContractDigest: digest}
	m := w.marshalSession()
	m.mu.Lock()
	m.architecture = s
	m.mu.Unlock()
	return s
}
