//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
)

// executeUntilAccept runs id until its delivery waits for the owner's Accept
// and returns the execution's result channel and its cancel.
func executeUntilAccept(t *testing.T, s *MarshalService, id string) (<-chan error, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	result := make(chan error, 1)
	waiting := make(chan struct{}, 1)
	observe := ownerAnswersDeliverCard(t, s.runtime, id, func(run marshal.Run) {
		if strings.HasPrefix(run.ArchitectureProgress, "Review and Accept revision ") {
			select {
			case waiting <- struct{}{}:
			default:
			}
		}
	})
	go func() {
		run, err := s.Execute(ctx, id, MarshalTaskBrief, observe)
		if err == nil && run.State != marshal.Closed {
			err = errors.New("run state " + string(run.State))
		}
		result <- err
	}()
	select {
	case <-waiting:
	case err := <-result:
		cancel()
		t.Fatalf("run %s stopped before the owner could Accept: %v", id, err)
	case <-ctx.Done():
		cancel()
		t.Fatalf("run %s reached no Accept", id)
	}
	return result, cancel
}

// The live failure: the owner closed a run that waited only for the Accept
// of architecture revision N, and revision N stayed pending into the next
// goal ("Accept the architecture (rev N)" on From you, "Review and Accept
// revision N" in the Inbox). Closing without delivering withdraws that
// revision; nothing waits for the owner any more; the next goal's run
// drafts its own revision, which the owner accepts and which delivers.
func TestCloseAtAcceptWithdrawsRevisionAndNextGoalDelivers(t *testing.T) {
	r, s, main := closeFixtureUntil(t, true)
	r.layout.Worktrees = s.Worktrees
	allowStoreToUseAPI(t, r, false, "forbid")
	const id = "run-arch"
	run, rev, err := s.load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	run.Settings.AcceptanceMode = marshal.AcceptMarshal
	run.CloseAuthorization = closeAuthorization(run, "user")
	if err := s.save(t.Context(), id, run, rev); err != nil {
		t.Fatal(err)
	}
	result, cancel := executeUntilAccept(t, s, id)
	binding := r.ProjectContractBinding()
	first, found, err := r.store.ReadPendingProjectContract(t.Context(), binding, "")
	if err != nil || !found {
		t.Fatalf("no pending revision: %t %v", found, err)
	}
	// The owner's confirmed close: the TUI stops the execution, then closes.
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("stopped execution returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting execution did not stop")
	}
	closed, err := s.CloseUndeliveredDetail(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if closed.WithdrawnRevision != first.Revision {
		t.Fatalf("withdrawn revision = %d, want %d", closed.WithdrawnRevision, first.Revision)
	}
	// What every summary of the closed run reads: not delivered, and the
	// branch that holds the work.
	if after, _, err := s.load(t.Context(), id); err != nil || after.DeliveryKind != DeliveryNotDelivered || IntegrationBranch(id, after) != closed.Integration {
		t.Fatalf("closed run: delivery %q branch %q, close named %q (%v)", after.DeliveryKind, IntegrationBranch(id, after), closed.Integration, err)
	}
	if _, found, err := r.store.ReadPendingProjectContract(t.Context(), binding, ""); err != nil || found {
		t.Fatalf("the closed run's revision still waits for the owner: %t %v", found, err)
	}
	p, err := r.store.MCPProposal(t.Context(), binding.StorageID, first.Occurrence)
	if err != nil || p.State != "expired" {
		t.Fatalf("withdrawn proposal state = %q, %v (it stays in history as expired)", p.State, err)
	}
	if head := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); head != main {
		t.Fatalf("closing moved main: %s", head)
	}
	// The withdrawn revision's review page says why it cannot be accepted,
	// and an Accept of it binds nothing in the store.
	note, err := r.WithdrawnReviewNote(t.Context(), first.ID, first.Revision, first.Digest)
	if want := fmt.Sprintf(WithdrawnByCloseNote, first.Revision); err != nil || note != want {
		t.Fatalf("withdrawn note = %q %v, want %q", note, err, want)
	}
	if _, err := r.store.RecordProjectContractBrowserAcceptance(t.Context(), binding, "session", first.Launch, "browser:withdrawn-click", first.Digest, time.Now().UTC()); err == nil {
		t.Fatal("the store bound an Accept to the withdrawn revision")
	}
	if _, found, _ := r.store.ReadPendingProjectContract(t.Context(), binding, ""); found {
		t.Fatal("an Accept click revived the withdrawn revision")
	}
	if _, _, err := s.CloseUndelivered(t.Context(), id); err == nil || !strings.Contains(err.Error(), "already closed") {
		t.Fatalf("second close: %v", err)
	}

	// The next goal: a new run builds the same change from main and waits
	// for its own revision.
	const next = "run-next"
	model := s.Model.(marshalFakeModel)
	model.draft.Plan.ID = "PLAN-next"
	s.Model = model
	approveArchitectureFixture(t, s, next, true)
	d, err := s.Dispatch(t.Context(), next, "s1", "update store")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CollectHandIn(t.Context(), next, d); err != nil {
		t.Fatal(err)
	}
	if verdict, err := s.Review(t.Context(), next, "s1", knownCharge()); err != nil || verdict != marshal.VerdictAccept {
		t.Fatalf("review: %s %v", verdict, err)
	}
	if err := s.Merge(t.Context(), next, "s1"); err != nil {
		t.Fatal(err)
	}
	nextRun, rev, err := s.load(t.Context(), next)
	if err != nil {
		t.Fatal(err)
	}
	nextRun.Settings.AcceptanceMode = marshal.AcceptMarshal
	nextRun.CloseAuthorization = closeAuthorization(nextRun, "user")
	if err := s.save(t.Context(), next, nextRun, rev); err != nil {
		t.Fatal(err)
	}
	result, cancel = executeUntilAccept(t, s, next)
	defer cancel()
	own, found, err := r.store.ReadPendingProjectContract(t.Context(), binding, "")
	if err != nil || !found {
		t.Fatalf("the next goal drafted no revision: %t %v", found, err)
	}
	if own.Occurrence == first.Occurrence {
		t.Fatal("the next goal waits for the withdrawn revision")
	}
	// The store numbers the next proposal from the active contract, so it
	// takes the withdrawn number again; that one number is what every
	// label names, and the new proposal is not read as withdrawn.
	if own.Revision != first.Revision {
		t.Fatalf("next proposal is rev %d, the withdrawn one was rev %d", own.Revision, first.Revision)
	}
	if note, err := r.WithdrawnReviewNote(t.Context(), own.ID, own.Revision, own.Digest); err != nil || note != "" {
		t.Fatalf("the waiting proposal reads as withdrawn: %q %v", note, err)
	}
	if _, _, err := r.store.RecordProjectContractInstruction(t.Context(), binding, "session", own.Launch, "browser:next", store.BrowserAcceptanceInstruction, time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if applied, err := r.ApplyOwnerAcceptedProjectContract(t.Context()); err != nil || !applied {
		t.Fatalf("Accept was not applied: %t %v", applied, err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("the next goal did not deliver after Accept: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Accept did not continue the next goal's run")
	}
	if head := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); head == main {
		t.Fatal("the next goal delivered nothing")
	}
}

