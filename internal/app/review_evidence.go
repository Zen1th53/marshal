package app

import (
	"context"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/verification"
)

// References address runtime artifacts in the exact stored hand-in, never claims.
// An absent diff on an unchanged result is dropped only alongside its exact
// commit citation. A file the reviewer read for context but the hand-in did not change is not
// a hand-in artifact: it is dropped from the evidence instead of stopping the
// review, and the review must still cite at least one resolved artifact. Any
// other unresolved reference is refused. Unmatched checks are likewise dropped;
// callers record the notes, and at least one artifact must still resolve.
func resolveReviewReferences(review marshal.Review, h marshal.HandIn) ([]string, error) {
	refs, _, err := resolveReviewReferencesWithNotes(review, h)
	return refs, err
}

// Notes are stored with the review and its decision event, never as evidence.
func resolveReviewReferencesWithNotes(review marshal.Review, h marshal.HandIn) ([]string, []string, error) {
	if len(review.EvidenceRefs) == 0 {
		return nil, nil, errors.New("independent review has no evidence references")
	}
	var refs, notes []string
	for _, ref := range review.EvidenceRefs {
		if ref == "diff" && h.Diff == "" && len(h.FilesTouched) == 0 && h.Unchanged() && slices.Contains(review.EvidenceRefs, "result:"+h.ResultCommit) {
			notes = append(notes, "dropped unresolved review reference diff: unchanged hand-in has no diff")
			continue
		}
		resolved := ref == "result:"+h.ResultCommit && h.ResultCommit != "" || ref == "diff" && h.Diff != ""
		if path, ok := strings.CutPrefix(ref, "file:"); ok {
			if !slices.Contains(h.FilesTouched, path) {
				if path == "" {
					return nil, nil, fmt.Errorf("unresolved independent review evidence: %q", ref)
				}
				notes = append(notes, fmt.Sprintf("dropped unresolved review reference %q: file is not a hand-in artifact", ref))
				continue
			}
			resolved = true
		}
		if strings.HasPrefix(ref, "check:") {
			for _, check := range h.CheckResults {
				if check.ResultCommit == h.ResultCommit && normalizeCheckReference(strings.TrimPrefix(ref, "check:")) == normalizeCheckReference(check.Command) {
					ref = "check:" + check.Command
					resolved = true
					break
				}
			}
			if !resolved {
				notes = append(notes, fmt.Sprintf("dropped unresolved review reference %q: check is not bound to the hand-in commit", ref))
				continue
			}
		}
		if !resolved {
			return nil, nil, fmt.Errorf("unresolved independent review evidence: %q", ref)
		}
		refs = append(refs, ref)
	}
	if len(refs) == 0 {
		return nil, nil, errors.New("independent review cites no artifact of the hand-in")
	}
	return refs, notes, nil
}

// Decode JSON Unicode escapes without interpreting shell backslashes, then
// HTML entities. This changes matching only; evidence retains the stored
// command and must still belong to the exact hand-in commit.
var checkUnicodeEscape = regexp.MustCompile(`\\u[0-9a-fA-F]{4}`)

func normalizeCheckReference(command string) string {
	command = checkUnicodeEscape.ReplaceAllStringFunc(command, func(escaped string) string {
		decoded, err := strconv.Unquote(`"` + escaped + `"`)
		if err != nil {
			return escaped
		}
		return decoded
	})
	return html.UnescapeString(command)
}

func (s *MarshalService) captureIndependentVerification(ctx context.Context, runID string, run marshal.Run, head string, session verification.Session) error {
	if err := s.validateVerifierRuntimeProof(ctx, run, head, session); err != nil {
		return err
	}
	expectedInput := verifierInputDigest(run, head, session)
	record, err := s.IndependentVerify(ctx, run, head, session)
	var refused *finalCheckRefusedError
	settled := errors.As(err, &refused)
	if session.RuntimeProof == nil {
		expectedInput = verifierInputDigest(run, head, session)
	} else if verifierInputDigest(run, head, session) != expectedInput {
		err = errors.Join(err, errors.New("runtime verifier proof changed during review"))
		settled = false
	}
	proofErr := s.validateVerifierRuntimeProof(ctx, run, head, session)
	err = errors.Join(err, proofErr)
	if record.Commit != head || record.Reviewer == "" || record.Provider == "" || record.InputDigest == "" || record.InputDigest != expectedInput || record.Verdict != "pass" {
		err = errors.Join(err, errors.New("independent verifier evidence is incomplete or refused"))
	}
	data := map[string]any{"verifier": record}
	var workers []string
	for _, task := range run.Tasks {
		workers = append(workers, task.Worker)
	}
	data["worker_providers"] = workers
	freshErr := s.checkVerifierFreshSession(record, workers, workerSessions(session.RuntimeProof), data)
	err = errors.Join(err, freshErr)
	if settled {
		refused.settled = proofErr == nil && freshErr == nil && record.Commit == head &&
			record.Reviewer != "" && record.Provider != "" && record.InputDigest != "" && record.InputDigest == expectedInput
	}
	if session.RuntimeProof != nil {
		data["runtime_proof"] = session.RuntimeProof
	}
	if err != nil {
		err = maskProviderError(err)
		data["verification_error"] = err.Error()
	}
	if storeErr := s.record(context.WithoutCancel(ctx), runID, "", events.EventTypeMarshalVerifierRecorded, data); storeErr != nil {
		return errors.Join(err, storeErr)
	}
	return err
}

