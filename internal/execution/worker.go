package execution

import (
	"context"
	"fmt"
	"time"
)

// TaskResult holds the execution outcome from a worker harness.
type TaskResult struct {
	transportAdmission *providerTransportAdmission
	TaskID             string
	Success            bool
	NeedsApproval      bool
	ApprovalReq        *ApprovalRequest
	// NativeApprovalID is an existing canonical approval record created by a
	// typed provider bridge. Engine must adopt that exact record rather than
	// manufacture a second generic approval for the same native request.
	NativeApprovalID string
	NativeTurn       *NativeTurnBinding
	EvidenceList     []ExecutionEvidence
	Claims           []ExecutionClaim
	FilesModified    []string
	InputTokens      int64
	OutputTokens     int64
	Duration         time.Duration
	ErrorMessage     string
	ProviderLimit    *ProviderLimitFailure
}

// WorkerHarness defines the interface for task execution adapters.
type WorkerHarness interface {
	Name() string
	Execute(ctx context.Context, task TaskExecution, pkg ConstraintPackage, worktree string) (TaskResult, error)
}

// MockWorkerHandler is a function type for custom mock execution behavior.
type MockWorkerHandler func(ctx context.Context, task TaskExecution, pkg ConstraintPackage, worktree string) (TaskResult, error)

// MockHarness is a deterministic worker harness for testing and simulation.
type MockHarness struct {
	harnessName string
	handler     MockWorkerHandler
}

// NewMockHarness creates a new mock worker harness.
func NewMockHarness(name string, handler MockWorkerHandler) *MockHarness {
	if name == "" {
		name = "mock-harness"
	}
	return &MockHarness{
		harnessName: name,
		handler:     handler,
	}
}

func (m *MockHarness) Name() string {
	return m.harnessName
}

func (m *MockHarness) Execute(ctx context.Context, task TaskExecution, pkg ConstraintPackage, worktree string) (TaskResult, error) {
	// This synchronous backend has now entered execution; there is no provider preparation.
	AcknowledgeWorkerLaunch(ctx)
	if m.handler != nil {
		return m.handler(ctx, task, pkg, worktree)
	}

	// Default successful execution
	start := time.Now().UTC()
	evID := fmt.Sprintf("ev-%s-%d", task.TaskID, start.UnixNano())
	evidence := ExecutionEvidence{
		EvidenceID:    evID,
		TaskID:        task.TaskID,
		ToolName:      "mock_tool",
		ExitCode:      0,
		StdoutSummary: fmt.Sprintf("Completed task %s in mock harness", task.TaskID),
		Status:        EvidenceValid,
		DurationMs:    10,
		RelevantFiles: task.TargetFiles,
		CreatedAt:     start,
	}

	claim := ExecutionClaim{
		ClaimID:      fmt.Sprintf("claim-%s-%d", task.TaskID, start.UnixNano()),
		TaskID:       task.TaskID,
		AgentID:      task.AssignedRole,
		ClaimText:    fmt.Sprintf("Task %s completed successfully", task.TaskID),
		Status:       ClaimVerified,
		EvidenceRefs: []string{evID},
		CreatedAt:    start,
		UpdatedAt:    start,
	}

	return TaskResult{
		TaskID:        task.TaskID,
		Success:       true,
		EvidenceList:  []ExecutionEvidence{evidence},
		Claims:        []ExecutionClaim{claim},
		FilesModified: task.TargetFiles,
		InputTokens:   150,
		OutputTokens:  80,
		Duration:      10 * time.Millisecond,
	}, nil
}

// ClaudeNativeHarness adapts Anthropic Claude models under MARSHAL governance.
type ClaudeNativeHarness struct {
	modelName string
	executor  func(context.Context, TaskExecution, ConstraintPackage, string) (TaskResult, error)
}

func NewClaudeNativeHarness(modelName string) *ClaudeNativeHarness {
	// An empty model is the CLI's own default; no model name is fixed here.
	return &ClaudeNativeHarness{modelName: modelName}
}

