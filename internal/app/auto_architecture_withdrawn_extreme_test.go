//go:build !governed

package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
)

// An owner Accept given while the build runs stays the architecture that
// delivery checks: the task merges and the run delivers with no new ask.
func TestAutoArchitectureAcceptMidBuildDeliversWhenItFits(t *testing.T) {
	r, s, _ := closeFixtureUntil(t, false)
	r.layout.Worktrees = s.Worktrees
	main := gitTest(t, s.Repository, "rev-parse", "refs/heads/main")
	// The owner accepts a revision while s1 waits to merge.
	allowStoreToUseAPI(t, r, true, "mid-build")
	accepted, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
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
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var asked []string
	run, err = s.Execute(ctx, id, MarshalTaskBrief, ownerAnswersDeliverCard(t, r, id, func(run marshal.Run) {
		if strings.HasPrefix(run.ArchitectureProgress, "Review and Accept") || strings.HasPrefix(run.ArchitectureProgress, "Drafting") {
			asked = append(asked, run.ArchitectureProgress)
		}
	}))
	if err != nil || run.State != marshal.Closed {
		t.Fatalf("run = %s, %v", run.State, err)
	}
	if len(asked) > 0 {
		t.Fatalf("delivery asked again after the owner's Accept: %v", asked)
	}
	if head := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); head == main {
		t.Fatal("nothing was delivered")
	}
	if now, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding()); err != nil || now.Digest != accepted.Digest {
		t.Fatalf("accepted architecture changed during delivery: %v", err)
	}
}

// The live failure: the revision drafted at the final check was withdrawn
// (launch revoked) a moment after it appeared, and the run stopped with "the
// architecture proposal is no longer available". The same revision must stay
// acceptable, and the owner's Accept must carry the run to delivery.
func TestAutoArchitectureRevisionWithdrawnIsOfferedAgain(t *testing.T) {
	r, s, main := closeFixtureUntil(t, true)
	r.layout.Worktrees = s.Worktrees
	allowStoreToUseAPI(t, r, false, "forbid")
	previous, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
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
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	result := make(chan error, 1)
	progress := make(chan string, 16)
	observe := ownerAnswersDeliverCard(t, r, id, func(run marshal.Run) {
		if run.ArchitectureProgress != "" {
			select {
			case progress <- run.ArchitectureProgress:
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
	waitProgress := func(prefix string) {
		t.Helper()
		for {
			select {
			case p := <-progress:
				if strings.HasPrefix(p, prefix) {
					return
				}
			case err := <-result:
				t.Fatalf("run stopped before %q: %v", prefix, err)
			case <-ctx.Done():
				t.Fatalf("no %q", prefix)
			}
		}
	}
	waitProgress("Drafting revision ")
	waitProgress("Review and Accept revision ")
	first, found, err := r.store.ReadPendingProjectContract(ctx, r.ProjectContractBinding(), "")
	if err != nil || !found || first.Revision != previous.Version+1 || first.Launch != SyncLaunch {
		t.Fatalf("drafted revision = %+v, found %t, %v", first, found, err)
	}
	// What the terminal used to do on its next proposal recovery pass.
	if err := r.store.ExpireMCPLaunch(ctx, r.ProjectContractBinding().StorageID, SyncLaunch); err != nil {
		t.Fatal(err)
	}
	var again store.PendingProjectContract
	for {
		var found bool
		again, found, err = r.store.ReadPendingProjectContract(ctx, r.ProjectContractBinding(), "")
		if err != nil {
			t.Fatal(err)
		}
		if found {
			break
		}
		select {
		case err := <-result:
			t.Fatalf("run stopped after the revision was withdrawn: %v", err)
		case <-ctx.Done():
			t.Fatal("the withdrawn revision was not offered again")
		case <-time.After(20 * time.Millisecond):
		}
	}
	if again.Digest != first.Digest || again.Revision != first.Revision {
		t.Fatalf("the revision offered again differs: %s rev %d, was %s rev %d", again.Digest, again.Revision, first.Digest, first.Revision)
	}
	if head := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); head != main {
		t.Fatalf("delivery moved before Accept: %s", head)
	}
	if _, _, err := r.store.RecordProjectContractInstruction(ctx, r.ProjectContractBinding(), "session", again.Launch, "browser:withdrawn", store.BrowserAcceptanceInstruction, time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if applied, err := r.ApplyOwnerAcceptedProjectContract(ctx); err != nil || !applied {
		t.Fatalf("Accept was not applied: %t %v", applied, err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("run did not deliver after Accept: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("Accept did not continue the run")
	}
	if head := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); head == main {
		t.Fatal("nothing was delivered after Accept")
	}
}

// When the revision cannot be offered again, the stop says why; it is never
// an unexplained stop.
func TestArchitectureWithdrawnStopSaysWhy(t *testing.T) {
	err := architectureWithdrawnStop(3)
	var stop *DeliveryStopError
	if !errors.As(err, &stop) {
		t.Fatalf("not a delivery stop: %v", err)
	}
	reason, next := stop.StopReason()
	if !strings.Contains(reason, "revision 3 was withdrawn") || next == "" {
		t.Fatalf("stop = %q / %q", reason, next)
	}
}