// Every verification stop must survive reload with its cause and recovery action.
func (s *MarshalService) pauseUnavailableVerifier(ctx context.Context, runID string, run marshal.Run, revision int64, cause error) error {
	cause = maskProviderError(cause)
	if cause == nil {
		return nil
	}
	var stopped *LimitAskError
	if errors.As(cause, &stopped) {
		return stopped // the owner's question takes the place of a pause
	}
	if cause.Error() == "verification refused" {
		return cause
	}
	pause := marshal.Pause{Reason: cause.Error(), Resolutions: []string{"inspect the verification error, repair the check output/source or re-review the current goal and plan after a runtime upgrade, then continue to rerun verification"}, ResumeState: marshal.Verifying, Code: marshal.CodeVerificationStopped, Action: marshal.PauseResume}
	data := map[string]any{"reason": cause.Error(), "role": "independent-verifier"}
	var exhausted *checkerExhaustedError
	if failed := s.checkFailuresFor(run); !errors.As(cause, &exhausted) && len(failed) > 0 && (errors.Is(cause, errIndependentVerifierUnavailable) || cause.Error() == "independent verifier is unavailable") {
		exhausted = &checkerExhaustedError{failed: failed, cause: cause}
	}
	if exhausted != nil || errors.As(cause, &exhausted) {
		pause.Reason, pause.Detail, pause.Resolutions = exhaustedCheckerPause(exhausted)
		if standaloneManualRun(run) {
			// Closing a Manual run delivers it: pauseMarshal says so.
			pause.Resolutions = pause.Resolutions[:1]
		}
		data["summary"] = pause.Reason
	} else if errors.Is(cause, errIndependentVerifierUnavailable) || cause.Error() == "independent verifier is unavailable" || cause.Error() == "verifier is unavailable" {
		// The person must make an independent checker available; the
		// exclusions stay in the detail and the recorded event.
		pause.Reason, pause.Detail = "The final check has no checker: each installed AI tool is limited or cannot take this role.", cause.Error()
		pause.Resolutions = []string{independentCheckerResolution()}
		data["summary"] = pause.Reason
	} else if reason, next, code, ok := s.verificationVerdictStop(ctx, cause); ok {
		pause.Reason, pause.Resolutions, pause.Detail, pause.Code = reason, []string{next}, cause.Error(), code
		var verdict *architectureNotAcceptedError
		if errors.As(cause, &verdict) {
			verdict.bindPause(&pause)
		}
		data["summary"] = pause.Reason
	} else if reason, next, ok := plainContextVerificationStop(cause); ok {
		// A bare refusal code reads as a plain sentence; the code stays in
		// the detail and the recorded event.
		pause.Reason, pause.Resolutions, pause.Detail = reason, []string{next}, cause.Error()
		data["summary"] = pause.Reason
	}
	if modelChoicePause(&pause, cause) {
		data["summary"] = pause.Reason
	}
	ctx = context.WithoutCancel(ctx)
	pauseMarshal(&run, pause)
	data["resolutions"] = run.Pause.Resolutions
	if err := s.save(ctx, runID, run, revision); err != nil {
		return errors.Join(cause, err)
	}
	return errors.Join(cause, s.record(ctx, runID, "", events.EventTypeMarshalEscalated, data))
}

// independentCheckerResolution says what makes a final checker available.
func independentCheckerResolution() string {
	return "Enable and sign in to a qualified AI tool allowed by final-provider, or wait until its limit passes. Then press Enter to retry."
}

