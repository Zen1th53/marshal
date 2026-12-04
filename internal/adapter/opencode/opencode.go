package opencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/opencodecli"
	"github.com/Zen1th53/marshal/internal/sessionmcp"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

type Client struct {
	binary          string
	runner          adapter.ProcessRunner
	model           string
	requiredVersion string
	mu              sync.RWMutex
	version         string
	sandboxed       bool
	// contract is what the installed CLI was observed to accept; nil until
	// Probe has run, in which case Run passes the 1.x argv unchanged.
	contract *opencodecli.Contract
}

func New(binary string, runner adapter.ProcessRunner) *Client {
	return &Client{binary: binary, runner: runner}
}

func NewWithModel(binary string, runner adapter.ProcessRunner, model string) *Client {
	return &Client{binary: binary, runner: runner, model: model}
}

// NewWithRequiredVersion binds an isolated CLI to its pinned offline libraries.
func NewWithRequiredVersion(binary string, runner adapter.ProcessRunner, model, version string) *Client {
	return &Client{binary: binary, runner: runner, model: model, requiredVersion: version}
}

func (c *Client) Probe(ctx context.Context) (adapter.Probe, error) {
	if c.binary == "" || c.runner == nil {
		return adapter.Probe{}, fmt.Errorf("%w: OpenCode binary and process runner are required", model.ErrInvalid)
	}
	// Lanes open in parallel; a short budget fails healthy probes under load.
	probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	versionRes, err := c.runner.Run(probeCtx, adapter.Command{
		Path: c.binary, Args: []string{"--version"},
	})
	if err != nil || versionRes.ExitCode != 0 {
		return adapter.Probe{}, &adapter.ProcessError{Cause: fmt.Errorf("%w: probe OpenCode version failed: %v", model.ErrUnavailable, err), Stderr: versionRes.Stderr}
	}
	raw := strings.TrimSpace(string(versionRes.Stdout))
	version := opencodecli.NormalizeVersion(raw)
	if version == "" {
		version = raw
	}
	capabilities := c.Capabilities()
	helpRes, helpErr := c.runner.Run(probeCtx, adapter.Command{Path: c.binary, Args: []string{"run", "--help"}})
	var contract opencodecli.Contract
	if helpErr == nil {
		contract = opencodecli.ParseRunHelp(string(helpRes.Stdout) + string(helpRes.Stderr))
	}
	contract.RawVersion, contract.Version = raw, opencodecli.NormalizeVersion(raw)
	if c.requiredVersion != "" && version != c.requiredVersion {
		// The pinned bootstrap names the version the offline libraries were
		// prepared for. A different CLI is accepted only when the flags and
		// JSON event stream this adapter uses were observed on the binary.
		if helpErr != nil {
			return adapter.Probe{}, fmt.Errorf("%w: OpenCode CLI %s differs from pinned offline bootstrap %s and its run --help could not be read: %v", model.ErrUnavailable, raw, c.requiredVersion, helpErr)
		}
		if err := contract.WorkerError(); err != nil {
			return adapter.Probe{}, fmt.Errorf("%w: OpenCode CLI %s differs from pinned offline bootstrap %s and does not match the adapter contract: %v", model.ErrUnavailable, raw, c.requiredVersion, err)
		}
		capabilities["pinned_bootstrap_version"] = c.requiredVersion
		capabilities["cli_contract"] = "verified " + version
	}
	if opencodecli.Major(contract.Version) >= 2 && !contract.Standalone {
		return adapter.Probe{}, fmt.Errorf("%w: OpenCode CLI %s requires run --standalone for a worker session", model.ErrUnavailable, raw)
	}
	c.mu.Lock()
	c.version, c.contract = version, nil
	c.sandboxed = versionRes.Isolation.Level == model.IsolationBwrap
	if helpErr == nil {
		c.contract = &contract
	}
	c.mu.Unlock()
	return adapter.Probe{
		Name: "opencode", Available: true, Version: version, Capabilities: capabilities,
	}, nil
}

func (c *Client) Run(ctx context.Context, request adapter.Request) (adapter.Result, error) {
	if c.runner == nil || c.binary == "" || request.TaskID == "" || request.Title == "" || request.Worktree == "" {
		return adapter.Result{}, fmt.Errorf("%w: incomplete OpenCode run request", model.ErrInvalid)
	}
	prompt, err := buildPrompt(request)
	if err != nil {
		return adapter.Result{}, err
	}

	modelOpt := request.Model
	if modelOpt == "" {
		modelOpt = c.model
	}
	if modelOpt == "" {
		modelOpt = strings.TrimSpace(os.Getenv("MARSHAL_OPENCODE_MODEL"))
	}

	args := []string{"run", "--format", "json"}
	if modelOpt != "" {
		args = append(args, "-m", modelOpt)
	}
	args = append(args, string(prompt))
	c.mu.RLock()
	contract, version, sandboxed := c.contract, c.version, c.sandboxed
	c.mu.RUnlock()
	if contract != nil {
		args = contract.RunArgs(args)
	}

	args, env, cleanup, err := sessionmcp.Configure(ctx, "opencode", args, workerenv.Host(os.Environ()))
	if err != nil {
		return adapter.Result{}, err
	}
	defer cleanup()
	if !sandboxed {
		var removeState func()
		env, removeState, err = opencodecli.WorkerEnvironment(ctx, env, args, modelOpt, c.runAuth)
		if err != nil {
			return adapter.Result{}, fmt.Errorf("prepare OpenCode worker state: %w", err)
		}
		defer removeState()
	}
	process, err := c.runner.Run(ctx, adapter.Command{
		Path:              c.binary,
		Args:              args,
		Env:               env,
		Dir:               request.Worktree,
		Heartbeat:         request.Heartbeat,
		HeartbeatInterval: request.HeartbeatInterval,
	})
	result := adapter.Result{
		Adapter: "opencode", AdapterVersion: version, ExitCode: process.ExitCode,
		Stdout: process.Stdout, Stderr: process.Stderr, StartedAt: process.StartedAt,
		EndedAt: process.EndedAt, TimedOut: process.TimedOut,
		Cancelled: process.Cancelled, OutputTruncated: process.OutputTruncated,
		Isolation: process.Isolation,
		Status:    adapter.StatusSuccess,
	}
	parseOpenCodeOutput(process.Stdout, &result)
	if err != nil {
		result.Status = adapter.StatusFailure
		return result, fmt.Errorf("run OpenCode process: %w", err)
	}
	if process.ExitCode != 0 || process.TimedOut || process.Cancelled {
		result.Status = adapter.StatusFailure
	} else if process.OutputTruncated && result.Status != adapter.StatusFailure {
		result.Status = adapter.StatusBlocked
	}
	return result, nil
}

