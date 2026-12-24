package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/verification"
)

// A provider that cannot produce a verdict for a provider-side reason
// (no structured output, a permission it cannot be given, sign-in, a limit,
// a crash, a timeout) is unusable for checks of that run: the check moves to
// the next qualified provider instead of repeating the same one. A refusal
// that comes from the machine itself (agy's headless mode denying every
// command) also holds for later runs for a while.

type checkFailure struct {
	reason string
	at     time.Time
}

const machineCheckFailureWindow = 6 * time.Hour

var checkFailures = struct {
	sync.Mutex
	byKey map[string]checkFailure
}{byKey: map[string]checkFailure{}}

func checkFailureKey(scope, provider string) string {
	return scope + "|" + providerHealthKey(provider)
}

// checkRunScope names one run for the failure registry.
func (s *MarshalService) checkRunScope(run marshal.Run) string {
	id := marshalRunID(run)
	if id == "" {
		id = run.PlanID
	}
	return s.ProjectID + "/" + id
}

// checkUnusable reports why provider cannot check this run's work, if it
// failed to before.
func (s *MarshalService) checkUnusable(run marshal.Run, provider string) (string, bool) {
	checkFailures.Lock()
	defer checkFailures.Unlock()
	if f, ok := checkFailures.byKey[checkFailureKey(s.checkRunScope(run), provider)]; ok {
		return f.reason, true
	}
	if f, ok := checkFailures.byKey[checkFailureKey("machine", provider)]; ok && time.Since(f.at) < machineCheckFailureWindow {
		return f.reason, true
	}
	return "", false
}

func (s *MarshalService) noteCheckFailure(run marshal.Run, provider, reason string, machine bool) {
	checkFailures.Lock()
	defer checkFailures.Unlock()
	f := checkFailure{reason: reason, at: time.Now()}
	checkFailures.byKey[checkFailureKey(s.checkRunScope(run), provider)] = f
	if machine {
		checkFailures.byKey[checkFailureKey("machine", provider)] = f
	}
}

// checkFailuresFor lists "provider: reason" for every provider unusable for
// this run's checks, in a stable order.
func (s *MarshalService) checkFailuresFor(run marshal.Run) []string {
	var out []string
	for _, p := range MarshalProviders() {
		if reason, bad := s.checkUnusable(run, p); bad {
			out = append(out, ProviderDisplayName(p)+": "+reason)
		}
	}
	return out
}

func resetCheckFailures() {
	checkFailures.Lock()
	checkFailures.byKey = map[string]checkFailure{}
	checkFailures.Unlock()
}

// checkerRun is the run as the final check sees it: who may check follows
// the project's current settings (final-provider and the provider on/off
// switches), so a changed setting rescues a paused check. Only who checks
// changes, never what was built or the review policy's guarantees.
func (s *MarshalService) checkerRun(ctx context.Context, run marshal.Run) marshal.Run {
	if s == nil || s.Store == nil || s.ProjectID == "" {
		return run
	}
	rec, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil || (rec.Revision == 0 && run.RetryChecker == "") {
		return run
	}
	if rec.Revision != 0 {
		run.Settings.DisabledProviders = rec.Value.DisabledProviders
	}
	final := run.RetryChecker
	if final == "" {
		final = rec.Value.ReviewPolicy.Effective().FinalProvider
	}
	if run.ReviewPolicy != nil {
		snap := *run.ReviewPolicy
		snap.FinalProvider = final
		run.ReviewPolicy = &snap
	} else {
		run.Settings.ReviewPolicy.FinalProvider = final
	}
	return run
}

var errCheckProviderFault = errors.New("final check provider failed")

// checkerExhaustedError says that every qualified checker failed or is
// unavailable. It carries what failed so the pause can say it.
type checkerExhaustedError struct {
	failed []string
	cause  error
}

func (e *checkerExhaustedError) Error() string {
	return "no qualified checker is left: " + strings.Join(e.failed, "; ")
}
func (e *checkerExhaustedError) Unwrap() error { return e.cause }

// checkerFault classifies err from a final-check or review turn as a
// provider-side failure and returns a short plain reason. machine marks a
// refusal that comes from this machine's setup, not from the run.
func (r *Runtime) checkerFault(provider string, err error) (reason string, machine, ok bool) {
	if err == nil || errors.Is(err, context.Canceled) || provider == "" {
		return "", false, false
	}
	text := err.Error()
	lower := strings.ToLower(text)
	if strings.Contains(lower, "permission denied") && strings.Contains(lower, "no structured marshal output") {
		return "its headless mode refuses the commands a check needs (permission denied)", true, true
	}
	if reason, fault := r.reviewProviderFault(provider, err); fault {
		return reason, false, true
	}
	switch {
	case strings.Contains(lower, "produced no structured marshal output"):
		return "it produced no structured answer", false, true
	case strings.Contains(lower, "marshal turn failed"):
		return "its turn failed", false, true
	case strings.Contains(lower, "marshal model turn:"):
		return "its process failed", false, true
	case strings.Contains(lower, "marshal model json:"):
		return "its answer was not usable", false, true
	case errors.Is(err, ErrMarshalTurnTimeout):
		return "timed out", false, true
	}
	return "", false, false
}

