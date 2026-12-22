package app

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// Older releases stored the rendered shortfalls, without a machine-readable
// cause. Match the entire explanation, including only affirmative observations
// before the objection. An unknown clause could be a real project defect.
var hostCheckObjection = regexp.MustCompile(`(?i)^` +
	`(?:provider observations show [\w-]+ completed before [\w-]+ began; each approved task has one canonical criterion, and fresh [\w-]+ result reviews and integrated verification are recorded\. however, )?` +
	`(?:(?:the required )?clean[- ]sandbox verification was replaced by host-process-only checks` +
	`(?:: both outputs explicitly say confinement was refused and execution was unconfined)?` +
	`|(?:marshal(?:'s)? |runtime )?(?:integrated |approved )?checks ran unconfined on the host(?: as the user by design)?` +
	`|confinement was refused and execution was unconfined)` +
	`(?:\. this is a runtime departure from the accepted invariant, despite passing source checks)?\.?$`)

func runtimeOnlyRefusal(points []string) bool {
	if len(points) == 0 {
		return false
	}
	for _, point := range points {
		text, ok := strings.CutPrefix(point, `Not accepted: the architecture rule "`)
		rule, reason, split := strings.Cut(text, `" — `)
		project := projectcontext.ProjectInvariant(rule)
		if !ok || !split || project == rule || !hostCheckObjection.MatchString(strings.TrimSpace(reason)) {
			return false
		}
		// An explicit confinement requirement on the product itself takes
		// precedence when the wording is ambiguous.
		if text := strings.ToLower(project); strings.Contains(text, "sandbox") || strings.Contains(text, "confinement") {
			return false
		}
	}
	return true
}

// Only a saved Auto refusal or its own unfinished, unchanged repair may be
// retired. Never resume an unrelated owner, safety or execution stop.
func obsoleteRuntimeRefusal(r marshal.Run) (head string, removeFix bool) {
	if !isExtremeBuild || r.Settings.EffectiveWorkMode() != marshal.WorkModeAuto || r.Operation != nil ||
		r.PendingAmendment != nil || r.AmendmentPendingResume || r.CommandFence != "" || len(r.DeferredSafetyPauses) != 0 {
		return "", false
	}
	if r.Pause != nil && (len(r.Pause.BrokenChecks) != 0 || r.Pause.ArchitectureNAReview != "") {
		return "", false
	}
	i := len(r.Tasks) - 1
	for j, task := range r.Tasks {
		if task.State == marshal.Merged {
			continue
		}
		if j != i || i == 0 || r.FinalFixRound < 1 || r.FinalFixHead == "" || task.PlanTaskID != r.FinalFixTask ||
			task.Title != "Final check fix" || !runtimeOnlyRefusal(task.Criteria) ||
			task.ResultCommit != "" && task.ResultCommit != r.FinalFixHead {
			return "", false
		}
		for _, check := range task.Checks {
			if !slices.Equal(check.Criteria, task.Criteria) {
				return "", false
			}
		}
		switch {
		case r.FinalCheckRefused() && r.FinalFixStopped():
			if r.Pause.RefusedHead != r.FinalFixHead || !slices.Equal(task.Criteria, r.Pause.RefusedPoints) {
				return "", false
			}
		case r.State == marshal.AwaitingUser && r.Pause != nil && r.Pause.Code == marshal.CodeLaneAdmission:
			if r.Pause.TaskID != task.PlanTaskID || task.State != marshal.Escalated || len(r.Pause.RefusedPoints) > 0 {
				return "", false
			}
		case r.Pause == nil && (r.State == marshal.Approved || r.State == marshal.Dispatching || r.State == marshal.Reviewing):
			if task.State != marshal.Queued && task.State != marshal.Returned && task.State != marshal.Reassigned {
				return "", false
			}
		default:
			return "", false
		}
		return r.FinalFixHead, true
	}
	if i >= 0 && r.FinalCheckRefused() && runtimeOnlyRefusal(r.Pause.RefusedPoints) {
		return r.Pause.RefusedHead, false
	}
	return "", false
}

