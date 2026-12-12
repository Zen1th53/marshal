//go:build !governed

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/capability"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/policy"
	"github.com/Zen1th53/marshal/internal/risk"
	"path/filepath"
	"strings"
	"time"
)

func (r *Runtime) executeProcess05Antigravity(ctx context.Context, task execution.TaskExecution, pkg execution.ConstraintPackage, worktree string) (finalResult execution.TaskResult, finalErr error) {
	if r == nil || r.store == nil {
		return execution.TaskResult{TaskID: task.TaskID}, fmt.Errorf("%w: runtime is unavailable", model.ErrUnavailable)
	}
	if err := execution.VerifyConstraintPackage(pkg); err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	if task.AssignedModel == "" {
		return execution.TaskResult{TaskID: task.TaskID}, fmt.Errorf("%w: governed AGY requires an explicit approved model", model.ErrInvalid)
	}
	for _, file := range task.TargetFiles {
		rel := file
		if filepath.IsAbs(file) {
			rel, _ = filepath.Rel(worktree, file)
		}
		rel = filepath.Clean(rel)
		if rel == ".agents" || strings.HasPrefix(rel, ".agents"+string(filepath.Separator)) {
			return execution.TaskResult{TaskID: task.TaskID}, fmt.Errorf("%w: governed AGY cannot edit its protected .agents configuration directory", model.ErrUnavailable)
		}
	}
	if task.CanonicalTaskID == "" {
		return execution.TaskResult{TaskID: task.TaskID}, fmt.Errorf("%w: Process 05 Antigravity task %q has no canonical Runtime task binding", model.ErrConflict, task.TaskID)
	}
	if task.NativeTurn != nil {
		return execution.TaskResult{TaskID: task.TaskID, NativeTurn: task.NativeTurn}, fmt.Errorf("%w: governed Antigravity execution cannot continue a native turn; inspect recovery before retrying", model.ErrUnavailable)
	}
	var settle func() error
	var admissionErr error
	ctx, settle, admissionErr = r.superviseTask(ctx, task.CanonicalTaskID)
	if admissionErr != nil {
		return execution.TaskResult{TaskID: task.TaskID}, admissionErr
	}
	defer func() {
		if err := settle(); err != nil && finalErr == nil {
			finalErr = err
		}
	}()
	// The engine took the task's lease before this call; keep it while the
	// worker is prepared, then from the worker process's heartbeats.
	ctx, workerLease := r.holdWorkerLease(ctx, task)
	defer func() { finalErr = workerLease.outcome(finalErr) }()
	canonicalTask, err := r.store.GetTask(ctx, task.CanonicalTaskID)
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, fmt.Errorf("get canonical Process 05 task: %w", err)
	}
	agentID, err := r.process05AntigravityAgent(ctx, task)
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	if _, err := r.AssessTool(ctx, risk.AssessmentRequest{
		ID:         process05RiskAssessmentID("agy", canonicalTask.ID, task),
		Descriptor: risk.ToolDescriptor{Tool: "marshal-process05", Action: "shell.execute", Resource: worktree, Factors: risk.Factors{ExternalWrite: true, ScopeBreadth: 1}},
	}); err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	if err := r.authorizeRuntime(ctx, agentID, canonicalTask.ID, "agy", policy.Action("shell.execute"), policy.Resource(worktree)); err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	modelName := task.AssignedModel

	egressRunID, err := model.NewID("RUN-EGRESS-")
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	if err := r.preflightRequiredProcess05Context(ctx, task, agentID, "agy", modelName, pkg); err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	ctx, transportPause, err := r.reviewProviderTransport(ctx, task, pkg, canonicalTask, agentID, "agy", modelName, worktree)
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	if transportPause != nil {
		return *transportPause, nil
	}
	proxySocket, closeEgress, err := r.startProviderEgress(ctx, egressRunID, task.RunID, "agy", modelName, canonicalTask, agentID, task.RunID, model.RoleDeveloper)
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	defer closeEgress()
	provider, grantID, err := r.resolveAdapter(withProcess05OutsideReadHints(ctx, task, pkg), "agy", canonicalTask, worktree, agentID, proxySocket != "", modelName, proxySocket)
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	if grantID != "" && r.capabilityBroker != nil {
		defer func() {
			_ = r.capabilityBroker.Revoke(context.Background(), capability.RevokeRequest{GrantID: grantID, Actor: capability.SubjectID("runtime")})
		}()
	}
	probe, err := provider.Probe(ctx)
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, r.workerProviderError(ctx, err)
	}
	trustedHeader, err := r.providerConstraintPrompt(ctx, task, pkg, worktree)
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	request := adapter.Request{
		TaskID:            canonicalTask.ID,
		Title:             pkg.TaskDescription,
		Worktree:          worktree,
		Model:             modelName,
		ModelEffort:       process05WorkerModelEffort(ctx, task, modelName),
		AllowedOperations: []string{"filesystem.read", "filesystem.write", "shell.execute"},
		EvidenceRequired:  append([]string(nil), pkg.VerificationObligations...),
		TrustedContext:    trustedHeader,
	}
	// The prepared adapter retains the isolation and capability runner for
	// every provider invocation, including probes and task execution.
	started := time.Now().UTC()
	workerCtx, closeKnowledge, err := r.workerMCPContext(ctx, canonicalTask.ID, agentID, "agy", &task)
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	defer closeKnowledge()
	providerCtx, finishContext, err := r.prepareWatchedRequiredProcess05Request(workerCtx, task, agentID, "agy", modelName, &request, r.workerKnowledgeContext(workerCtx, agentID, canonicalTask.ID, task.BaseCommit))
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	defer finishContext()
	// Refresh a stale agy sign-in immediately before dispatch so a live worker
	// does not spend a whole attempt on an expiring token.
	r.refreshAgySigninBeforeDispatch(providerCtx)
	providerCtx, leaseDone := r.keepWorkerLeaseAlive(providerCtx, task, &request)
	result, runErr := provider.Run(providerCtx, request)
	runErr = withWorkerLeaseOutcome(runErr, leaseDone())
	// A worker that hits its provider's own quota or rate limit marks the
	// provider limited, so the next draft or review moves off it.
	// An expired agy sign-in notifies the owner without a quota cooldown.
	signinExpired, signinErr := false, error(nil)
	if runErr != nil || result.ExitCode != 0 {
		if signinExpired, signinErr = r.noteAgySigninExpiry(ctx, task, runErr, result); !signinExpired {
			r.noteAgyLimit(ctx, task.AssignedModel, cliOwnFailureText(runErr, max(result.ExitCode, 1), result.Stderr))
		}
	}
	if contextErr := finishContext(); contextErr != nil {
		return execution.TaskResult{TaskID: task.TaskID, ErrorMessage: "required project context changed; provider result quarantined"}, contextErr
	}
	stdout, stdoutErr := r.sanitizeProviderOutput(ctx, result.Stdout)
	stderr, stderrErr := r.sanitizeProviderOutput(ctx, result.Stderr)
	if stdoutErr != nil || stderrErr != nil {
		return execution.TaskResult{TaskID: task.TaskID, ErrorMessage: "provider output rejected by evidence sanitizer"}, fmt.Errorf("sanitize Antigravity Process 05 output: stdout=%v stderr=%v", stdoutErr, stderrErr)
	}
	if signinExpired {
		failure := workerFailureMessage(agySigninExpiryNotice, stderr, stdout)
		return execution.TaskResult{TaskID: task.TaskID, ErrorMessage: failure}, errors.Join(errAgySigninExpired, errors.New(failure), runErr, signinErr)
	}
	if runErr == nil {
		if cause := result.Interruption; cause != 0 {
			return execution.TaskResult{TaskID: task.TaskID}, cause
		}
	}
	if runErr != nil {
		failure := workerFailureMessage(runErr.Error(), stderr, stdout)
		return execution.TaskResult{TaskID: task.TaskID, ErrorMessage: failure}, fmt.Errorf("%w: %s", runErr, failure)
	}
	digest := sha256.Sum256(append(append([]byte(nil), stdout...), stderr...))
	evidenceID, err := model.NewID("EVID-P05-AGY-")
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	duration := result.EndedAt.Sub(result.StartedAt)
	if duration <= 0 {
		duration = time.Since(started)
	}
	success := result.Status == adapter.StatusSuccess && result.ExitCode == 0 && !result.TimedOut && !result.Cancelled && !result.OutputTruncated
	return execution.TaskResult{
		TaskID:  task.TaskID,
		Success: success,
		EvidenceList: []execution.ExecutionEvidence{{
			ProviderObservation: process05ProviderObservation(task, result, nil, "adapter_process"),
			EvidenceID:          evidenceID, TaskID: task.TaskID, ToolName: "agy", Cwd: worktree,
			ExitCode: result.ExitCode, StdoutSummary: string(stdout), StderrSummary: string(stderr),
			OutputDigest: "sha256:" + hex.EncodeToString(digest[:]), BinaryVersion: probe.Version,
			Status: execution.EvidenceValid, DurationMs: duration.Milliseconds(), RelevantFiles: task.TargetFiles, CreatedAt: time.Now().UTC(),
		}},
		Duration:     duration,
		ErrorMessage: workerFailureMessage(antigravityFailureMessage(success, result, stdout, stderr), stderr, stdout),
	}, nil
}

