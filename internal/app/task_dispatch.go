package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/opencodecli"
	"github.com/Zen1th53/marshal/internal/store"
)

// Legacy imported tasks may have no binding. A persisted binding must always
// match the canonical goal head, including its project and termination state.
func (r *Runtime) validateTaskGoalDispatch(ctx context.Context, taskID string) (store.TaskBinding, error) {
	binding, err := r.store.TaskExecutionBinding(ctx, taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return store.TaskBinding{}, nil
	}
	if err != nil {
		return binding, err
	}
	if binding.GoalID == "" {
		return binding, nil
	}
	return binding, r.ValidateGoalDispatch(ctx, r.ProjectIdentity(), binding.SessionID, binding.GoalID, binding.GoalRevision)
}

func (r *Runtime) beginTaskWorkerLaunch(ctx context.Context, taskID string) (func(), error) {
	binding, err := r.validateTaskGoalDispatch(ctx, taskID)
	if err != nil {
		return nil, err
	}
	// Process 05 owns the operation lock and the same goal barrier. Opening a
	// second SQLite transaction here would wait on our own single connection.
	if execution.HasWorkerLaunchAdmission(ctx) {
		return execution.BeginWorkerLaunch(ctx)
	}
	if binding.GoalID == "" {
		return func() {}, nil
	}
	return r.store.BeginGoalDispatch(ctx, binding.SessionID, binding.GoalID, binding.GoalRevision)
}

type providerTurnKey struct{}

// taskLaunchRunner sits inside policy/capability/sandbox preparation. A worker's
// first output or post-start heartbeat acknowledges actual process launch.
// On start failure or a backend without acknowledgements, return releases it.
type taskLaunchRunner struct {
	runtime *Runtime
	taskID  string
	base    adapter.ProcessRunner
}

func (r *taskLaunchRunner) Run(ctx context.Context, command adapter.Command) (adapter.ProcessResult, error) {
	// Credential transfer prepares the database before the task invocation.
	if active, _ := ctx.Value(providerTurnKey{}).(bool); !active || isOpenCodeAuthTransfer(command.Args) {
		return r.base.Run(ctx, command)
	}
	configureWorkerStall(ctx, &command)
	// A supervised governed launch holds its first provider worker here,
	// with the launch key registered in the held process. Only the worker
	// process beats; an adapter's own short commands before it, such as
	// model discovery, do not and are never held.
	if command.Heartbeat != nil {
		metered, exited := meterTaskWorker(ctx)
		defer exited()
		ctx = metered
		if held, entry, ok := driver.HoldGovernedWorker(ctx); ok {
			ctx = held
			env := command.Env
			if env == nil {
				env = os.Environ()
			}
			command.Env = append(slices.Clip(env), entry)
		}
	}
	release, err := r.runtime.beginTaskWorkerLaunch(ctx, r.taskID)
	if err != nil {
		return adapter.ProcessResult{}, err
	}
	var once sync.Once
	ack := func() { once.Do(release) }
	defer ack()
	var record *governedRecorder
	if command.Heartbeat != nil {
		record = r.runtime.recordGovernedWorker(ctx)
	}
	observer := command.OutputObserver
	command.OutputObserver = func(stream string, data []byte) {
		ack()
		record.write(stream, data)
		if observer != nil {
			observer(stream, data)
		}
	}
	heartbeat, interval := command.Heartbeat, command.HeartbeatInterval
	lastHeartbeat := time.Now()
	command.HeartbeatInterval = 50 * time.Millisecond
	command.Heartbeat = func() {
		ack()
		if heartbeat != nil && interval > 0 && time.Since(lastHeartbeat) >= interval {
			lastHeartbeat = time.Now()
			heartbeat()
		}
	}
	result, err := r.base.Run(ctx, command)
	record.end(knownExit(ctx, result, err))
	return result, err
}

// knownExit is the exit code of a worker process that ended by itself, or nil.
func knownExit(ctx context.Context, result adapter.ProcessResult, err error) *int {
	if ctx.Err() != nil || result.Cancelled || result.TimedOut || result.IdleTimedOut || result.Stalled || result.Interruption != 0 || err != nil && result.ExitCode == 0 {
		return nil
	}
	return &result.ExitCode
}

func isOpenCodeAuthTransfer(args []string) bool {
	return len(args) >= 3 && args[0] == "auth" && (args[1] == "export" || args[1] == "import") && args[2] == "--standalone"
}

