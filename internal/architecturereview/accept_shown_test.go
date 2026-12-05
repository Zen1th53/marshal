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