// antigravityFailureMessage names why a governed agy turn failed. The
// provider's own quota or rate-limit line is kept, so the Marshal lifecycle
// fails the task over (with the provider's reset) instead of retrying a
// provider that refuses every call until then.
func antigravityFailureMessage(success bool, result adapter.Result, stdout, stderr []byte) string {
	if success {
		return ""
	}
	if result.Cancelled {
		return "Antigravity execution cancelled"
	}
	if result.TimedOut {
		return "Antigravity execution timed out"
	}
	if result.OutputTruncated {
		return "Antigravity output was truncated"
	}
	if limit := providerLimitReason([]byte(result.FinalText), stdout, stderr); limit != "" {
		return "Antigravity provider limit: " + limit
	}
	return "Antigravity execution did not complete successfully"
}

func (r *Runtime) process05AntigravityAgent(ctx context.Context, task execution.TaskExecution) (string, error) {
	return r.resolveProcess05Worker(ctx, task, "agy", "Antigravity", func(p string) bool { return normalizeProvider(p) == "agy" }, true)
}

// noteAgyLimit keeps a limited agy model out of use until its reset. agy's
// quota is per model, so the provider itself cools down only when it has no
// other verified model left.
func (r *Runtime) noteAgyLimit(ctx context.Context, modelName, text string) {
	reason := providerLimitReason([]byte(text))
	if reason == "" {
		return
	}
	now := time.Now()
	window, parsed := parseCooldownFound(text, now)
	if !parsed {
		window = providerLimitWindow
	}
	markModelLimited("agy", modelName, reason, now.Add(window))
	if other, usable := flexibleWorkerModel(ctx, r.store, "agy", "", now); usable && other != modelName {
		return
	}
	r.noteProviderLimit("agy", text)
}
