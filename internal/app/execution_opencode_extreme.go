//go:build !governed

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/capability"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/policy"
	"github.com/Zen1th53/marshal/internal/risk"
)

func privateProcess05Harnesses(r *Runtime) []execution.WorkerHarness {
	return []execution.WorkerHarness{execution.NewAntigravityNativeHarnessWithExecutor("", func(ctx context.Context, task execution.TaskExecution, pkg execution.ConstraintPackage, worktree string) (execution.TaskResult, error) {
		return r.executeProcess05Antigravity(ctx, task, pkg, worktree)
	}), execution.NewOpenCodeNativeHarnessWithExecutor("", func(ctx context.Context, task execution.TaskExecution, pkg execution.ConstraintPackage, worktree string) (execution.TaskResult, error) {
		return r.executeProcess05OpenCode(ctx, task, pkg, worktree)
	})}
}

func (r *Runtime) executeProcess05OpenCode(ctx context.Context, task execution.TaskExecution, pkg execution.ConstraintPackage, worktree string) (finalResult execution.TaskResult, finalErr error) {
	if r == nil || r.store == nil {
		return execution.TaskResult{TaskID: task.TaskID}, fmt.Errorf("%w: runtime is unavailable", model.ErrUnavailable)
	}
	if err := execution.VerifyConstraintPackage(pkg); err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	if task.CanonicalTaskID == "" {
		return execution.TaskResult{TaskID: task.TaskID}, fmt.Errorf("%w: Process 05 OpenCode task %q has no canonical Runtime task binding", model.ErrConflict, task.TaskID)
	}
	if task.NativeTurn != nil {
		return execution.TaskResult{TaskID: task.TaskID, NativeTurn: task.NativeTurn}, fmt.Errorf("%w: governed OpenCode execution cannot continue a native turn; inspect recovery before retrying", model.ErrUnavailable)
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
	agentID, err := r.process05OpenCodeAgent(ctx, task)
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	if _, err := r.AssessTool(ctx, risk.AssessmentRequest{
		ID:         process05RiskAssessmentID("opencode", canonicalTask.ID, task),
		Descriptor: risk.ToolDescriptor{Tool: "marshal-process05", Action: "shell.execute", Resource: worktree, Factors: risk.Factors{ExternalWrite: true, ScopeBreadth: 1}},
	}); err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	if err := r.authorizeRuntime(ctx, agentID, canonicalTask.ID, "opencode", policy.Action("shell.execute"), policy.Resource(worktree)); err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	modelName := task.AssignedModel

	egressRunID, err := model.NewID("RUN-EGRESS-")
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	if err := r.preflightRequiredProcess05Context(ctx, task, agentID, "opencode", modelName, pkg); err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	ctx, transportPause, err := r.reviewProviderTransport(ctx, task, pkg, canonicalTask, agentID, "opencode", modelName, worktree)
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	if transportPause != nil {
		return *transportPause, nil
	}
	proxySocket, closeEgress, err := r.startProviderEgress(ctx, egressRunID, task.RunID, "opencode", modelName, canonicalTask, agentID, task.RunID, model.RoleDeveloper)
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	defer closeEgress()
	provider, grantID, err := r.resolveAdapter(withProcess05OutsideReadHints(ctx, task, pkg), "opencode", canonicalTask, worktree, agentID, proxySocket != "", modelName, proxySocket)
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
	workerCtx, closeKnowledge, err := r.workerMCPContext(ctx, canonicalTask.ID, agentID, "opencode", &task)
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	defer closeKnowledge()
	providerCtx, finishContext, err := r.prepareWatchedRequiredProcess05Request(workerCtx, task, agentID, "opencode", modelName, &request, r.workerKnowledgeContext(workerCtx, agentID, canonicalTask.ID, task.BaseCommit))
	if err != nil {
		return execution.TaskResult{TaskID: task.TaskID}, err
	}
	defer finishContext()
	providerCtx, leaseDone := r.keepWorkerLeaseAlive(providerCtx, task, &request)
	result, runErr := provider.Run(providerCtx, request)
	observedAt := time.Now().UTC()
	runErr = withWorkerLeaseOutcome(runErr, leaseDone())
	if contextErr := finishContext(); contextErr != nil {
		return execution.TaskResult{TaskID: task.TaskID, ErrorMessage: "required project context changed; provider result quarantined"}, contextErr
	}
	stdout, stdoutErr := r.sanitizeProviderOutput(ctx, result.Stdout)
	stderr, stderrErr := r.sanitizeProviderOutput(ctx, result.Stderr)
	if stdoutErr != nil || stderrErr != nil {
		return execution.TaskResult{TaskID: task.TaskID, ErrorMessage: "provider output rejected by evidence sanitizer"}, fmt.Errorf("sanitize OpenCode Process 05 output: stdout=%v stderr=%v", stdoutErr, stderrErr)
	}
	failureMessage := openCodeFailureSummary
	var providerLimit *execution.ProviderLimitFailure
	if !result.Cancelled && !result.TimedOut {
		if failure := openCodeFailure(result.Events); failure != nil {
			failureMessage = redactWorkerDiagnostic(failure.Error())
			if !isProviderAuthFailure(failure.Message) && (failure.RateLimit || lineNamesLimit(strings.ToLower(failure.Message))) {
				providerLimit = &execution.ProviderLimitFailure{}
				if failure.RetryAfter > 0 {
					providerLimit.ResetAt = observedAt.Add(failure.RetryAfter)
				}
			}
		} else {
			failureMessage = openCodeUnstructuredFailure(stderr, stdout, observedAt)
		}
	}
	if runErr == nil {
		if cause := result.Interruption; cause != 0 {
			return execution.TaskResult{TaskID: task.TaskID}, cause
		}
	}
	if runErr != nil {
		return execution.TaskResult{TaskID: task.TaskID, ErrorMessage: failureMessage, ProviderLimit: providerLimit}, fmt.Errorf("%w: %s", maskProviderError(runErr), failureMessage)
	}
	digest := sha256.Sum256(append(append([]byte(nil), stdout...), stderr...))
	evidenceID, err := model.NewID("EVID-P05-OPENCODE-")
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
			WorkerReply:         r.process05WorkerReply(ctx, result),
			EvidenceID:          evidenceID, TaskID: task.TaskID, ToolName: "opencode", Cwd: worktree,
			ExitCode: result.ExitCode, StdoutSummary: string(stdout), StderrSummary: string(stderr),
			OutputDigest: "sha256:" + hex.EncodeToString(digest[:]), BinaryVersion: probe.Version,
			Status: execution.EvidenceValid, DurationMs: duration.Milliseconds(), RelevantFiles: task.TargetFiles, CreatedAt: time.Now().UTC(),
		}},
		Duration: duration, ProviderLimit: providerLimit,
		ErrorMessage: func() string {
			if success {
				return ""
			}
			if result.Cancelled {
				return "OpenCode execution cancelled"
			}
			if result.TimedOut {
				return "OpenCode execution timed out"
			}
			if result.OutputTruncated {
				return "OpenCode output was truncated"
			}
			return failureMessage
		}(),
	}, nil
}

// Preserve failure classifications without copying provider output into the reason.
func openCodeUnstructuredFailure(stderr, stdout []byte, now time.Time) string {
	summary := openCodeFailureSummary
	output := string(stderr) + "\n" + string(stdout)
	if isProviderAuthFailure(output) {
		summary += "; authentication failed"
	} else if providerLimitReason(stderr, stdout) != "" {
		summary += "; provider limit: rate or usage limit exceeded"
		if delay, ok := parseCooldownFound(providerLimitText(output), now); ok {
			summary += fmt.Sprintf("; retry after %d seconds", delay.Round(time.Second)/time.Second)
		}
	}
	if marshalToolsFailureLine(stderr) != "" {
		summary += "; " + marshalToolsLostMarker
	} else if len(stderrErrorLines(stderr, 1)) > 0 {
		summary += "; errors reported on stderr"
	}
	return summary
}

func (r *Runtime) process05OpenCodeAgent(ctx context.Context, task execution.TaskExecution) (string, error) {
	return r.resolveProcess05Worker(ctx, task, "opencode", "OpenCode", func(p string) bool { return p == "opencode" }, false)
}
