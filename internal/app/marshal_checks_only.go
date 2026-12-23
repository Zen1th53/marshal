package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/verification"
)

// checksOnlyDelivery reports whether the run's approved review policy opts
// out of the final independent model check or per-task cross-review. Only that
// approved snapshot selects it: an unavailable verifier never does, and the
// governed edition resolves every weakened policy back to the shipped defaults.
func checksOnlyDelivery(run marshal.Run) bool {
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return false
	}
	policy := run.EffectiveReviewPolicy()
	// A stored finalModel never opts out: EffectiveReviewPolicy reads it as required.
	return policy.CrossReview == marshal.CrossReviewOff
}

func checksOnlyDigest(v any) string {
	data, _ := json.Marshal(v)
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// checksOnlyOmittedRoles lists the review roles the approved policy left out.
func checksOnlyOmittedRoles(run marshal.Run) []string {
	policy := run.EffectiveReviewPolicy()
	roles := []string{"independent-verifier"}
	if policy.CrossReview == marshal.CrossReviewOff {
		roles = append(roles, "cross-review")
	}
	return roles
}

// validateChecksOnlyMandatoryReviews verifies that every merged task has its
// required accepting review record (and independent cross-review and
// architecture review verdicts where required by policy or contract) before
// checks-only delivery can proceed.
func (s *MarshalService) validateChecksOnlyMandatoryReviews(ctx context.Context, runID string, run marshal.Run) ([]string, error) {
	policy := run.EffectiveReviewPolicy()
	crossRequired := policy.CrossReview != marshal.CrossReviewOff
	mandatoryArch := s.hasMandatoryArchitectureObligation(ctx, run)
	defersArch := s.defersArchitecture(ctx, run)
	var archEvidence []string
	for _, t := range run.Tasks {
		if marshal.TaskDropped(run, t) {
			continue
		}
		// The owner can deliver the original refused head. The failed
		// repair never merged. Its checks still run below.
		if t.PlanTaskID == run.FinalFixTask && run.FinalFixStopped() && ownerExceptionForHead(run, run.FinalFixHead) {
			continue
		}
		if t.State != marshal.Merged {
			return nil, fmt.Errorf("marshal: task %s is not merged", t.PlanTaskID)
		}
		attempt := 1 + t.EvidenceAttemptBase + taskReturns(t)
		stored, err := s.Store.GetMarshalReview(ctx, runID, t.PlanTaskID, attempt)
		if err != nil {
			return nil, fmt.Errorf("marshal: mandatory review missing for task %s: %w", t.PlanTaskID, err)
		}
		review := stored.Value
		if review.Verdict != marshal.VerdictAccept {
			return nil, fmt.Errorf("marshal: mandatory review did not accept task %s (%s)", t.PlanTaskID, review.Verdict)
		}
		if crossRequired {
			if review.Independent == nil {
				return nil, fmt.Errorf("marshal: mandatory independent review missing for task %s", t.PlanTaskID)
			}
			if review.Independent.Verdict != marshal.VerdictAccept {
				return nil, fmt.Errorf("marshal: mandatory independent review disagreed for task %s (%s)", t.PlanTaskID, review.Independent.Verdict)
			}
			if review.Independent.Reviewer == "" || review.Independent.Reviewer == t.Worker || len(review.Independent.EvidenceRefs) == 0 {
				return nil, fmt.Errorf("marshal: mandatory independent review incomplete for task %s", t.PlanTaskID)
			}
		}
		_, taskArch := s.taskArchitecture(ctx, t)
		if !defersArch && (taskArch || mandatoryArch) {
			if review.ArchitectureVerdict != "conforms" || len(review.ArchitectureMismatches) > 0 {
				return nil, fmt.Errorf("marshal: mandatory architecture review missing or disagreed for task %s", t.PlanTaskID)
			}
			if crossRequired && (review.Independent.ArchitectureVerdict != "conforms" || len(review.Independent.ArchitectureMismatches) > 0) {
				return nil, fmt.Errorf("marshal: mandatory independent architecture review missing or disagreed for task %s", t.PlanTaskID)
			}
			archEvidence = append(archEvidence, "task:"+t.PlanTaskID+":architecture:conforms")
		}
	}
	return archEvidence, nil
}

// runChecksOnlyReceipt reruns every approved check, in approved order, on
// the integration worktree at head and seals what the runtime observed. A
// check that fails or changes the checkout is recorded as not passing, so the
// receipt blocks delivery. One that cannot run is recorded with its reason and
// blocks delivery only where NotRunCheckBlocks.
func (s *MarshalService) runChecksOnlyReceipt(ctx context.Context, runID string, run marshal.Run, head, authority string) (receiptOut verification.ChecksOnlyReceipt, retErr error) {
	ctx, cancel := s.verificationScope(ctx, run)
	defer cancel()
	defer func() {
		if errors.Is(context.Cause(ctx), errRepositoryVerificationTimeout) {
			receiptOut, retErr = verification.ChecksOnlyReceipt{}, errRepositoryVerificationTimeout
		}
	}()
	named, _ := goalWorkerChoice(run.GoalBinding)
	if _, err := s.verifyGoalWorkerEffort(ctx, runID, run, named); err != nil {
		return verification.ChecksOnlyReceipt{}, err
	}
	archEvidence, err := s.validateChecksOnlyMandatoryReviews(ctx, runID, run)
	if err != nil {
		return verification.ChecksOnlyReceipt{}, err
	}
	dir := filepath.Join(s.Worktrees, integrationTaskID(runID, run))
	tree, err := gitMarshal(ctx, dir, "rev-parse", head+"^{tree}")
	if err != nil {
		return verification.ChecksOnlyReceipt{}, err
	}
	// The same pre-run admission the full path takes: a clean checkout at the
	// exact head and, for governed work, its retained honeypot admissions.
	governed := false
	for _, t := range run.Tasks {
		if t.Mode == marshal.Governed {
			governed = true
		}
	}
	if _, err := s.beginMarshalRuntimeProof(ctx, dir, run, head, tree, governed); err != nil {
		return verification.ChecksOnlyReceipt{}, err
	}
	type approvedCheck struct {
		ID, Task, Command string
		Criteria          []string
	}
	var approved []approvedCheck
	var observations []verification.ChecksOnlyObservation
	for _, t := range run.Tasks {
		if marshal.TaskDropped(run, t) {
			continue
		}
		for i, c := range t.Checks {
			id := fmt.Sprintf("%s#%d", t.PlanTaskID, i)
			approved = append(approved, approvedCheck{ID: id, Task: t.PlanTaskID, Command: c.Command, Criteria: c.Criteria})
			observation := verification.ChecksOnlyObservation{ID: id, Task: t.PlanTaskID, Command: c.Command, Status: verification.StatusUnknown, ExitCode: -1}
			var runner driver.CheckRunner
			if t.Mode == marshal.Governed {
				if s.GovernedCheck == nil {
					observations = append(observations, observation)
					continue
				}
				task := t
				runner = func(ctx context.Context, dir, command string) marshal.CommandRecord {
					return s.GovernedCheck(ctx, runID, task.PlanTaskID, task.Worker, dir, command)
				}
			}
			record, checkErr := runIntegrationCheckObserved(s.timeChecks(ctx, "integration"), dir, head, c.Command, runner)
			if errors.Is(checkErr, projectcontext.ErrChanged) {
				return verification.ChecksOnlyReceipt{}, checkErr
			}
			observation.ExitCode = record.ExitCode
			sum := sha256.Sum256([]byte(record.Output))
			observation.OutputDigest = "sha256:" + hex.EncodeToString(sum[:])
			switch {
			case checkErr == nil && record.ExitCode == 0:
				observation.Status = integratedCheckStatus(record)
			case errors.Is(checkErr, errCheckDidNotRun):
				observation.Status, observation.Reason = verification.StatusCouldNotRun, checkNotRunLine(record)
			case record.ExitCode != 0:
				observation.Status = verification.StatusFail
			default:
				observation.Status = verification.StatusBlocked
			}
			observations = append(observations, observation)
		}
	}
	if len(approved) == 0 {
		return verification.ChecksOnlyReceipt{}, errors.New("marshal: no approved checks to verify the integrated result")
	}
	if after, err := gitMarshal(ctx, dir, "rev-parse", "HEAD"); err != nil || after != head {
		return verification.ChecksOnlyReceipt{}, errors.New("the integration branch moved during verification")
	}
	id, err := model.NewID("CHECKS-ONLY-")
	if err != nil {
		return verification.ChecksOnlyReceipt{}, err
	}
	actor := ""
	if run.ValidCloseAuthorization() {
		actor = run.CloseAuthorization.User
	}
	receipt := verification.ChecksOnlyReceipt{
		ID: id, ProjectID: s.ProjectID, RunID: runID, GoalID: run.GoalBinding,
		PlanID: run.PlanID, PlanVersion: run.PlanVersion, ArtifactRevision: run.ArtifactRevision,
		PlanDigest: run.ApprovalScopeDigest, PolicyDigest: checksOnlyDigest(run.EffectiveReviewPolicy()),
		TargetRef: run.TargetRef, TargetBefore: run.BaseCommit, Head: head, Tree: tree,
		ChecksDigest: checksOnlyDigest(approved), Observations: observations,
		Actor: actor, Authority: authority,
		ArchitectureEvidence: archEvidence,
		OmittedRoles:         checksOnlyOmittedRoles(run), CreatedAt: s.clock(),
	}
	receipt.Digest = receipt.ComputeDigest()
	return receipt, nil
}

// checksOnlyReceiptCurrent reports whether a retained receipt still binds the
// run's current approval, revisions and policy.
func checksOnlyReceiptCurrent(run marshal.Run, receipt verification.ChecksOnlyReceipt) bool {
	return receipt.PlanID == run.PlanID && receipt.PlanVersion == run.PlanVersion && receipt.ArtifactRevision == run.ArtifactRevision &&
		receipt.PlanDigest == run.ApprovalScopeDigest && receipt.PolicyDigest == checksOnlyDigest(run.EffectiveReviewPolicy()) &&
		receipt.TargetBefore == run.BaseCommit && receipt.TargetRef == run.TargetRef && (checksOnlyDelivery(run) || ownerExceptionForHead(run, receipt.Head)) && receipt.DeliveryEligible()
}

// checksOnlySession presents a receipt's observations the way a failed
// verification pause reads them. It is never stored as a session.
func checksOnlySession(receipt verification.ChecksOnlyReceipt) verification.Session {
	var session verification.Session
	for _, o := range receipt.Observations {
		session.Claims = append(session.Claims, verification.Claim{ID: o.ID, CriterionID: o.ID, SemanticScope: []string{o.Command}, EvidenceIDs: []string{o.ID}})
		reason := ""
		if o.Status == verification.StatusCouldNotRun {
			reason = "the check was not run: " + o.Reason
		}
		session.Evidence = append(session.Evidence, verification.Evidence{ID: o.ID, ClaimID: o.ID, Status: o.Status, Command: []string{o.Command}, Reason: reason})
	}
	return session
}

// verifyChecksOnly is VerifyMerged for a run that opted out of the final
// independent model check: the approved checks rerun on the exact integrated
// head with the mandatory source admission, and a pass leaves the run
// verifying with its receipt. No verifier, session or attestation is used.
func (s *MarshalService) verifyChecksOnly(ctx context.Context, runID string, run marshal.Run, rev int64, charge marshal.Charge) (verification.Decision, error) {
	head, err := gitMarshal(ctx, filepath.Join(s.Worktrees, integrationTaskID(runID, run)), "rev-parse", "HEAD")
	if err != nil {
		return verification.Blocked, err
	}
	s.codeEvidenceVerify(ctx, runID, run, head)
	if err := s.settleFinishedExecution(ctx, run); err != nil {
		return verification.Blocked, err
	}
	if s.requiredIntegrationSource != nil {
		if err := s.requiredIntegrationSource(ctx, runID, run, head); err != nil {
			return verification.Blocked, err
		}
	}
	receipt, err := s.runChecksOnlyReceipt(ctx, runID, run, head, "verification")
	if err != nil {
		if errors.Is(err, errRepositoryVerificationTimeout) {
			return verification.Blocked, s.pauseVerificationFailure(ctx, runID, err)
		}
		return verification.Blocked, err
	}
	result := verification.ChecksOnlyPassed
	if !receipt.DeliveryEligible() {
		result = verification.VerificationFailed
	} else if receipt.HasSkippedChecks() {
		result = verification.ChecksOnlySkipped
	}
	if err := s.Charge(ctx, runID, "", "verification", charge); err != nil {
		return result, err
	}
	setFinalChecks(&run, receipt.HasSkippedChecks(), receiptChecksNotRun(receipt))
	if result != verification.VerificationFailed {
		run.ChecksOnly = &receipt
		if run.Compatibility != nil {
			run.Compatibility.Disposition = "reviewed-current-runtime"
		}
	} else {
		run.ChecksOnly = nil
		pause := refusedIntegration(run, head, checksOnlySession(receipt), result)
		pauseMarshal(&run, pause)
	}
	return result, s.save(ctx, runID, run, rev)
}

// These helpers retain their checks-only names for existing callers, but also
// bind full-proof closes (empty delivery kind and receipt fields).
// recordChecksOnlyCloseFence persists the operation-keyed proof-of-passage
// record before the Git target mutation without advancing the marshal run
// revision. Recovery requires this exact record to complete an interrupted
// close once Git moved to the recorded commit.
func (s *MarshalService) recordChecksOnlyCloseFence(ctx context.Context, runID string, op *marshal.LifecycleOperation) error {
	if s == nil || s.Store == nil || runID == "" || op == nil || op.ID == "" || op.Kind != "close" || !op.Authorized || (op.DeliveryKind != "" && (op.DeliveryKind != verification.DeliveredChecksOnly || op.ReceiptID == "" || op.ReceiptDigest == "")) || op.Target == "" || op.Before == "" || op.After == "" {
		return errors.New("close fence record requires an authorized close operation")
	}
	checkpoint, _ := op.Event.Data["checkpoint"].(string)
	event := events.Event{
		ID:             "marshal-close-fence-" + op.ID,
		Type:           events.EventTypeMarshalCloseFencePassed,
		Subject:        s.ProjectID,
		RunID:          runID,
		At:             s.clock(),
		IdempotencyKey: "marshal-close-fence:" + s.ProjectID + ":" + runID + ":" + op.ID,
		Data: map[string]any{
			"operation_id":               op.ID,
			"delivery_kind":              op.DeliveryKind,
			"checks_only_receipt_id":     op.ReceiptID,
			"checks_only_receipt_digest": op.ReceiptDigest,
			"target":                     op.Target,
			"before":                     op.Before,
			"after":                      op.After,
			"checkpoint":                 checkpoint,
		},
	}
	_, err := s.Store.AppendMarshalDecision(ctx, event)
	return err
}

// ensureChecksOnlyCloseFence writes the durable proof-of-passage record if the
// close fence has not already persisted it for this exact operation.
func (s *MarshalService) ensureChecksOnlyCloseFence(ctx context.Context, runID string, op *marshal.LifecycleOperation) error {
	ok, err := s.hasChecksOnlyCloseFence(ctx, runID, op)
	if err != nil {
		return err
	}
	if ok {
		return nil
	}
	return s.recordChecksOnlyCloseFence(ctx, runID, op)
}

// hasChecksOnlyCloseFence reports whether a durable proof-of-passage record
// exists for op and has not been retired by a prior unapplied, abandoned or
// completed outcome for the same operation ID.
func (s *MarshalService) hasChecksOnlyCloseFence(ctx context.Context, runID string, op *marshal.LifecycleOperation) (bool, error) {
	if s == nil || s.Store == nil || runID == "" || op == nil || op.ID == "" {
		return false, nil
	}
	decisions, err := s.Store.MarshalDecisions(ctx, runID)
	if err != nil {
		return false, err
	}
	checkpoint, _ := op.Event.Data["checkpoint"].(string)
	matched := false
	for _, e := range decisions {
		if e.Data["unapplied_operation_id"] == op.ID {
			return false, nil
		}
		if (e.Type == events.EventTypeMarshalEscalated || e.Type == events.EventTypeMarshalRunClosed) && e.Data["operation_id"] == op.ID {
			return false, nil
		}
		if e.Type != events.EventTypeMarshalCloseFencePassed {
			continue
		}
		if e.Data["operation_id"] == op.ID &&
			e.Data["delivery_kind"] == op.DeliveryKind &&
			e.Data["checks_only_receipt_id"] == op.ReceiptID &&
			e.Data["checks_only_receipt_digest"] == op.ReceiptDigest &&
			e.Data["target"] == op.Target &&
			e.Data["before"] == op.Before &&
			e.Data["after"] == op.After &&
			e.Data["checkpoint"] == checkpoint {
			matched = true
		}
	}
	return matched, nil
}
