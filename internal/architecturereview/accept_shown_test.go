package architecturereview

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

// The terminal Accept is bound to what the review showed when the owner
// armed it. A builder chosen in the open page, or a revision from answered
// feedback, between the two Enters is refused, not approved unseen; with
// nothing changed the Accept goes through as the page's own would.
func TestTerminalAcceptIsBoundToWhatWasShown(t *testing.T) {
	r := builderReview(t, filepath.Join(t.TempDir(), "state"), allAvailableBuilders, nil)
	shown := r.Shown()
	if err := applyFixture(t, r, builderRequest(t, r, "capture", "codex")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AcceptShown(t.Context(), &shown); !errors.Is(err, ErrChangedSinceShown) {
		t.Fatalf("builder change between arm and accept: %v", err)
	}
	if stateFixture(t, r)["approved"] == true {
		t.Fatal("approved what the owner never saw")
	}
	shown = r.Shown()
	if _, err := r.AcceptShown(t.Context(), &shown); err != nil {
		t.Fatalf("unchanged review: %v", err)
	}
	if stateFixture(t, r)["approved"] != true {
		t.Fatal("not approved")
	}
}

func TestTerminalAcceptRefusesANewRevision(t *testing.T) {
	r := builderReview(t, filepath.Join(t.TempDir(), "state"), allAvailableBuilders, func(ctx context.Context, e json.RawMessage) (json.RawMessage, error) {
		return resultFixture(e, "proposed_change", true), nil
	})
	shown := r.Shown()
	q := requestFixture(t, r, "submit")
	q["request_type"] = "change"
	q["comment"] = "Rename selected Capture to Packet observer only"
	if err := applyFixture(t, r, q); err != nil {
		t.Fatal(err)
	}
	waitFixture(t, r, "proposed_change")
	if _, err := r.AcceptShown(t.Context(), &shown); !errors.Is(err, ErrChangedSinceShown) {
		t.Fatalf("revision change between arm and accept: %v", err)
	}
}

// The terminal Accept binds the design review the owner was shown: a design
// that changed between the two Enters, even within the page's five-second
// design cache, is refused, and an unchanged one records the digest shown.
// Before, the digest was read again at Accept time and sent as if shown.
func TestTerminalAcceptIsBoundToTheDesignShown(t *testing.T) {
	design := `{"findings":[{"provider":"codex","text":"First finding"}]}`
	view, err := GenericLayouts(proposalFixture())
	if err != nil {
		t.Fatal(err)
	}
	r, err := New(Config{Context: t.Context(), Project: "fixture", ArchitectureID: "architecture-fixture", StateDir: filepath.Join(t.TempDir(), "state"), Proposal: proposalFixture(), Layouts: view,
		Design: func(context.Context) (json.RawMessage, error) { return json.RawMessage(design), nil }})
	if err != nil {
		t.Fatal(err)
	}
	shown := r.Shown()
	// The design changes within the five-second cache: a cached read still
	// returns the old one, which the Accept sent before.
	design = `{"findings":[{"provider":"codex","text":"A different finding"}]}`
	r.mu.Lock()
	_, cached, _ := r.design(t.Context())
	r.mu.Unlock()
	if cached != shown.designDigest {
		t.Fatal("the fixture expects the cached design to be the shown one")
	}
	if _, err := r.AcceptShown(t.Context(), &shown); !errors.Is(err, ErrChangedSinceShown) {
		t.Fatalf("design change between arm and accept: %v", err)
	}
	if stateFixture(t, r)["approved"] == true {
		t.Fatal("approved a design the owner never saw")
	}
	shown = r.Shown()
	if _, err := r.AcceptShown(t.Context(), &shown); err != nil {
		t.Fatalf("unchanged design: %v", err)
	}
	approval := stateFixture(t, r)["approval"].(map[string]any)
	if approval["design_digest"] != shown.designDigest || shown.designDigest == "" {
		t.Fatalf("approval.design_digest = %v, want the shown %q", approval["design_digest"], shown.designDigest)
	}
}