// A run stopped before its final check and then closed without delivering
// also withdraws the revision that waits for the owner's Accept: nothing of
// the closed run waits for the owner.
func TestCloseBeforeFinalCheckWithdrawsRevision(t *testing.T) {
	r, s, _ := closeFixtureUntil(t, true)
	r.layout.Worktrees = s.Worktrees
	allowStoreToUseAPI(t, r, false, "forbid")
	const id = "run-arch"
	run, rev, err := s.load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	run.Settings.AcceptanceMode = marshal.AcceptMarshal
	run.CloseAuthorization = closeAuthorization(run, "user")
	if err := s.save(t.Context(), id, run, rev); err != nil {
		t.Fatal(err)
	}
	result, cancel := executeUntilAccept(t, s, id)
	binding := r.ProjectContractBinding()
	first, found, err := r.store.ReadPendingProjectContract(t.Context(), binding, "")
	if err != nil || !found {
		t.Fatalf("no pending revision: %t %v", found, err)
	}
	cancel()
	<-result
	// Stopped while building: the run is not at its final check.
	run, rev, err = s.load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	run.State = marshal.Dispatching
	if err := s.save(t.Context(), id, run, rev); err != nil {
		t.Fatal(err)
	}
	closed, err := s.CloseUndeliveredDetail(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if closed.WithdrawnRevision != first.Revision {
		t.Fatalf("withdrawn revision = %d, want %d", closed.WithdrawnRevision, first.Revision)
	}
	if _, found, err := r.store.ReadPendingProjectContract(t.Context(), binding, ""); err != nil || found {
		t.Fatalf("the closed run's revision still waits for the owner: %t %v", found, err)
	}
	if note, _ := r.WithdrawnReviewNote(t.Context(), first.ID, first.Revision, first.Digest); note != fmt.Sprintf(WithdrawnByCloseNote, first.Revision) {
		t.Fatalf("review note: %q", note)
	}
}