// checkProviderOf reports which provider the next final check will use.
func (s *MarshalService) checkProviderOf(ctx context.Context, run marshal.Run) string {
	if s.VerifierProvider == nil {
		return ""
	}
	p, err := s.VerifierProvider(ctx, run)
	if err != nil {
		return ""
	}
	return p
}

// verifyWithCheckerFailover runs the integrated verification and, when the
// chosen checker fails for a provider-side reason, records it as unusable
// for this run and tries the next qualified one. A verdict of any kind ends
// the loop; only when no qualified checker is left does it return a
// checkerExhaustedError.
func (s *MarshalService) verifyWithCheckerFailover(ctx context.Context, runID string, run marshal.Run, head string, capture bool) (session verification.Session, binding verification.Binding, captureStage bool, err error) {
	ctx, cancel := s.verificationScope(ctx, run)
	defer cancel()
	rt := s.runtime
	for tries := 0; ; tries++ {
		chosen := s.checkProviderOf(ctx, run)
		captureStage = false
		session, binding, err = s.verifyMarshalIntegration(ctx, runID, run, head)
		if err == nil && capture && verification.Evaluate(session, binding, s.clock()) == verification.VerifiedComplete {
			captureStage = true
			err = s.captureIndependentVerification(ctx, runID, run, head, session)
		}
		if errors.Is(context.Cause(ctx), errRepositoryVerificationTimeout) {
			return session, binding, captureStage, errRepositoryVerificationTimeout
		}
		if err == nil && chosen != "" && rt != nil {
			rt.noteProviderSessionSucceeded(chosen)
		}
		if err == nil || chosen == "" || ctx.Err() != nil || tries >= len(MarshalProviders()) {
			return session, binding, captureStage, err
		}
		var reason string
		var machine, fault bool
		if rt != nil {
			reason, machine, fault = rt.checkerFault(chosen, err)
		} else {
			reason, machine, fault = classifyCheckerFaultPlain(err)
		}
		if !fault {
			return session, binding, captureStage, err
		}
		if manualLimitAsk(run) && reason == "quota or rate limit" {
			// The limit is noted now, so the choice of a checker answers with
			// the question. The checker stays usable after its reset.
			_, choiceErr := s.VerifierProvider(ctx, run)
			var stopped *LimitAskError
			if !errors.As(choiceErr, &stopped) {
				stopped = &LimitAskError{Ask: marshal.LimitAsk{Stage: "check", From: chosen, ResetAt: s.limitReset(chosen, "", time.Now())}}
			}
			return session, binding, captureStage, stopped
		}
		s.noteCheckFailure(run, chosen, reason, machine)
		s.recordCheckFailure(ctx, runID, run, chosen, reason, err)
		next := s.checkProviderOf(ctx, run)
		if next == "" || next == chosen || s.isUnusableCheck(run, next) {
			return session, binding, captureStage, &checkerExhaustedError{failed: s.checkFailuresFor(run), cause: err}
		}
		s.noteFinalCheckMoved(ProviderDisplayName(chosen), ProviderDisplayName(next), reason)
	}
}

func (s *MarshalService) isUnusableCheck(run marshal.Run, provider string) bool {
	_, bad := s.checkUnusable(run, provider)
	return bad
}

func classifyCheckerFaultPlain(err error) (string, bool, bool) {
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "no structured marshal output") && strings.Contains(lower, "permission denied"):
		return "its headless mode refuses the commands a check needs (permission denied)", true, true
	case strings.Contains(lower, "no structured marshal output"):
		return "it produced no structured answer", false, true
	}
	return "", false, false
}

func (s *MarshalService) recordCheckFailure(ctx context.Context, runID string, run marshal.Run, provider, reason string, cause error) {
	if s == nil || s.Store == nil {
		return
	}
	_ = s.record(context.WithoutCancel(ctx), runID, "", events.EventTypeMarshalEscalated, map[string]any{
		"role": "independent-verifier", "provider": provider, "reason": "final check provider failed: " + reason,
		"summary": ProviderDisplayName(provider) + " is not used for this run's checks: " + reason, "detail": boundedRedacted(redactWorkerDiagnostic(cause.Error()), runNoticeDetailLimit), "counted": false,
	})
	if s.runtime != nil {
		_ = s.runtime.persistProviderObservation("provider.check_unusable", CanonicalProviderName(provider), map[string]any{"reason": reason, "run": runID}, time.Now().UTC())
	}
}