// NewClaudeNativeHarnessWithExecutor binds Process 05 to a real Claude adapter
// owned by the application runtime, mirroring the Codex harness. The execution
// package deliberately knows nothing about CLI invocation or provider
// credentials, avoiding a second executor or an authority bypass.
func NewClaudeNativeHarnessWithExecutor(modelName string, executor func(context.Context, TaskExecution, ConstraintPackage, string) (TaskResult, error)) *ClaudeNativeHarness {
	harness := NewClaudeNativeHarness(modelName)
	harness.executor = executor
	return harness
}

func (c *ClaudeNativeHarness) Name() string {
	// Plan routing uses the public harness identifier "claude". Returning a
	// private implementation name here would let the engine fall back to its
	// mock harness, manufacturing a success instead of invoking the
	// runtime-owned adapter.
	return "claude"
}

func (c *ClaudeNativeHarness) Execute(ctx context.Context, task TaskExecution, pkg ConstraintPackage, worktree string) (TaskResult, error) {
	// Without a runtime-owned executor there is no Claude process to run.
	// Refuse rather than report a fabricated success: a harness that invents
	// evidence would let an unexecuted task pass Process 05 verification.
	if c == nil || c.executor == nil {
		return TaskResult{TaskID: task.TaskID, Success: false, ErrorMessage: "IMPLEMENTATION_GAP: Claude Process 05 executor is not bound to the runtime"}, fmt.Errorf("%w: Claude native harness has no canonical runtime executor", ErrRunBlocked)
	}
	return c.executor(ctx, task, pkg, worktree)
}

// CodexNativeHarness adapts OpenAI Codex models under MARSHAL governance.
type CodexNativeHarness struct {
	modelName string
	executor  func(context.Context, TaskExecution, ConstraintPackage, string) (TaskResult, error)
}

func NewCodexNativeHarness(modelName string) *CodexNativeHarness {
	// An empty model is the CLI's own default; no model name is fixed here.
	return &CodexNativeHarness{modelName: modelName}
}

// NewCodexNativeHarnessWithExecutor binds Process 05 to a real Codex adapter
// owned by the application runtime. The execution package deliberately knows
// nothing about CLI invocation or provider credentials, avoiding a second
// executor or an authority bypass.
func NewCodexNativeHarnessWithExecutor(modelName string, executor func(context.Context, TaskExecution, ConstraintPackage, string) (TaskResult, error)) *CodexNativeHarness {
	harness := NewCodexNativeHarness(modelName)
	harness.executor = executor
	return harness
}

func (c *CodexNativeHarness) Name() string {
	// Plan routing uses the public harness identifier "codex".  Returning a
	// private implementation name here made the engine silently fall back to
	// its mock harness, which could manufacture a success instead of invoking
	// the runtime-owned adapter.
	return "codex"
}

func (c *CodexNativeHarness) Execute(ctx context.Context, task TaskExecution, pkg ConstraintPackage, worktree string) (TaskResult, error) {
	if c == nil || c.executor == nil {
		return TaskResult{TaskID: task.TaskID, Success: false, ErrorMessage: "IMPLEMENTATION_GAP: Codex Process 05 executor is not bound to the runtime"}, fmt.Errorf("%w: Codex native harness has no canonical runtime executor", ErrRunBlocked)
	}
	return c.executor(ctx, task, pkg, worktree)
}

// OpenCodeNativeHarness adapts open-weights / local models under MARSHAL governance.
type OpenCodeNativeHarness struct {
	executor  func(context.Context, TaskExecution, ConstraintPackage, string) (TaskResult, error)
	modelName string
}

func NewOpenCodeNativeHarness(modelName string) *OpenCodeNativeHarness {
	// An empty model is the CLI's own default; no model name is fixed here.
	return &OpenCodeNativeHarness{modelName: modelName}
}

func NewOpenCodeNativeHarnessWithExecutor(modelName string, executor func(context.Context, TaskExecution, ConstraintPackage, string) (TaskResult, error)) *OpenCodeNativeHarness {
	h := NewOpenCodeNativeHarness(modelName)
	h.executor = executor
	return h
}

func (o *OpenCodeNativeHarness) Name() string {
	if rejectUnboundNative {
		return "opencode"
	}
	return "opencode-native"
}

