package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
)

// The Marshal's own "open the architecture" request puts an architecture
// card on the Board with no review open behind it. Enter twice there must
// accept nothing and start no review: before, the second Enter prepared a
// model-drafted review itself and approved whatever it held then, unseen.
func TestDeferredArchitectureEnterTwiceAcceptsNothing(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	var accepted atomic.Int32
	orig := architectureSessionAccept
	t.Cleanup(func() { architectureSessionAccept = orig })
	architectureSessionAccept = func(context.Context, *app.ArchitectureReviewSession, *app.ArchitectureView) (json.RawMessage, error) {
		accepted.Add(1)
		return nil, nil
	}
	g := ownerGate{key: "architecture:deferred", kind: decisionArchitecture, title: "ready to open in the browser", summary: "Marshal proposes an architecture", details: 'y'}
	d := v2Decision{kind: decisionArchitecture, key: g.key, gate: g}
	enter := func() { w.handleV2DecisionKey(KeyEvent{Type: KeyEnter}, d) }
	enter()
	if w.v2PlanArmed() != "" || !strings.Contains(dvOutput(w), "No architecture review is open") {
		t.Fatalf("first Enter armed an Accept with no review open: armed %q, answer %q", w.v2PlanArmed(), dvOutput(w))
	}
	enter()
	// Give an Accept started in the background time to show itself.
	deadline := time.Now().Add(300 * time.Millisecond)
	for accepted.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	m := w.marshalSession()
	m.mu.Lock()
	started := m.architecture != nil || m.architectureStarting
	m.mu.Unlock()
	if accepted.Load() != 0 || started {
		t.Fatalf("Enter twice with no review: accepted %d, review started %v", accepted.Load(), started)
	}
	// The Accept itself refuses when nothing was armed, and prepares nothing.
	if err := w.acceptArchitectureSession(t.Context(), g, nil); !errors.Is(err, errArchitectureNotShown) {
		t.Fatalf("unarmed Accept: %v", err)
	}
	m.mu.Lock()
	started = m.architecture != nil || m.architectureStarting
	m.mu.Unlock()
	if accepted.Load() != 0 || started {
		t.Fatalf("unarmed Accept: accepted %d, review started %v", accepted.Load(), started)
	}
}
