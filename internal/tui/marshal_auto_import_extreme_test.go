//go:build !governed

package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/goalintake"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

const autoImportDraft = `{"tasks":[{"id":"fix","title":"Fix a typo","worker":"codex","mode":"governed","depends_on":[],"paths":["README.md"],"criteria":["The typo is fixed"],"checks":[{"command":"true","criteria":["The typo is fixed"]}],"instructions":"Fix the typo","expected_output":"README.md corrected"}]}`

func setReadyImportProvider(w *Workspace) {
	openQuietChat(w, "codex")
	w.v2m.at, w.v2m.key = time.Now(), "codex\x00"
	w.v2m.probe = v2Probe{Settings: marshal.DefaultSettings(), Installed: map[string]bool{"codex": true}}
}

func TestAutoImportSubmitsExactPlanWithoutWakingMarshal(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	w, rt := receiptTestWorkspace(t, "auto-plan-import")
	setReadyImportProvider(w)
	ctx := t.Context()
	s := rt.Marshal()
	draft, err := s.DraftFromProposal([]byte(autoImportDraft), "codex")
	if err != nil {
		t.Fatal(err)
	}
	const id = "auto-import"
	imported, err := s.StartPlanningFromDraft(ctx, id, "Fix a typo", draft, marshal.Budget{})
	if err != nil {
		t.Fatal(err)
	}
	client := &mutationClient{}
	w.executionClient = client
	w.draftTell = func(text string) { t.Errorf("approval asked for a model reply: %s", text) }
	if result := w.finishPlanImport(ctx, s, id, imported); !strings.Contains(result, "submitted for automatic approval") {
		t.Fatal(result)
	}
	first := client.command
	op, ok := first.Operation.(control.MarshalApprove)
	if !ok || !op.Imported || first.TargetID != id || first.ExpectedRevision != 1 || op.Reviewed.PlanID != imported.PlanID || op.Reviewed.PlanVersion != imported.PlanVersion {
		t.Fatalf("import approval did not name the exact plan: %+v", first)
	}
	w.finishPlanImport(ctx, s, id, imported)
	if client.command != first {
		t.Fatalf("duplicate import changed the command: %+v vs %+v", client.command, first)
	}
	if _, err := s.Store.SetMarshalRun(ctx, s.ProjectID, id, imported, first.ExpectedRevision); err != nil {
		t.Fatal(err)
	}
	client.command = control.Command{}
	if result := w.finishPlanImport(ctx, s, id, imported); !strings.Contains(result, "approval skipped") || client.command.Operation != nil {
		t.Fatalf("changed run approved: %q %+v", result, client.command)
	}
}