type observedTaskProvider struct {
	adapter.Adapter
	runtime          *Runtime
	provider, taskID string
	runnerAdmission  bool
}

func (r *Runtime) observedTaskAdapter(inner adapter.Adapter, provider, taskID string, runnerAdmission bool) adapter.Adapter {
	// Discovery-only runtimes have no dispatch or observation authority.
	if r == nil || r.store == nil {
		return inner
	}
	return &observedTaskProvider{Adapter: inner, runtime: r, provider: provider, taskID: taskID, runnerAdmission: runnerAdmission}
}
func (p *observedTaskProvider) Run(ctx context.Context, request adapter.Request) (adapter.Result, error) {
	if !p.runnerAdmission {
		// This adapter runs without the task launch runner, so it starts no
		// held worker process: a supervised governed launch proceeds unheld.
		driver.LaunchWithoutHold(ctx)
		release, err := p.runtime.beginTaskWorkerLaunch(ctx, p.taskID)
		if err != nil {
			return adapter.Result{}, err
		}
		var once sync.Once
		ack := func() { once.Do(release) }
		defer ack()
		ctx = execution.WithWorkerLaunchAcknowledgement(ctx, ack)
	}
	started := time.Now()
	result, err := p.Adapter.Run(context.WithValue(ctx, providerTurnKey{}, true), request)
	defer p.runtime.workerQuotaFinished(p.provider)
	// Release before recording observations (which use the same SQLite store).
	execution.AcknowledgeWorkerLaunch(ctx)
	if err != nil || result.ExitCode != 0 || result.Status == adapter.StatusFailure {
		failure := openCodeFailure(result.Events)
		// Claude says it is signed out in the stream's own final error result
		// (stdout), never in assistant or tool text.
		claudeSignedOut := p.provider == "claude" && driver.ClaudeSignInResult(result.Stdout) != ""
		if claudeSignedOut || isProviderAuthFailure(cliOwnFailureText(err, max(result.ExitCode, 1), result.Stderr)) || (failure != nil && isProviderAuthFailure(failure.Message)) {
			p.runtime.NoteProviderAuthFailure(p.provider)
		}
	} else if result.Status == adapter.StatusSuccess {
		p.runtime.noteProviderSessionSucceeded(p.provider)
	}
	if p.provider == "opencode" && (err != nil || result.ExitCode != 0 || result.Status == adapter.StatusFailure) {
		p.noteOpenCodeLimit(result, err)
	}
	if p.provider == "codex" && refusedRootCommand(result.Events) {
		p.runtime.tellOwner(marshal.RootCommandRefusal)
	}
	if observationErr := p.runtime.observeProviderResult(p.provider, result, time.Since(started)); observationErr != nil {
		err = errors.Join(err, observationErr)
	}
	return result, err
}

func (p *observedTaskProvider) noteOpenCodeLimit(result adapter.Result, err error) {
	var streamErrors []*opencodecli.StreamError
	for _, event := range result.Events {
		if failure := opencodecli.ParseErrorEvent(event); failure != nil {
			if isProviderAuthFailure(failure.Message) {
				return
			}
			streamErrors = append(streamErrors, failure)
		}
	}
	if len(streamErrors) == 0 {
		p.runtime.noteProviderLimit(p.provider, fmt.Sprint(err)+"\n"+string(result.Stdout)+"\n"+string(result.Stderr))
		return
	}
	now := time.Now()
	for _, failure := range streamErrors {
		reason := providerLimitReason([]byte(failure.Message))
		if reason == "" {
			if !failure.RateLimit {
				continue
			}
			reason = extractLimitReason(failure.Message)
		}
		window := failure.RetryAfter
		if window == 0 {
			var parsed bool
			window, parsed = parseCooldownFound(failure.Message, now)
			if !parsed {
				window = providerLimitWindow
			}
		}
		providerHealth.Mark(p.provider, reason, now.Add(window))
	}
}

// refusedRootCommand reports a command as root that Codex names in its stream as
// declined.
func refusedRootCommand(events []map[string]any) bool {
	return slices.ContainsFunc(events, func(event map[string]any) bool {
		item, _ := event["item"].(map[string]any)
		command, _ := item["command"].(string)
		return event["type"] == "item.completed" && item["type"] == "command_execution" && item["status"] == "declined" && marshal.RunsAsRoot(command, nil)
	})
}