// exhaustedCheckerPause is the pause for a final check no provider can take.
func exhaustedCheckerPause(e *checkerExhaustedError) (reason, detail string, resolutions []string) {
	reason = fmt.Sprintf("The final check could not run: %s. No other qualified AI tool is left to take it. Your work is merged on the integration branch; nothing was delivered.", strings.Join(e.failed, "; "))
	resolutions = []string{
		"Sign in to or enable another qualified AI tool (for example /marshal settings claude-enabled on), or name one with /marshal settings final-provider <claude|codex|opencode>. The change applies to this paused check, not only to the next run. Then press y to try again.",
		"Or end this run without delivering (/marshal close, or Ctrl+K and choose Close run); the work stays on its integration branch.",
	}
	return redactWorkerDiagnostic(reason), redactWorkerDiagnostic(e.cause.Error()), resolutions
}

// noteMachineCheckFailure records that provider cannot do checks on this
// machine for a while (not tied to one run).
func noteMachineCheckFailure(provider, reason string) {
	checkFailures.Lock()
	defer checkFailures.Unlock()
	checkFailures.byKey[checkFailureKey("machine", provider)] = checkFailure{reason: reason, at: time.Now()}
}

func machineCheckFailure(provider string) (string, bool) {
	checkFailures.Lock()
	defer checkFailures.Unlock()
	if f, ok := checkFailures.byKey[checkFailureKey("machine", provider)]; ok && time.Since(f.at) < machineCheckFailureWindow {
		return f.reason, true
	}
	return "", false
}

// StoppedRunState reports whether a run in state can be closed without
// delivering once nothing drives it: it was building, reviewing, merging or
// waiting for delivery when it stopped.
func StoppedRunState(state marshal.RunState) bool {
	switch state {
	case marshal.Dispatching, marshal.Reviewing, marshal.Merging, marshal.Verifying:
		return true
	}
	return false
}

// DeliveryNotDelivered marks a run the owner ended before delivery: its
// merged work stays on the integration branch and nothing reached the target.
const DeliveryNotDelivered = "not_delivered"

// CloseUndelivered ends a paused or stopped run without delivering anything.
// A stopped run is one no execution drives any more (the owner stopped it, or
// it waited for the owner's Accept and the owner chose to close): its state
// is one of the carried-out states and no worker of it is still live. The
// work stays where it is (named in the result), the target branch is
// untouched and a new goal can start. It returns the integration branch, ""
// when nothing was merged, and the target branch.
func (s *MarshalService) CloseUndelivered(ctx context.Context, runID string) (integration, target string, err error) {
	closed, err := s.CloseUndeliveredDetail(ctx, runID)
	return closed.Integration, closed.Target, err
}

// UndeliveredClose is what closing a run without delivering left behind.
type UndeliveredClose struct {
	// Integration is the run's integration branch: it keeps the merged work.
	// It is "" when nothing was merged.
	Integration string
	// Work is every place that holds work of the run.
	Work marshal.UndeliveredWork
	// Target is the branch the run would have delivered to; it is unchanged.
	Target string
	// WithdrawnRevision is the architecture revision whose Accept the run's
	// delivery waited for and that the close withdrew, 0 for none.
	WithdrawnRevision int64
}

// OwnerClosedReason is the reason recorded when the owner closes a run
// without delivering: the Board shows it as the run closed, not delivered.
const OwnerClosedReason = "run closed without delivery"

// CloseUndeliveredDetail is CloseUndelivered with what the close left
// behind. A run closed undelivered, at its final check (it waited for the
// owner's Accept of an architecture revision) or stopped before it, also
// withdraws the revision that waits for the Accept, the way an
// abandoned revision is withdrawn: it no longer waits for the owner, it
// stays in the proposal history as expired, and the next goal drafts its
// own revision against the accepted architecture.
func (s *MarshalService) CloseUndeliveredDetail(ctx context.Context, runID string) (UndeliveredClose, error) {
	return s.closeUndelivered(ctx, runID, undeliveredCause{})
}

// CloseSupersededRun ends an open run nothing executes, once another goal's
// run supersededBy took its place, so no run stays open unseen. The waiting
// architecture revision belongs to the new goal and stays. It reports false
// for a run with nothing to end.
func (s *MarshalService) CloseSupersededRun(ctx context.Context, runID, supersededBy string) (UndeliveredClose, bool, error) {
	run, _, err := s.load(ctx, runID)
	if err != nil || supersededBy == "" || runID == supersededBy || run.State == marshal.Closed || run.State == marshal.Drafting && !run.AmendmentPendingResume {
		return UndeliveredClose{}, false, err
	}
	closed, err := s.closeUndelivered(ctx, runID, undeliveredCause{supersededBy: supersededBy})
	return closed, err == nil, err
}

