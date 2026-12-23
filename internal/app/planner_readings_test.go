package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/usage"
)

// A window attached to the host counts a signed-in Claude by the host's reading.
func TestLimitReadingsOfTheHostShowASignIn(t *testing.T) {
	r := &Runtime{}
	if got := r.roleAuth(t.Context(), "claude"); got == AuthStatusSignedIn {
		t.Fatalf("without a reading: %s", got)
	}
	read := WithLimitReadings(t.Context(), []usage.Quota{{Provider: "claude", Known: true, From: "Claude subscription"}})
	if got := r.roleAuth(read, "claude"); got != AuthStatusSignedIn {
		t.Fatalf("with a reading: %s", got)
	}
}