func (c *Client) runAuth(ctx context.Context, dir string, args, env []string, stdin []byte) ([]byte, []byte, error) {
	// Keep credential I/O off the task terminal and its lifecycle record.
	ctx = workerterminal.WithHost(ctx, nil)
	ctx = workerterminal.WithLifecycle(ctx, nil)
	ctx = workerterminal.WithCompletion(ctx, nil)
	result, err := c.runner.Run(ctx, adapter.Command{Path: c.binary, Dir: dir, Args: args, Env: env, Stdin: stdin})
	if err == nil && (result.ExitCode != 0 || result.TimedOut || result.Cancelled || result.OutputTruncated) {
		err = fmt.Errorf("OpenCode auth command did not complete")
	}
	return result.Stdout, result.Stderr, err
}

func (c *Client) Status(context.Context, string) (adapter.Status, error) {
	return adapter.StatusBlocked, fmt.Errorf("%w: OpenCode status is runtime-managed", model.ErrUnavailable)
}

func (c *Client) Resume(context.Context, string, adapter.Request) (adapter.Result, error) {
	return adapter.Result{}, fmt.Errorf("%w: OpenCode resume is not exposed by Runtime", model.ErrUnavailable)
}

func (c *Client) Capabilities() map[string]string {
	return map[string]string{
		"run": "native", "sandbox": "native", "resume": "emulated",
		"status": "emulated", "evidence": "emulated",
	}
}

func (c *Client) CollectEvidence(result adapter.Result) map[string]any {
	return map[string]any{
		"adapter": result.Adapter, "adapter_version": result.AdapterVersion,
		"session_id": result.SessionID, "exit_code": result.ExitCode,
		"started_at": result.StartedAt, "ended_at": result.EndedAt,
		"timed_out": result.TimedOut, "output_truncated": result.OutputTruncated,
	}
}

func (c *Client) Shutdown(context.Context, string) error {
	return nil
}

// GovernedPrompt renders the exact data envelope used by this adapter. It
// performs no provider call and conveys no execution or approval authority.
func GovernedPrompt(request adapter.Request) ([]byte, error) { return buildPrompt(request) }

func buildPrompt(request adapter.Request) ([]byte, error) {
	envelope := struct {
		TaskID            string   `json:"task_id"`
		Title             string   `json:"title"`
		Worktree          string   `json:"worktree"`
		BaseCommit        string   `json:"base_commit"`
		HeadCommit        string   `json:"head_commit"`
		AllowedOperations []string `json:"allowed_operations"`
		EvidenceRequired  []string `json:"evidence_required"`
		TrustedContext    string   `json:"trusted_context,omitempty"`
		Rules             []string `json:"rules"`
	}{
		TaskID: request.TaskID, Title: request.Title, Worktree: request.Worktree,
		BaseCommit: request.BaseCommit, HeadCommit: request.HeadCommit,
		AllowedOperations: request.AllowedOperations,
		EvidenceRequired:  request.EvidenceRequired,
		TrustedContext:    request.TrustedContext,
		Rules: []string{
			"Work only inside the assigned worktree.",
			"Do not push, rewrite history, deploy, upload externally, or access secrets.",
			"Do not issue QA or AppSec approval.",
			"Prepare reviewable changes; the runtime creates the task commit.",
		},
	}
	payload, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode OpenCode task prompt: %w", err)
	}
	return append([]byte("Execute this MARSHAL task envelope:\n"), payload...), nil
}

func parseOpenCodeOutput(output []byte, result *adapter.Result) {
	scanner := bufio.NewScanner(bytes.NewReader(output))
	scanner.Buffer(make([]byte, 64<<10), 2<<20)
	var text strings.Builder
	for scanner.Scan() {
		line := scanner.Bytes()
		var event map[string]any
		if err := json.Unmarshal(line, &event); err != nil {
			continue
		}
		result.Events = append(result.Events, event)
		// The CLI can exit zero after emitting a provider/session error.
		// Preserve that observed failure independently of its process status.
		if opencodecli.IsErrorEvent(event) {
			result.Status = adapter.StatusFailure
		}
		if sessID, ok := event["session_id"].(string); ok && sessID != "" {
			result.SessionID = sessID
		}
		if sessID, ok := event["sessionID"].(string); ok && sessID != "" {
			result.SessionID = sessID
		}
		if event["type"] == "text" {
			if part, ok := event["part"].(map[string]any); ok {
				if value, ok := part["text"].(string); ok {
					text.WriteString(value)
				}
			}
		}
		if resText, ok := event["result"].(string); ok && resText != "" {
			result.FinalText = resText
		}
	}
	if text.Len() > 0 {
		result.FinalText = text.String()
	}
	if result.FinalText == "" && len(output) > 0 {
		result.FinalText = string(output)
	}
}
