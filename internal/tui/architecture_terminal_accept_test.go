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

// An architecture card with no review open offers no Accept: Enter is not
// on it, and its pane says to open the review first. With a review open
// Enter is on it, and an Enter that comes too soon after the first says so
// instead of a bare "Not accepted".
func TestArchitectureCardOffersAcceptOnlyWithAReviewOpen(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	g := ownerGate{key: "architecture:deferred", kind: decisionArchitecture, title: "ready to open in the browser", summary: "Marshal proposes an architecture"}
	hasEnter := func(d v2Decision) bool {
		for _, k := range d.card.Actions {
			if k.Key == "⏎" {
				return true
			}
		}
		return false
	}
	d := w.architectureDecision(g, time.Now())
	if hasEnter(d) {
		t.Fatalf("a card with no review open offers Enter: %+v", d.card.Actions)
	}
	pane := strings.Join(decisionPaneLines(d.card, false), "\n")
	if !strings.Contains(pane, "no review is open yet") || strings.Contains(pane, "accepts it here;") {
		t.Fatalf("pane with no review open:\n%s", pane)
	}

	m := w.marshalSession()
	m.mu.Lock()
	m.architecture = &app.ArchitectureReviewSession{URL: "http://127.0.0.1:1/?token=x", Done: make(chan struct{})}
	m.mu.Unlock()
	orig := architectureSessionShown
	t.Cleanup(func() { architectureSessionShown = orig })
	architectureSessionShown = func(*app.ArchitectureReviewSession) (app.ArchitectureView, bool) {
		return app.ArchitectureView{}, true
	}
	d = w.architectureDecision(g, time.Now())
	if !hasEnter(d) {
		t.Fatalf("a card with a review open does not offer Enter: %+v", d.card.Actions)
	}
	pane = strings.Join(decisionPaneLines(d.card, false), "\n")
	if !strings.Contains(pane, "Enter, then Enter again a moment later, accepts it here") {
		t.Fatalf("pane with a review open:\n%s", pane)
	}
	at := time.Now()
	key := func(ev KeyEvent) {
		w.countKey(ev)
		w.handleV2DecisionKey(ev, d)
	}
	key(KeyEvent{Type: KeyEnter, At: at})
	if w.v2PlanArmed() == "" || !strings.Contains(dvOutput(w), "a moment later") {
		t.Fatalf("first Enter: armed %q, answer %q", w.v2PlanArmed(), dvOutput(w))
	}
	key(KeyEvent{Type: KeyEnter, At: at.Add(200 * time.Millisecond)})
	if w.v2PlanArmed() != "" || !strings.Contains(dvOutput(w), "too soon") {
		t.Fatalf("an Enter right after the first: armed %q, answer %q", w.v2PlanArmed(), dvOutput(w))
	}
}