func (o *OpenCodeNativeHarness) Execute(ctx context.Context, task TaskExecution, pkg ConstraintPackage, worktree string) (TaskResult, error) {
	if o != nil && o.executor != nil {
		return o.executor(ctx, task, pkg, worktree)
	}
	if rejectUnboundNative {
		return TaskResult{TaskID: task.TaskID}, fmt.Errorf("%w: OpenCode canonical runtime executor unavailable", ErrRunBlocked)
	}
	start := time.Now().UTC()
	evID := fmt.Sprintf("ev-open-%s-%d", task.TaskID, start.UnixNano())
	evidence := ExecutionEvidence{
		EvidenceID:    evID,
		TaskID:        task.TaskID,
		ToolName:      "opencode_runner",
		ExitCode:      0,
		StdoutSummary: fmt.Sprintf("OpenCode [%s] executed task %s", modelLabel(o.modelName), task.TaskID),
		Status:        EvidenceValid,
		DurationMs:    30,
		RelevantFiles: task.TargetFiles,
		CreatedAt:     start,
	}

	return TaskResult{
		TaskID:        task.TaskID,
		Success:       true,
		EvidenceList:  []ExecutionEvidence{evidence},
		FilesModified: task.TargetFiles,
		InputTokens:   160,
		OutputTokens:  75,
		Duration:      30 * time.Millisecond,
	}, nil
}

// AntigravityNativeHarness adapts Google Antigravity / Gemini models under MARSHAL governance.
type AntigravityNativeHarness struct {
	modelName string
	executor  func(context.Context, TaskExecution, ConstraintPackage, string) (TaskResult, error)
}

func NewAntigravityNativeHarness(modelName string) *AntigravityNativeHarness {
	// An empty model is the CLI's own default; no model name is fixed here.
	return &AntigravityNativeHarness{modelName: modelName}
}

func (a *AntigravityNativeHarness) Name() string {
	if rejectUnboundNative {
		return "agy"
	}
	return "antigravity-native"
}

func NewAntigravityNativeHarnessWithExecutor(modelName string, executor func(context.Context, TaskExecution, ConstraintPackage, string) (TaskResult, error)) *AntigravityNativeHarness {
	h := NewAntigravityNativeHarness(modelName)
	h.executor = executor
	return h
}

func (a *AntigravityNativeHarness) Execute(ctx context.Context, task TaskExecution, pkg ConstraintPackage, worktree string) (TaskResult, error) {
	if a != nil && a.executor != nil {
		return a.executor(ctx, task, pkg, worktree)
	}
	if rejectUnboundNative {
		return TaskResult{TaskID: task.TaskID}, fmt.Errorf("%w: Antigravity governed runtime executor unsupported", ErrRunBlocked)
	}
	start := time.Now().UTC()
	evID := fmt.Sprintf("ev-agy-%s-%d", task.TaskID, start.UnixNano())
	evidence := ExecutionEvidence{
		EvidenceID:    evID,
		TaskID:        task.TaskID,
		ToolName:      "antigravity_runner",
		ExitCode:      0,
		StdoutSummary: fmt.Sprintf("Antigravity [%s] executed task %s", modelLabel(a.modelName), task.TaskID),
		Status:        EvidenceValid,
		DurationMs:    35,
		RelevantFiles: task.TargetFiles,
		CreatedAt:     start,
	}

	return TaskResult{
		TaskID:        task.TaskID,
		Success:       true,
		EvidenceList:  []ExecutionEvidence{evidence},
		FilesModified: task.TargetFiles,
		InputTokens:   170,
		OutputTokens:  85,
		Duration:      35 * time.Millisecond,
	}, nil
}

// Runtime-owned native executors prepare policy, supervision and provider
// configuration before their shared adapter backend admits the launch.
func (*CodexNativeHarness) DefersWorkerLaunch() bool  { return true }
func (*ClaudeNativeHarness) DefersWorkerLaunch() bool { return true }

// A bound runtime executor prepares supervision and provider configuration
// (SQLite writes) before its adapter admits the launch, exactly as the Codex
// and Claude executors do; admitting here would hold the store's only
// connection across that preparation.
func (o *OpenCodeNativeHarness) DefersWorkerLaunch() bool    { return o != nil && o.executor != nil }
func (a *AntigravityNativeHarness) DefersWorkerLaunch() bool { return a != nil && a.executor != nil }

// modelLabel names a harness's model in a summary; empty is the CLI's own
// default model.
func modelLabel(name string) string {
	if name == "" {
		return "provider default"
	}
	return name
}
