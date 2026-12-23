//go:build !governed

package tui

import (
	"testing"
	"time"
)

// A look for a lost architecture draft that comes too soon after the last one is
// made up for, also when the run has stopped and nothing changes any more.
func TestALookForALostReviewThatCameTooSoonIsMadeUpFor(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-recovery-owed", false)
	read := func() {
		t.Helper()
		if c, err := w.readPendingContract(t.Context()); err != nil || c != nil {
			t.Fatalf("pending: %+v %v", c, err)
		}
	}
	w.manualModeSeen.Store(false)
	w.reviewRecoveryAt.Store(time.Now().UnixNano())
	read()
	if !w.reviewRecoveryOwed.Load() || w.reviewRecoveryDue() {
		t.Fatal("the look that came too soon is forgotten, or not paced")
	}
	w.reviewRecoveryAt.Store(time.Now().Add(-2 * reviewRecoveryPace).UnixNano())
	if !w.reviewRecoveryDue() {
		t.Fatal("the look is not made up for")
	}
	read()
	if w.reviewRecoveryDue() || w.reviewRecoveryOwed.Load() {
		t.Fatal("the look is still owed after it was made")
	}
}
