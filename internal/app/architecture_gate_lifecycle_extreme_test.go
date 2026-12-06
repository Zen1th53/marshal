//go:build !governed

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// allowStoreToUseAPI accepts a revision of the conformance contract in
// which store may (allow) or may not use api.
func allowStoreToUseAPI(t *testing.T, r *Runtime, allow bool, suffix string) {
	t.Helper()
	accepted, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	next := accepted.Contract
	next.Components = append([]projectcontext.Component(nil), accepted.Contract.Components...)
	for i := range next.Components {
		if next.Components[i].ID == "store" {
			next.Components[i].Dependencies = nil
			if allow {
				next.Components[i].Dependencies = []string{"api"}
			}
		}
	}
	acceptWatchContract(t, r, next, suffix)
}

// closeFixture runs one Auto task (store starts using api, which
// the architecture allows at the time) through hand-in, review and merge.
func closeFixture(t *testing.T, mode marshal.WorkMode) (*Runtime, *MarshalService, string) {
	t.Helper()
	return closeFixtureUntil(t, mode, true)
}

func closeFixtureUntil(t *testing.T, mode marshal.WorkMode, merge bool) (*Runtime, *MarshalService, string) {
	t.Helper()
	ctx := context.Background()
	r, dir := conformanceRuntime(t, true)
	// The runtime's state lives in the fixture repository; keep it out of
	// the delivery's clean-checkout check.
	exclude := filepath.Join(gitTest(t, dir, "rev-parse", "--path-format=absolute", "--git-common-dir"), "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte(".marshal/\n/CAPABILITIES.yaml\n/PACK-VERSION.yaml\n/RUNTIME-VERSION.yaml\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	allowStoreToUseAPI(t, r, true, "allow")
	s := conformanceMarshalService(t, r, dir, marshal.ReviewPolicy{CrossReview: marshal.CrossReviewOff}, false)
	if mode != "" {
		rec, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
		if err != nil {
			t.Fatal(err)
		}
		rec.Value.WorkMode = mode
		if _, err := s.Store.SetMarshalSettings(ctx, s.ProjectID, rec.Value, rec.Revision); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.StartPlanning(ctx, "run-arch", "store change", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run-arch"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run-arch", "s1", "update store")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CollectHandIn(ctx, "run-arch", d); err != nil {
		t.Fatal(err)
	}
	if verdict, err := s.Review(ctx, "run-arch", "s1", knownCharge()); err != nil || verdict != marshal.VerdictAccept {
		t.Fatalf("review: %s %v", verdict, err)
	}
	if !merge {
		return r, s, ""
	}
	if err := s.Merge(ctx, "run-arch", "s1"); err != nil {
		t.Fatal(err)
	}
	return r, s, mergedWithReceipt(t, s)
}

// reviewedFixture takes the run up to an accepted task, before its merge.
func reviewedFixture(t *testing.T) (*Runtime, *MarshalService) {
	t.Helper()
	r, s, _ := closeFixtureUntil(t, "", false)
	return r, s
}

func mergedWithReceipt(t *testing.T, s *MarshalService) string {
	t.Helper()
	ctx := t.Context()
	merged := false
	decisions, err := s.Store.MarshalDecisions(ctx, "run-arch")
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range decisions {
		if ev.Type == events.EventTypeMarshalTaskMerged && ev.Data["architecture_receipt"] != nil && ev.Data["architecture_contract"] != nil {
			merged = true
		}
	}
	if !merged {
		t.Fatal("the merge record does not name the architecture it was checked against")
	}
	return gitTest(t, s.Repository, "rev-parse", "refs/heads/main")
}

// The delivered head is checked before the target moves: once the
// architecture no longer allows what the run built, a checks-only Auto
// delivery stops with the reason and main stays where it was.
func TestCloseStopsOnArchitectureDriftBeforeTheTargetMoves(t *testing.T) {
	r, s, main := closeFixture(t, "")
	allowStoreToUseAPI(t, r, false, "forbid")
	err := s.Close(t.Context(), "run-arch")
	var stop *DeliveryStopError
	if !errors.As(err, &stop) || !strings.Contains(stop.Reason, "part store uses part api") {
		t.Fatalf("drifted delivery: %v", err)
	}
	if got := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); got != main {
		t.Fatalf("main moved to %s on a refused delivery", got)
	}
	run, _, loadErr := s.load(t.Context(), "run-arch")
	if loadErr != nil || run.State == marshal.Closed {
		t.Fatalf("run after a refused delivery: %s %v", run.State, loadErr)
	}
}

// A binding that cannot be written is named in the close record instead
// of being dropped, and the delivery still completes.
func TestCloseRecordsAnArchitectureBindingFailure(t *testing.T) {
	_, s, main := closeFixture(t, "")
	// A held lock on the notes ref makes the binding's git note fail.
	common := gitTest(t, s.Repository, "rev-parse", "--path-format=absolute", "--git-common-dir")
	lock := filepath.Join(common, "refs", "notes", architectureNotesRef+".lock")
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(t.Context(), "run-arch"); err != nil {
		t.Fatalf("delivery stopped by a binding failure: %v", err)
	}
	if got := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); got == main {
		t.Fatal("delivery did not move main")
	}
	decisions, err := s.Store.MarshalDecisions(t.Context(), "run-arch")
	if err != nil {
		t.Fatal(err)
	}
	named := false
	for _, ev := range decisions {
		if ev.Type == events.EventTypeMarshalRunClosed {
			text, _ := ev.Data["architecture_binding_error"].(string)
			named = strings.Contains(text, "git note was not written")
		}
	}
	if !named {
		t.Fatalf("the close record does not name the binding failure: %+v", decisions[len(decisions)-1])
	}
}

// A merge interrupted after its candidate was published is acknowledged
// even if the architecture changed since; one interrupted before it was
// published is not published against an architecture it was not checked
// against: the run pauses with the task still accepted.
func TestMergeRecoveryAfterArchitectureChange(t *testing.T) {
	for _, boundary := range []string{"worktree", "git"} {
		t.Run(boundary, func(t *testing.T) {
			r, s := reviewedFixture(t)
			crash := injectKillPoint(s, "merge", boundary)
			if err := s.Merge(t.Context(), "run-arch", "s1"); !errors.Is(err, crash) {
				t.Fatalf("fault not reached: %v", err)
			}
			s.lifecycleBoundary, s.AfterLifecycleEffect = nil, nil
			allowStoreToUseAPI(t, r, false, "forbid")
			if err := s.RecoverPendingOperations(t.Context()); err != nil {
				t.Fatal(err)
			}
			run, _, err := s.load(t.Context(), "run-arch")
			if err != nil {
				t.Fatal(err)
			}
			if run.Operation != nil {
				t.Fatalf("journal retained: %+v", run.Operation)
			}
			state := run.Tasks[taskIndex(run, "s1")].State
			if boundary == "git" && state != marshal.Merged {
				t.Fatalf("published merge not acknowledged: %s", state)
			}
			if boundary == "worktree" && (state != marshal.Accepted || run.Pause == nil) {
				t.Fatalf("unpublished merge published against a changed architecture: %s %+v", state, run.Pause)
			}
		})
	}
}
