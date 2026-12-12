//go:build !governed

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestAutoDeliveryRequiresExactOwnerConfirmation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	s, repo := marshalFixture(t, 1)
	const runID = "run"
	if _, err := s.StartPlanning(ctx, runID, "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, runID); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, runID, "a", "write file")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CollectHandIn(ctx, runID, d); err != nil {
		t.Fatal(err)
	}
	if verdict, err := s.Review(ctx, runID, "a", knownCharge()); err != nil || verdict != marshal.VerdictAccept {
		t.Fatalf("fixture review: %s, %v", verdict, err)
	}
	if err := s.Merge(ctx, runID, "a"); err != nil {
		t.Fatal(err)
	}
	before := marshalGit(t, repo, "rev-parse", "refs/heads/main")
	run, err := s.Snapshot(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	head, exists, err := s.observeIntegrationHead(ctx, runID, run)
	if err != nil || !exists || head == before {
		t.Fatalf("fixture needs an undelivered integration commit: head=%q exists=%v err=%v", head, exists, err)
	}
	// Runtime permission evidence uses the legacy project key. Keep that row
	// in a separate fixture store from the plan's canonical project row.
	audit, err := store.Open(ctx, filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = audit.Close() })
	if err := audit.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := audit.InitProject(ctx, model.Project{ID: localProjectID, Repository: repo, DefaultBranch: "main", PackVersion: "test"}); err != nil {
		t.Fatal(err)
	}
	r := &Runtime{store: audit}
	s.runtime = r
	stateDir := t.TempDir()
	if err := os.Chmod(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	owner, err := auth.LocalOwner(stateDir, r.ProjectIdentity())
	if err != nil {
		t.Fatal(err)
	}
	local := (&LocalControl{runtime: r, principal: owner}).Context(ctx)

	if err := s.Close(ctx, runID); !errors.Is(err, ErrOwnerDeliveryRequired) {
		t.Fatalf("ordinary Auto close: %v, want owner-card refusal", err)
	}
	cardReady, done := make(chan struct{}, 1), make(chan error, 1)
	go func() {
		done <- s.closeRun(ctx, runID, func(marshal.Run) {
			select {
			case cardReady <- struct{}{}:
			default:
			}
		}, true)
	}()
	finished := false
	defer func() {
		cancel()
		if !finished {
			<-done
		}
	}()
	select {
	case <-cardReady:
	case err := <-done:
		finished = true
		t.Fatalf("delivery returned before issuing the card: %v", err)
	case <-ctx.Done():
		t.Fatal("delivery did not issue a card")
	}
	cards := r.PendingOwnerDeliveries()
	if len(cards) != 1 || cards[0].Kind != permission.OwnerDeliveryKind || !cards[0].OwnerConfirmation {
		t.Fatalf("pending delivery cards = %+v", cards)
	}
	card := cards[0]
	if err := r.ConfirmOwnerDelivery(ctx, card, "test untrusted answer"); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("untrusted card answer: %v", err)
	}
	changed := card
	changed.OwnerConfirmation = false
	if err := r.ConfirmOwnerDelivery(local, changed, "test changed card"); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("answer without OwnerConfirmation: %v", err)
	}
	if err := r.CommandPermission(local, card, true, "test generic permission"); err != nil {
		t.Fatal(err)
	}
	if pending := r.PendingOwnerDeliveries(); len(pending) != 1 || pending[0] != card {
		t.Fatalf("generic permission consumed the delivery card: %+v", pending)
	}
	if got := marshalGit(t, repo, "rev-parse", "refs/heads/main"); got != before {
		t.Fatalf("target moved before owner confirmation: %s, want %s", got, before)
	}

	if err := r.ConfirmOwnerDelivery(local, card, "test owner confirms delivery"); err != nil {
		t.Fatal(err)
	}
	err = <-done
	finished = true
	if err != nil {
		t.Fatal(err)
	}
	if got := marshalGit(t, repo, "rev-parse", "refs/heads/main"); got != head {
		t.Fatalf("target after owner confirmation = %s, want verified head %s", got, head)
	}
}