// checkVerifierFreshSession refuses a final check that did not run in a
// session of its own. A verifier of any provider must not report a worker's
// session or the Marshal's own conversation. Every verifier is
// accepted only with proof that it started clean: the runtime started its
// session fresh, and the provider reported a new session id. data records
// the sessions compared and whether the worker-provider fallback was used.
func (s *MarshalService) checkVerifierFreshSession(record marshal.VerifierEvidence, workers, sessions []string, data map[string]any) error {
	data["verifier_fresh_session"] = record.FreshSession
	if len(sessions) > 0 {
		data["worker_sessions"] = sessions
	}
	var err error
	if record.SessionID != "" && slices.Contains(sessions, record.SessionID) {
		err = errors.New("independent verifier reused a worker's session")
	}
	if model, ok := s.Model.(interface{ MarshalConversationID() string }); ok && record.SessionID != "" && record.SessionID == model.MarshalConversationID() {
		err = errors.Join(err, errors.New("independent verifier reused the Marshal's session"))
	}
	if sameProviderAsWorker(record.Provider, workers...) {
		data["verifier_same_provider_fallback"] = true
		data["verifier_fallback_reason"] = "no provider that did none of the run's tasks could do the final check; " + record.Provider + " checked it in a fresh session"
	}
	if !record.FreshSession || record.SessionID == "" {
		err = errors.Join(err, errors.New("independent verifier did not run in a fresh session of its own"))
	}

	return err
}

// Required review pauses until an independent session can review the hand-in.
// Optional Manual review leaves it available to merge. Cancellation leaves
// the hand-in pending in either mode.
func (s *MarshalService) pauseUnavailableCrossReviewer(ctx context.Context, runID string, run marshal.Run, revision int64, cause error) error {
	cause = maskProviderError(cause)
	if marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual || ctx.Err() != nil || errors.Is(cause, context.Canceled) {
		return cause
	}
	ctx = context.WithoutCancel(ctx)
	task := firstMarshalTask(run, marshal.HandedIn)
	reason := "No reviewer could start the independent cross-review. " + crossReviewRule
	if task != "" {
		reason = "No reviewer could start the independent cross-review of task " + task + ". " + crossReviewRule
	}
	pause := marshal.Pause{Reason: reason, Detail: boundedRedacted("review: "+cause.Error(), runNoticeDetailLimit), TaskID: task, Resolutions: crossReviewResolutions(run, cause), ResumeState: run.State, Code: marshal.CodeReviewFailed, Action: marshal.PauseResume}
	if s.limitWaitPause(run, &pause, cause) {
		// The runtime resumes the review itself, so nothing is escalated.
		pauseMarshal(&run, pause)
		return errors.Join(marshalPauseError(run), s.save(ctx, runID, run, revision))
	}
	if modelChoicePause(&pause, cause) {
		reason = pause.Reason
	}
	pauseMarshal(&run, pause)
	if err := s.save(ctx, runID, run, revision); err != nil {
		return errors.Join(cause, err)
	}
	return errors.Join(cause, s.record(ctx, runID, "", events.EventTypeMarshalEscalated, map[string]any{"reason": RedactApprovalText(cause.Error()), "summary": reason, "role": "independent-cross-reviewer"}))
}

// crossReviewRule is the review rule Marshal enforces, in the words every
// owner- and planner-facing text uses: independence is a fresh session, not a
// different provider (internal/marshal/cross_review.go).
const crossReviewRule = "The rule is a fresh session that shares nothing with the worker; the worker's own provider may review, another provider is only preferred."

// crossReviewResolutions says, in plain words, what the owner can do when no
// reviewer could take a hand-in: wait for the provider, enable another one,
// or lower the guarantee for this run through the setting that requires it.
func crossReviewResolutions(run marshal.Run, cause error) []string {
	var off []string
	installed := installedMarshalProviders()
	for _, p := range MarshalProviders() {
		if slices.Contains(installed, p) && !run.Settings.ProviderEnabled(p) {
			off = append(off, p)
		}
	}
	wait := "Wait for the AI tool that could not review to be usable again (its limit frees or it is signed in again), then press y to retry the review."
	if cause != nil {
		if reason := providerLimitReason([]byte(cause.Error())); reason != "" {
			wait = "Wait until the provider's limit frees (" + reason + "), then press y to retry the review."
		}
	}
	enable := "Or sign in to or enable another AI tool for reviews (for example /marshal settings codex-enabled on), then press y."
	if len(off) > 0 {
		cmds := make([]string, len(off))
		for i, p := range off {
			cmds[i] = ProviderDisplayName(p) + " (/marshal settings " + p + "-enabled on)"
		}
		enable = "Or enable an installed AI tool that is turned off: " + strings.Join(cmds, ", ") + ", then press y."
	}
	return []string{
		wait,
		enable,
		"Or lower the guarantee for this run only: the review requirement is the setting cross-review. Run /marshal settings cross-review off and approve the change when asked; the task is then merged without an independent review.",
	}
}
