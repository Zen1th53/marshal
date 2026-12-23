//go:build !governed

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/verification"
)

// refusedFinalCheckFixture is an Auto run whose fixes are used up and whose
// final check the checker refuses, in a project where one check reports a
// package without tests.
func refusedFinalCheckFixture(t *testing.T) (*Runtime, context.Context, *MarshalService, string, string) {
	t.Helper()
	return finalCheckFixture(t, "FAIL")
}

func finalCheckFixture(t *testing.T, verdict string) (*Runtime, context.Context, *MarshalService, string, string) {
	t.Helper()
	r, ctx, cli, _, verificationID, _ := completionRuntimeFixture(t, "complete")
	session, err := r.store.GetVerificationSession(ctx, verificationID)
	if err != nil {
		t.Fatal(err)
	}
	r.requiredIntegrationSources.mu.Lock()
	source := r.requiredIntegrationSources.byRun[session.Binding.RunID]
	r.requiredIntegrationSources.mu.Unlock()
	script, err := os.ReadFile(cli.Binary)
	if err != nil {
		t.Fatal(err)
	}
	const pass = "{'id':x['id'],'status':'PASS'"
	if !strings.Contains(string(script), pass) {
		t.Fatal("the fixture checker has no verdict to set")
	}
	checker := filepath.Join(t.TempDir(), "checker")
	if err := os.WriteFile(checker, []byte(strings.Replace(string(script), pass, strings.Replace(pass, "PASS", verdict, 1), 1)), 0700); err != nil {
		t.Fatal(err)
	}
	installFixtureCLI(t, "claude", checker)
	service, err := r.MarshalWired(MarshalWiring{Provider: "claude", Approver: func(context.Context, string, string) (string, error) {
		return "", errors.New("only the owner's card approves this delivery")
	}})
	if err != nil {
		t.Fatal(err)
	}
	strongFixtureProviders(t, r, service, "claude")
	service.HandInGuard = nil
	service.Verify = service.verifyByChecks
	service.GateState = service.observedGateState
	service.GovernedCheck = func(_ context.Context, _, _, _, _, command string) marshal.CommandRecord {
		return marshal.CommandRecord{Command: command, Output: "?   \texample.invalid/notes\t[no test files]\nok  \texample.invalid/notes/health\t0.001s [no tests to run]\n"}
	}
	id := source.marshalRunID
	stored, err := r.store.GetMarshalRun(ctx, r.ProjectID(), id)
	if err != nil {
		t.Fatal(err)
	}
	run := stored.Value
	seedChecksOnlyAcceptedReview(t, r, id, run)
	if run.Repository, err = service.repositoryIdentity(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := r.store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		t.Fatal(err)
	}
	run.FinalFixRound = marshal.FinalFixLimit
	run.ApprovalScopeDigest = marshalApprovalDigest(p.ApprovalScopeDigest, run)
	if _, err = r.store.SetMarshalRun(ctx, r.ProjectID(), id, run, stored.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = gitMarshal(ctx, r.ProjectRoot(), "switch", "--detach", run.BaseCommit); err != nil {
		t.Fatal(err)
	}
	return r, ctx, service, id, source.head
}

// deliverAnyway takes the run through the refused final check and the owner's
// Deliver anyway to the Deliver card, and answers it after change ran.
func deliverAnyway(t *testing.T, r *Runtime, ctx context.Context, s *MarshalService, id string, change func()) (marshal.Run, error) {
	t.Helper()
	current := func() (marshal.Run, error) { return s.Snapshot(ctx, id) }
	run, err := s.finish(ctx, id, current, nil)
	if err != nil || !run.FinalCheckRefused() || !run.FinalFixExhausted() {
		t.Fatalf("the final check did not refuse: %s, pause %+v, %v", run.State, run.Pause, err)
	}
	_, revision, err := s.load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RequestDeliveryAnyway(ctx, id, revision); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resume(ctx, id); err != nil {
		t.Fatal(err)
	}
	answered := false
	run, err = s.finish(ctx, id, current, func(marshal.Run) {
		card, confirmed := r.OwnerDeliveryStatus(id)
		if confirmed || card.RunID != id {
			return
		}
		if !strings.HasPrefix(card.Reason, "Deliver anyway") {
			t.Errorf("the card is not the one of Deliver anyway: %q", card.Reason)
		}
		if change != nil {
			change()
		}
		answered = true
		if err := r.ConfirmOwnerDelivery(ctx, card, "test owner delivers anyway"); err != nil {
			t.Error(err)
		}
	})
	if !answered {
		t.Fatalf("no delivery card: %s, pause %+v, %v", run.State, run.Pause, err)
	}
	return run, err
}

// Deliver anyway after a refused final check puts the work on the target when
// nothing changed, also when a check reported tests it did not run.
func TestDeliverAnywayAfterRefusedFinalCheckDelivers(t *testing.T) {
	r, ctx, s, id, head := refusedFinalCheckFixture(t)
	run, err := deliverAnyway(t, r, ctx, s, id, nil)
	if err != nil || run.State != marshal.Closed {
		t.Fatalf("Deliver anyway did not deliver: %s, pause %+v, %v", run.State, run.Pause, err)
	}
	if got := marshalGit(t, r.ProjectRoot(), "rev-parse", run.TargetRef); got != head {
		t.Fatalf("target = %s, want the refused result %s", got, head)
	}
	if run.DeliveryKind != verification.DeliveredChecksOnly || run.ChecksOnly == nil || !run.FinalCheckSkipped || run.FinalCheckCommit != "" {
		t.Fatalf("the delivery reads as fully checked: %q, skipped %v, checked %q", run.DeliveryKind, run.FinalCheckSkipped, run.FinalCheckCommit)
	}
}

// An accepted final check in which a check reported tests it did not run is
// delivered by the ordinary card.
func TestDeliverAcceptedResultWithASkippedCheck(t *testing.T) {
	checkAcceptedDelivery(t, true)
}

func TestDeliverAcceptedResultWithMixedGoPackages(t *testing.T) {
	checkAcceptedDelivery(t, false)
}

func checkAcceptedDelivery(t *testing.T, skipped bool) {
	t.Helper()
	r, ctx, s, id, head := finalCheckFixture(t, "PASS")
	if !skipped {
		s.GovernedCheck = func(_ context.Context, _, _, _, _, command string) marshal.CommandRecord {
			return marshal.CommandRecord{Command: command, Output: "?   \texample.invalid/notes\t[no test files]\nok  \texample.invalid/notes/health\t0.001s\n"}
		}
	}
	run, err := s.finish(ctx, id, func() (marshal.Run, error) { return s.Snapshot(ctx, id) }, func(marshal.Run) {
		if card, confirmed := r.OwnerDeliveryStatus(id); !confirmed && card.RunID == id {
			if err := r.ConfirmOwnerDelivery(ctx, card, "test owner delivers"); err != nil {
				t.Error(err)
			}
		}
	})
	if err != nil || run.State != marshal.Closed || run.FinalCheckSkipped != skipped {
		t.Fatalf("not delivered: %s, skipped %v, pause %+v, %v", run.State, run.FinalCheckSkipped, run.Pause, err)
	}
	if got := marshalGit(t, r.ProjectRoot(), "rev-parse", run.TargetRef); got != head {
		t.Fatalf("target = %s, want %s", got, head)
	}
}

// A real change between the card and the owner's answer still refuses it.
func TestDeliverAnywayRefusesARealChange(t *testing.T) {
	for name, tc := range map[string]struct {
		says   string
		change func(t *testing.T, r *Runtime, s *MarshalService, id string)
	}{
		"target branch": {"the target branch moved", func(t *testing.T, r *Runtime, _ *MarshalService, _ string) {
			tree := marshalGit(t, r.ProjectRoot(), "rev-parse", "refs/heads/main^{tree}")
			commit := marshalGit(t, r.ProjectRoot(), "commit-tree", tree, "-p", "refs/heads/main", "-m", "someone else")
			marshalGit(t, r.ProjectRoot(), "update-ref", "refs/heads/main", commit)
		}},
		"integrated result": {"the integration branch moved", func(t *testing.T, _ *Runtime, s *MarshalService, id string) {
			run, err := s.Snapshot(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			marshalGit(t, filepath.Join(s.Worktrees, integrationTaskID(id, run)), "commit", "--allow-empty", "-m", "someone else")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r, ctx, s, id, head := refusedFinalCheckFixture(t)
			target := ""
			run, err := deliverAnyway(t, r, ctx, s, id, func() {
				tc.change(t, r, s, id)
				target = marshalGit(t, r.ProjectRoot(), "rev-parse", "refs/heads/main")
			})
			if err == nil || !strings.Contains(err.Error(), tc.says) || run.State == marshal.Closed {
				t.Fatalf("a changed project was not refused: %s, %v", run.State, err)
			}
			if got := marshalGit(t, r.ProjectRoot(), "rev-parse", "refs/heads/main"); got != target || got == head {
				t.Fatalf("the refused delivery moved the target to %s", got)
			}
		})
	}
	// The run itself is still compared: only how the checks ran may differ.
	t.Run("run", func(t *testing.T) {
		r, ctx, s, id, head := refusedFinalCheckFixture(t)
		run, rev, err := s.load(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		run.OwnerDeliveryException = head
		if err := s.save(ctx, id, run, rev); err != nil {
			t.Fatal(err)
		}
		if err := r.observeRequiredMarshalIntegrationSource(ctx, s, id, run, head); err != nil {
			t.Fatal(err)
		}
		receipt, err := s.runChecksOnlyReceipt(ctx, id, run, head, "owner-close")
		if err != nil {
			t.Fatal(err)
		}
		setFinalChecks(&run, receipt.HasSkippedChecks(), receiptChecksNotRun(receipt))
		if err := r.retainRequiredChecksOnlyCloseProof(ctx, id, run, head, receipt); err != nil {
			t.Fatalf("the unchanged run was refused: %v", err)
		}
		run.GoalBinding += "-other"
		if err := r.retainRequiredChecksOnlyCloseProof(ctx, id, run, head, receipt); !errors.Is(err, projectcontext.ErrChanged) {
			t.Fatalf("a changed run was accepted: %v", err)
		}
	})
}