// undeliveredCause is why a run ends without delivery when the owner did not
// close it himself.
type undeliveredCause struct {
	supersededBy string // the run of another goal that took its place
	autoLocked   bool   // it is an Auto run and Auto is locked
}

func (s *MarshalService) closeUndelivered(ctx context.Context, runID string, cause undeliveredCause) (UndeliveredClose, error) {
	var out UndeliveredClose
	if id := s.ActiveExecution(runID); id != "" {
		return out, errors.New("the run is still executing; stop it first, then close it")
	}
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return out, err
	}
	if run.State == marshal.Closed {
		return out, errors.New("this run is already closed")
	}
	// A changed plan nobody approved yet waits on a run with its own work.
	changing := run.State == marshal.Drafting && run.AmendmentPendingResume
	paused := run.State == marshal.AwaitingUser && run.Pause != nil || changing
	if !paused && !StoppedRunState(run.State) && !(cause.autoLocked && run.State == marshal.Approved) {
		return out, errors.New("run is not paused")
	}
	if !paused {
		for _, t := range run.Tasks {
			if s.dispatchLive(runID, t.PlanTaskID) {
				return out, errors.New("a worker of task " + t.PlanTaskID + " is still running; stop it first, then close the run")
			}
		}
	}
	if err = unfinishedMarshalOperation(run); err != nil {
		return out, err
	}
	draftVersion := run.PlanVersion
	if changing && run.PendingAmendment != nil {
		// The run ends on the plan it was built from, where its work is found.
		run.PlanVersion = run.PendingAmendment.SourcePlanVersion
	}
	out.Work = s.findUndeliveredWork(ctx, runID, run)
	out.Integration = out.Work.Integration
	out.Target = run.TargetRef
	reason := "the owner closed the run before delivery"
	if cause.autoLocked {
		reason = "Auto is locked in this version"
	}
	if run.Pause != nil {
		reason = run.Pause.Reason
	}
	run.State = marshal.Closed
	run.Pause = nil
	run.PendingAmendment, run.AmendmentPendingResume = nil, false
	run.DeliveryKind = DeliveryNotDelivered
	run.Undelivered = &out.Work
	ctx = context.WithoutCancel(ctx)
	if err = s.saveUndeliveredClose(ctx, runID, run, rev, draftVersion); err != nil {
		return out, err
	}
	if s.runtime != nil {
		_, _ = s.runtime.CloseRunApprovals(ctx, runID, run, "marshal run closed without delivery", s.clock())
	}
	summary := "The owner closed the run without delivering. "
	role := "owner"
	switch {
	case cause.supersededBy != "":
		summary = "The run was closed without delivering because a new goal took its place. "
	case cause.autoLocked:
		role = "marshal"
		summary = "Auto is locked in this version, so its unfinished run was stopped and nothing was delivered. "
	}
	summary += out.Work.Sentences()
	data := map[string]any{
		"role": role, "reason": OwnerClosedReason, "summary": summary,
		"detail": boundedRedacted(reason, runNoticeDetailLimit), "work_place": out.Work.Short(), "counted": false,
	}
	if out.Integration != "" {
		data["integration_branch"] = out.Integration
	}
	// Closed at its final check or stopped earlier: the revision drafted
	// for this run's goal no longer waits for the owner either way.
	if cause.supersededBy != "" {
		data["superseded_by"] = cause.supersededBy
	} else if withdrawn, werr := s.withdrawRevisionOnClose(ctx); werr == nil && withdrawn > 0 {
		out.WithdrawnRevision = withdrawn
		data["withdrawn_revision"] = withdrawn
	}
	return out, s.record(ctx, runID, "", events.EventTypeMarshalEscalated, data)
}

// saveUndeliveredClose stores the closed run. The changed plan it had not
// approved yet (draftVersion) is cancelled in the same write, so it cannot be
// approved for a closed run; another active plan is left alone.
func (s *MarshalService) saveUndeliveredClose(ctx context.Context, runID string, run marshal.Run, rev, draftVersion int64) error {
	if draftVersion != run.PlanVersion {
		draft, err := s.Store.GetPlan(ctx, run.PlanID, draftVersion)
		if err != nil {
			return err
		}
		err = s.Store.SaveMarshalPlanState(ctx, s.ProjectID, runID, draft.Cancel(s.clock()), draftVersion, run, rev, nil)
		if !errors.Is(err, plan.ErrPlanConflict) {
			return err
		}
	}
	return s.save(ctx, runID, run, rev)
}
