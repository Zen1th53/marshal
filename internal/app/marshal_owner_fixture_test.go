package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/store"
)

// A fixture without a runtime stops at the owner card in Auto. Governed
// fixtures with explicit close still return normally at verification.
func executeToDelivery(t *testing.T, s *MarshalService, ctx context.Context, id string, brief MarshalBrief, observe MarshalObserver) (marshal.Run, error) {
	t.Helper()
	run, err := s.Execute(ctx, id, brief, observe)
	if OwnerDeliveryRequired(run) {
		if !errors.Is(err, ErrOwnerDeliveryRequired) || run.State != marshal.Verifying {
			return run, fmt.Errorf("expected owner delivery at verification, got %s: %v", run.State, err)
		}
		return run, nil
	}
	return run, err
}

// Process 05 fixtures have a live runtime. Stop at the actual card so the
// caller can inspect the merged lanes before delivery cleans them up.
// Earlier pauses and errors must reach the caller unchanged.
func executeUntilOwnerCard(ctx context.Context, s *MarshalService, id string, brief MarshalBrief) (marshal.Run, error) {
	execCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cardIssued := false
	run, err := s.Execute(execCtx, id, brief, func(current marshal.Run) {
		if !OwnerDeliveryRequired(current) || current.State != marshal.Verifying {
			return
		}
		if card, confirmed := s.runtime.OwnerDeliveryStatus(id); card.RunID == id && !confirmed {
			cardIssued = true
			cancel()
		}
	})
	if cardIssued && errors.Is(err, context.Canceled) {
		return s.Snapshot(ctx, id)
	}
	if err == nil && run.State == marshal.Verifying && OwnerDeliveryRequired(run) {
		return run, errors.New("expected execution to wait for the owner card")
	}
	return run, err
}

func deliveryOwner(t *testing.T, s *MarshalService) (*Runtime, context.Context) {
	t.Helper()
	ctx := t.Context()
	repo := s.Repository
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
	stateDir := t.TempDir()
	if err := os.Chmod(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	owner, err := auth.LocalOwner(stateDir, r.ProjectIdentity())
	if err != nil {
		t.Fatal(err)
	}
	local := (&LocalControl{runtime: r, principal: owner}).Context(ctx)
	return r, local
}

// closeRun publishes its request before notifying the observer. Answer that
// exact request synchronously so an earlier refusal never leaves a waiter.
func ownerObserver(t *testing.T, s *MarshalService, id string) MarshalObserver {
	t.Helper()
	r, local := deliveryOwner(t, s)
	s.runtime = r
	return func(marshal.Run) {
		card, confirmed := r.OwnerDeliveryStatus(id)
		if card.RunID == "" || confirmed {
			return
		}
		if card.Kind != permission.OwnerDeliveryKind || !card.OwnerConfirmation {
			t.Fatalf("unexpected delivery card: %+v", card)
		}
		if err := r.ConfirmOwnerDelivery(local, card, "fixture owner confirms delivery"); err != nil {
			t.Fatal(err)
		}
	}
}

func deliverAsOwner(t *testing.T, s *MarshalService, id string) error {
	t.Helper()
	ctx := t.Context()
	run, err := s.Snapshot(ctx, id)
	if err != nil {
		return err
	}
	if !OwnerDeliveryRequired(run) {
		return s.Close(ctx, id)
	}
	if err := s.Close(ctx, id); !errors.Is(err, ErrOwnerDeliveryRequired) {
		t.Fatalf("ordinary close bypassed owner card: %v", err)
	}
	original := s.runtime
	defer func() { s.runtime = original }()
	answer := ownerObserver(t, s, id)
	return s.closeRun(ctx, id, answer, true)
}

func executeAndDeliver(t *testing.T, s *MarshalService, ctx context.Context, id string, brief MarshalBrief, observe MarshalObserver) (marshal.Run, error) {
	t.Helper()
	run, err := s.Snapshot(ctx, id)
	if err != nil {
		return run, err
	}
	if !OwnerDeliveryRequired(run) {
		return s.Execute(ctx, id, brief, observe)
	}
	original := s.runtime
	defer func() { s.runtime = original }()
	// Attach the audit runtime only when all workers have merged. It has
	// no provider settings and must not participate in worker selection.
	var answer MarshalObserver
	return s.Execute(ctx, id, brief, func(current marshal.Run) {
		if current.State == marshal.Verifying && answer == nil {
			answer = ownerObserver(t, s, id)
		}
		if observe != nil {
			observe(current)
		}
		if answer != nil {
			answer(current)
		}
	})
}

func expectedCloseAuthority(run marshal.Run) bool {
	if OwnerDeliveryRequired(run) {
		return run.CloseAuthorization == nil
	}
	return run.ValidCloseAuthorization()
}