func TestAutoImportReducedGuarantees(t *testing.T) {
	for _, mode := range []string{"automatic", "confirm", "confirm without host", "decline"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(roleCLI("fixture-1")+"exit 91\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			w, rt := receiptTestWorkspace(t, "SESSION-import-confirmation")
			setReadyImportProvider(w)
			s := rt.Marshal()
			settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
			if err != nil {
				t.Fatal(err)
			}
			if mode != "automatic" {
				settings.Value.ReviewPolicy.CrossReview = marshal.CrossReviewOff
			}
			if _, err := s.Store.SetMarshalSettings(ctx, s.ProjectID, settings.Value, settings.Revision); err != nil {
				t.Fatal(err)
			}
			goal := model.GoalContract{ID: "GOAL-import", SessionID: w.sessionID, ProjectID: rt.ProjectIdentity(),
				OriginalRequest: "Fix a typo", ConstitutionVersion: constitution.Current.String(), DesiredOutcome: "Fix a typo",
				ExpectedArtifact: "README.md", SuccessCriteria: []string{"The typo is fixed"}, Risk: model.R0,
				AuthoritySource: "operator", Confirmation: model.ConfirmationApproved, Assessment: map[string]string{}}
			for dimension := range (goalintake.Assessment{}).Dimensions() {
				goal.Assessment[dimension] = string(goalintake.LevelNone)
			}
			if err := s.Store.SaveGoalContract(ctx, goal, 0); err != nil {
				t.Fatal(err)
			}
			profile := checkedRoleProfile("codex", "fixture-1")
			if err := s.Store.SaveHarnessProfile(ctx, profile); err != nil {
				t.Fatal(err)
			}
			draft, err := s.DraftFromProposal([]byte(autoImportDraft), "codex")
			if err != nil {
				t.Fatal(err)
			}
			draft, err = rt.PrepareNativeMarshalDraft(ctx, w.sessionID, draft)
			if err != nil {
				t.Fatal(err)
			}
			const id = "auto-reduced-import"
			imported, err := s.StartPlanningFromDraft(ctx, id, "Fix a typo", draft, marshal.Budget{})
			if err != nil {
				t.Fatal(err)
			}
			m := w.marshalSession()
			m.service, m.runID, m.provider = s, id, "codex"
			w.setMarshalPanel(newMarshalPanel(id, "codex", imported, "plan ready"))
			started := make(chan struct{}, 1)
			s.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
				return constitution.RuntimeState{SandboxAvailable: true, NetworkEnforced: true, AuthorizedActor: true,
					EvidencePresent: true, EvidenceFresh: true, HarnessGovernance: constitution.GovernanceVerified}, nil
			}
			s.InstalledVersion = func(context.Context, string) string { return "fixture-1" }
			s.GovernedDrivers = map[string]driver.Driver{"codex": driver.Governed{Provider: "codex", Run: func(context.Context, driver.Request) ([]marshal.CommandRecord, error) {
				started <- struct{}{}
				return nil, errors.New("worker fixture finished")
			}}}
			var host *app.ExecutionHost
			if mode != "confirm without host" {
				host, err = app.NewExecutionHost(rt)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
				w.executionClient, w.executionHost = host, host
			}
			w.draftTell = func(message string) {
				// Once the run is approved Marshal tells the chat that it
				// started or paused. That is a report, not a question.
				if !strings.HasPrefix(message, marshalNotePrefix+"The run started:") && !strings.HasPrefix(message, marshalNotePrefix+"The run paused") {
					t.Errorf("import asked the planner: %s", message)
				}
			}
			activity := w.finishPlanImport(ctx, s, id, imported)
			if mode != "automatic" {
				// Reobserving the same import must leave a single request.
				w.finishPlanImport(ctx, s, id, imported)
				if mode == "confirm" {
					if _, err := w.marshalApprove(ctx); err != nil {
						t.Fatal(err)
					}
				}
				batch := w.permissions.queue.Take(false)
				if len(batch) != 1 || !batch[0].OwnerConfirmation || !strings.Contains(batch[0].Scope, "Task results will skip independent review") {
					t.Fatalf("owner request: %q, %+v", activity, batch)
				}
				assertDrafting := func() {
					t.Helper()
					run, err := s.Snapshot(ctx, id)
					if err != nil || run.State != marshal.Drafting || run.ApprovalScopeDigest != "" || run.CloseAuthorization != nil ||
						run.Tasks[0].State != marshal.Queued || len(started) != 0 {
						t.Fatalf("unconfirmed import changed: %+v, %v", run, err)
					}
				}
				assertDrafting()
				if host == nil {
					w.permissions.inbox = append(w.permissions.inbox, batch[0])
				}
				choice := 'y'
				if mode == "decline" {
					choice = 'n'
				}
				// The card is the request as the Board shows it. With a
				// host that is the host's copy: the typed /marshal approve
				// above queued the same request (same key) in its own words.
				shown := batch[0]
				for _, it := range w.boardInbox() {
					if it.Request.Key() == batch[0].Key() {
						shown = it.Request
					}
				}
				if mode == "confirm" && !strings.Contains(shown.Reason, "Delivery waits for your Deliver card after the final check passes.") {
					// A typed /marshal approve while the imported plan's card
					// waits keeps that card's words.
					t.Fatalf("the typed approve replaced the imported plan's card text: %q", shown.Reason)
				}
				card := inboxDecision(boardmodel.NewInboxItem(shown))
				// Since v0.9.2 a From-you key answers the card last
				// painted; this card is the one on the Board.
				w.boardUI.decisionRev = w.decisionRevision(card)
				if !w.handleV2DecisionKey(KeyEvent{Type: KeyRune, Rune: choice}, card) {
					t.Fatalf("decision did not take %c", choice)
				}
				if host != nil && len(host.PendingPermissions()) != 0 {
					t.Fatalf("owner request still pending (Board answer %q): %+v", w.boardAnswerText(), host.PendingPermissions())
				}
				if mode == "decline" {
					assertDrafting()
					// Since v0.9.1 ("Delivery in Auto is one owner step") the
					// approval no longer authorizes delivery; it says delivery
					// waits for the owner's Deliver card.
					if !strings.Contains(batch[0].Reason, "Delivery waits for your Deliver card after the final check passes.") {
						t.Fatalf("import approval did not disclose delivery: %q", batch[0].Reason)
					}
					if _, err := w.marshalApprove(ctx); err != nil {
						t.Fatal(err)
					}
					retry := w.permissions.queue.Take(false)
					if len(retry) != 1 || !retry[0].OwnerConfirmation || retry[0].Key() != batch[0].Key() {
						t.Fatalf("same revision did not request fresh owner confirmation: %+v", retry)
					}
					assertDrafting()
					client := &mutationClient{}
					w.executionClient = client
					if err := w.decidePermission(ctx, retry[0], true, "operator popup"); err != nil {
						t.Fatal(err)
					}
					op, ok := client.command.Operation.(control.MarshalApprove)
					if !ok || op.Imported {
						t.Fatalf("fresh confirmation granted the declined import approval: %+v", client.command)
					}
					return
				}
			} else if !strings.Contains(activity, "submitted for automatic approval") || len(host.PendingPermissions()) != 0 {
				t.Fatalf("automatic import: %q, %+v", activity, host.PendingPermissions())
			}
			select {
			case <-started:
			case <-time.After(time.Minute): // a busy machine takes its time
				if host != nil {
					state, _ := host.Snapshot(ctx, control.MarshalExecution{ID: id})
					t.Fatalf("worker did not start: %s", state.MarshalExecution.Error)
				}
				t.Fatalf("worker did not start: %s", w.marshalPanel().Note)
			}
			// Since v0.9.1 delivery in Auto is one owner step: the approval
			// binds the plan and its scope, and delivery waits for the
			// owner's Deliver card after the final check, so no close
			// authorization is granted at approval.
			run, err := s.Snapshot(ctx, id)
			if err != nil || !run.Process05Bound || run.ApprovalScopeDigest == "" || run.CloseAuthorization != nil {
				t.Fatalf("worker started without the plan approval, or with delivery pre-authorized: %+v, %v", run, err)
			}
		})
	}
}

func TestAutoHostedDeliveryStopKeepsTheArchitectureAction(t *testing.T) {
	state := control.MarshalExecutionState{
		RunID: "auto-architecture-review", Run: marshal.Run{State: marshal.Verifying},
		Error:        "Delivery needs an accepted architecture.",
		DeliveryStop: &control.MarshalDeliveryStop{Reason: "Delivery needs an accepted architecture.", Next: "Review and accept the architecture in the Web Board, then retry delivery.", RetryClose: true},
	}
	panel := hostMarshalPanel(state, "codex")
	reason, next, cmd, ok := parseKnownStopNote(panel.Note)
	if !panel.Stopped || !ok || reason != state.DeliveryStop.Reason || next != state.DeliveryStop.Next || cmd != "/marshal close" {
		t.Fatalf("delivery stop lost its action: %+v", panel)
	}
}
