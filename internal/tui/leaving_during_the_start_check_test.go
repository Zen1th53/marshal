package tui

import (
	"context"
	"testing"
)

// A start check that ends after the owner has left decides nothing: no chat
// starts and nothing is recorded as checked.
func TestStartCheckThatEndsAfterLeavingDecidesNothing(t *testing.T) {
	for _, blockers := range [][]string{nil, {"Something is broken."}} {
		w, _ := realControlWorkspace(t, "SESSION-left-check", false)
		w.launch.mu.Lock()
		w.launch.phase = launchChecking
		w.launch.mu.Unlock()
		started := false
		w.afterLaunchCheck(func() { started = true })
		left, leave := context.WithCancel(t.Context())
		leave()
		w.finishLaunchCheck(left, blockers, nil)
		w.launch.mu.Lock()
		phase, pending := w.launch.phase, len(w.launch.pending)
		w.launch.mu.Unlock()
		if started || phase != launchChecking || pending != 1 {
			t.Errorf("blockers %q: started %v, phase %v, %d waiting", blockers, started, phase, pending)
		}
	}
}