// Called under the run writer at startup. Re-enter ordinary verification,
// without carrying a delivery exception, a prior check receipt or consent.
func (s *MarshalService) recoverRuntimeRefusal(ctx context.Context, id string, r marshal.Run, rev int64) error {
	want, removeFix := obsoleteRuntimeRefusal(r)
	if want == "" {
		return nil
	}
	if removeFix {
		fix := r.Tasks[len(r.Tasks)-1]
		attempt, err := s.Store.MarshalLastAttempt(ctx, id, fix.PlanTaskID)
		if err != nil {
			return err
		}
		if attempt > fix.EvidenceAttemptBase {
			review, err := s.Store.GetMarshalReview(ctx, id, fix.PlanTaskID, attempt)
			if err != nil {
				return err
			}
			if otherFixBlocker(review.Value, fix.Criteria) {
				return nil
			}
		}
	}
	head, exists, err := s.observeIntegrationHead(ctx, id, r)
	if err != nil {
		return err
	}
	if !exists || head != want {
		return errors.New("the integration head changed since the final check refusal")
	}
	binding, err := s.resolveApprovedDeliveryBinding(ctx, r, false)
	if err != nil {
		return err
	}
	if err := s.checkGoverningIntegrity(ctx, id, r); err != nil {
		return err
	}
	next := r
	next.State, next.Pause = marshal.Verifying, nil
	next.ChecksOnly, next.CloseAuthorization, next.OwnerDeliveryException = nil, nil, ""
	next.ManualVerificationCommit = ""
	setFinalChecks(&next, false, nil)
	if !removeFix {
		return s.save(ctx, id, next, rev)
	}

	// A derived fix added criteria, check mappings, assignments and graph
	// edges. Restore the preceding approved scope as a new immutable revision
	// so the canonical verifier sees exactly the retained work.
	p := binding.Plan
	n := len(r.Tasks) - 1
	if p.RevisionReason != marshal.FinalFixOrder || p.Supersedes != p.Version-1 || len(p.Tasks) != len(r.Tasks) ||
		p.Tasks[n].ID != r.FinalFixTask || !slices.Equal(p.Tasks[n].Criteria, r.Tasks[n].Criteria) {
		return errors.New("cannot identify the original final check fix plan")
	}
	prior, err := s.Store.GetPlan(ctx, p.ID, p.Supersedes)
	if err != nil {
		return err
	}
	if prior.State != plan.StateApproved || prior.ProjectID != p.ProjectID || prior.Goal != p.Goal ||
		prior.ArchitectureAtDelivery != p.ArchitectureAtDelivery || prior.Budget != p.Budget || prior.Mode != p.Mode ||
		!slices.Equal(prior.HardConstraints, p.HardConstraints) || !slices.Equal(prior.DoNotDo, p.DoNotDo) ||
		prior.ApprovedScope == nil || prior.ApprovalScopeDigest != prior.ApprovedScope.Digest() ||
		!reflect.DeepEqual(prior.Tasks, p.Tasks[:n]) || !reflect.DeepEqual(prior.RequiredProjectContract, p.RequiredProjectContract) {
		return errors.New("final check fix changed the approved project obligations")
	}
	for _, task := range prior.Tasks {
		if !slices.Equal(prior.Checks[task.ID], p.Checks[task.ID]) {
			return errors.New("final check fix changed the approved checks")
		}
	}
	next.Tasks, _, err = s.mapPausedPlanTasks(ctx, id, r, r.Tasks[:n], rev)
	if err != nil {
		return err
	}
	if err := validateRunDesignReview(next); err != nil {
		return err
	}
	prior.Version, prior.State = p.Version, plan.StateReady
	prior, err = prior.Approve(s.clock())
	if err != nil {
		return err
	}
	prior.Supersedes, prior.Version = p.Version, p.Version+1
	prior.RevisionReason = "Retire obsolete Marshal sandbox requirement and rerun final checks"
	next.PlanVersion = prior.Version
	next.FinalFixRound--
	next.FinalFixTask, next.FinalFixHead, next.FinalFixWidened = "", "", false
	next.Repository, err = s.repositoryIdentity(ctx)
	if err != nil {
		return err
	}
	next.ReviewPolicy = marshal.NewReviewPolicySnapshot(r.EffectiveReviewPolicy(), prior.ApprovalScopeDigest, "final-check-recovery", s.clock())
	next.ApprovalScopeDigest = marshalApprovalDigest(prior.ApprovalScopeDigest, next)
	event, err := s.decisionEvent(id, r.FinalFixTask, events.EventTypeMarshalPlanAmended, map[string]any{
		"plan_version": prior.Version, "reason": prior.RevisionReason, "head": head,
	})
	if err != nil {
		return err
	}
	return s.Store.SaveMarshalPlanState(ctx, s.ProjectID, id, prior, p.Version, next, rev, &event)
}

// An exhausted repair can have a newer, additional objection from either
// reviewer. A different blocker or a broken check still needs attention.
func otherFixBlocker(review marshal.Review, criteria []string) bool {
	other := func(b marshal.ReviewBlocker) bool {
		return b.Kind != "criterion" || !slices.Contains(criteria, b.Subject)
	}
	if review.BrokenCheck != "" || review.MissingTask != "" || review.MissingPath != "" || slices.ContainsFunc(review.Blockers, other) {
		return true
	}
	cross := review.Independent
	return cross != nil && (cross.BrokenCheck != "" || slices.ContainsFunc(cross.Blockers, other))
}
