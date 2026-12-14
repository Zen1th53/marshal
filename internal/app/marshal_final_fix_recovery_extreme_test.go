//go:build !governed

package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/verification"
)

const legacyCheckPoint = `Not accepted: the architecture rule "Run a before b. Runtime provides independent result review, clean-sandbox verification and integrated conformance." — Provider observations show a completed before b began; each approved task has one canonical criterion, and fresh Codex result reviews and integrated verification are recorded. However, the required clean-sandbox verification was replaced by host-process-only checks: both outputs explicitly say confinement was refused and execution was unconfined. This is a runtime departure from the accepted invariant, despite passing source checks.`

func TestRuntimeOnlyRefusalPreservesProjectFaults(t *testing.T) {
	if !runtimeOnlyRefusal([]string{`Not accepted: the architecture rule "Marshal runs the assigned checks in a clean sandbox." — Integrated checks ran unconfined on the host.`}) {
		t.Fatal("standalone runtime objection not identified")
	}
	if !otherFixBlocker(marshal.Review{Independent: &marshal.IndependentReview{Blockers: []marshal.ReviewBlocker{{Kind: "criterion", Subject: "CLI output"}}}}, []string{legacyCheckPoint}) {
		t.Fatal("independent code objection lost")
	}
	for _, points := range [][]string{
		nil,
		{legacyCheckPoint, "The output is incorrect."},
		{strings.Replace(legacyCheckPoint, "Run a before b.", "The application needs a sandbox.", 1)},
		{legacyCheckPoint + " Also the README is missing."},
		{strings.Replace(legacyCheckPoint, "However,", "The byte count is wrong. However,", 1)},
		{strings.Replace(legacyCheckPoint, "Runtime provides", "The product provides", 1)},
		{strings.Replace(legacyCheckPoint, "the architecture rule", "the Goal criterion", 1)},
	} {
		if runtimeOnlyRefusal(points) {
			t.Errorf("dismissed %v", points)
		}
	}
}

func TestSavedRuntimeRefusalRecovery(t *testing.T) {
	for _, stage := range []string{"refused", "queued", "lane", "exhausted", "mixed"} {
		t.Run(stage, func(t *testing.T) {
			ctx := t.Context()
			s := mergedRecoveryFixture(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			r, rev, err := s.load(ctx, "run")
			must(err)
			head, ok, err := s.observeIntegrationHead(ctx, "run", r)
			must(err)
			if !ok {
				t.Fatal("missing integration")
			}
			original := r.Tasks[0]
			points := []string{legacyCheckPoint}
			if stage == "mixed" {
				points = append(points, "The output is incorrect.")
			}
			pause := marshal.Pause{Code: marshal.CodeVerificationFailed, Action: marshal.PauseResume, Reason: "independent architecture review withheld delivery", ResumeState: marshal.Verifying, RefusedHead: head, RefusedPoints: points}
			pauseMarshal(&r, pause)
			must(s.save(ctx, "run", r, rev))
			reload := func() { t.Helper(); r, rev, err = s.load(ctx, "run"); must(err) }
			reload()
			if stage != "refused" {
				// Recreate the old planner's derived task, including its approved checks.
				p, err := s.Store.GetPlan(ctx, r.PlanID, r.PlanVersion)
				must(err)
				fix, err := finalFixTask(r, p)
				must(err)
				fix.Files = original.Files
				must(appendFinalFixPlan(&p, fix))
				_, err = s.sealFinalFix(ctx, "run", r, rev, p, fix, r.Pause.NoticeID, nil)
				must(err)
				reload()
				if stage != "queued" {
					task := &r.Tasks[1]
					switch stage {
					case "lane":
						must(marshal.SetTaskState(task, marshal.Escalated))
						pauseMarshal(&r, marshal.Pause{Code: marshal.CodeLaneAdmission, TaskID: task.PlanTaskID, Action: marshal.PauseRetryTask, Reason: "provider switch requires the current task lane parent"})
					default:
						must(marshal.SetTaskState(task, marshal.Reassigned))
						task.ReturnsByAgent = map[string]int{task.Worker: 2}
						task.ResultCommit = head
						pauseMarshal(&r, pause)
					}
					must(s.save(ctx, "run", r, rev))
				}
			}
			must(s.RecoverPendingOperations(ctx))
			reload()
			if stage == "mixed" {
				if !r.FinalCheckRefused() || !r.FinalFixStopped() || !slices.Equal(r.Pause.RefusedPoints, points) {
					t.Fatalf("mixed refusal lost: %+v", r.Pause)
				}
				return
			}
			if r.State != marshal.Verifying || r.Pause != nil || r.FinalFixTask != "" || r.FinalFixRound != 0 || len(r.Tasks) != 1 || r.Tasks[0].State != marshal.Merged || r.Tasks[0].ResultCommit != original.ResultCommit || !marshal.TaskDefinitionUnchanged(r.Tasks[0], original) {
				t.Fatalf("recovered %s, %d tasks, pause %+v", r.State, len(r.Tasks), r.Pause)
			}
			if stage != "refused" {
				archived, err := s.Store.GetMarshalTask(ctx, "run", "final-fix-1")
				must(err)
				if archived.Value.State != marshal.Cancelled {
					t.Fatal(archived.Value.State)
				}
			}
			before := rev
			must(s.RecoverPendingOperations(ctx))
			reload()
			if rev != before {
				t.Fatal("recovered twice")
			}
			result, err := s.VerifyMerged(ctx, "run", knownCharge())
			must(err)
			if result != verification.VerifiedComplete {
				t.Fatal(result)
			}
		})
	}
}
