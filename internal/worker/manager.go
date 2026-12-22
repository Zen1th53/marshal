package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/sandbox"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

type Manager struct {
	timeout     time.Duration
	grace       time.Duration
	outputLimit int
}

func New(timeout, grace time.Duration, outputLimit int) *Manager {
	return &Manager{timeout: timeout, grace: grace, outputLimit: outputLimit}
}

func (m *Manager) Run(ctx context.Context, command adapter.Command) (adapter.ProcessResult, error) {
	if command.Path == "" || m.outputLimit <= 0 {
		return adapter.ProcessResult{}, fmt.Errorf("invalid worker command or output limit")
	}
	runCtx := ctx
	cancel := func() {}
	if m.timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, m.timeout)
	}
	defer cancel()

	cmd := exec.Command(command.Path, command.Args...)
	cmd.Dir = command.Dir
	if command.Env != nil {
		cmd.Env = command.Env
	}
	if len(command.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(command.Stdin)
	}
	if command.Supervised {
		if err := workerlaunch.PrepareSupervised(cmd); err != nil {
			return adapter.ProcessResult{}, err
		}
	} else {
		cleanup, err := workerlaunch.Prepare(cmd)
		if err != nil {
			return adapter.ProcessResult{}, err
		}
		defer cleanup()
	}
	live := newLivenessTracker(command.Liveness)
	stall := newWorkerStallWatch(command)
	stdout := &limitedBuffer{limit: m.outputLimit, observe: func(p []byte) {
		stall.output(p)
		live.observe(p, true)
		if command.OutputObserver != nil {
			command.OutputObserver("stdout", p)
		}
	}}
	stderr := &limitedBuffer{limit: m.outputLimit, keepTail: true, observe: func(p []byte) {
		stall.output(p)
		live.observe(p, false)
		if command.OutputObserver != nil {
			command.OutputObserver("stderr", p)
		}
	}}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	releaseProcess, closeProcessGate, err := wrapWorkerProcess(runCtx, cmd)
	if err != nil {
		return adapter.ProcessResult{}, err
	}
	// This also closes the worker's lifeline, so it must stay open until the
	// process has been waited for.
	defer closeProcessGate()

	closeTerminal, err := workerterminal.Attach(runCtx, cmd)
	if err != nil {
		return adapter.ProcessResult{}, err
	}
	defer closeTerminal()
	result := adapter.ProcessResult{StartedAt: time.Now().UTC(), Isolation: model.IsolationCapability{
		Level: model.IsolationProcessOnly, Available: true, Process: true,
		Reason: "task-scoped process without strong filesystem or network isolation",
	}}
	observerCtx, stopObserver := context.WithCancel(runCtx)
	defer stopObserver()
	var observe func() error
	if command.Supervised {
		var err error
		observe, err = sandbox.AttachSupervisor(observerCtx, cmd, command.SupervisorSocket, command.Refusal)
		if err != nil {
			return adapter.ProcessResult{}, err
		}
	}
	sleepAtStart := HostSleepTime()
	if err := processgroup.Start(cmd); err != nil {
		if observe != nil {
			stopObserver()
			_ = observe()
		}
		return adapter.ProcessResult{}, fmt.Errorf("start worker process: %w", err)
	}
	live.started()
	if err := workerterminal.Started(runCtx, cmd); err != nil {
		_ = processgroup.Stop(cmd)
		_ = cmd.Wait()
		if observe != nil {
			stopObserver()
			_ = observe()
		}
		return adapter.ProcessResult{}, err
	}
	if err := releaseProcess(); err != nil {
		_ = processgroup.Stop(cmd)
		_ = cmd.Wait()
		if observe != nil {
			stopObserver()
			_ = observe()
		}
		return adapter.ProcessResult{}, err
	}
	observerDone := make(chan error, 1)
	if observe != nil {
		go func() {
			err := observe()
			if err != nil && observerCtx.Err() == nil {
				_ = processgroup.Stop(cmd)
			}
			observerDone <- err
		}()
	}
	wait := make(chan error, 1)
	go func() {
		wait <- cmd.Wait()
	}()

	var ticker *time.Ticker
	var heartbeat <-chan time.Time
	if command.Heartbeat != nil && command.HeartbeatInterval > 0 {
		ticker = time.NewTicker(command.HeartbeatInterval)
		defer ticker.Stop()
		heartbeat = ticker.C
	}

	var liveTick <-chan time.Time
	if live != nil {
		t := time.NewTicker(live.tick)
		defer t.Stop()
		liveTick = t.C
	}
	var stallTick <-chan time.Time
	if stall != nil {
		t := time.NewTicker(stall.interval)
		defer t.Stop()
		stallTick = t.C
	}

	var waitErr error
	finished := false
	stopAndWait := func() {
		_ = processgroup.Stop(cmd)
		timer := time.NewTimer(m.grace)
		select {
		case waitErr = <-wait:
			timer.Stop()
		case <-timer.C:
			forceStop(cmd)
			waitErr = <-wait
		}
		finished = true
	}
	for !finished {
		select {
		case waitErr = <-wait:
			finished = true
		case <-heartbeat:
			command.Heartbeat()
		case <-liveTick:
			switch live.check(time.Now()) {
			case liveStopDone:
				result.StoppedAfterDone = true
				stopAndWait()
			case liveStopIdle:
				result.IdleTimedOut = true
				stopAndWait()
			}
		case <-stallTick:
			if stall.stalled(time.Now()) {
				result.Stalled = true
				result.StallReason = fmt.Sprintf("worker stalled: no output or worktree change for %s", stall.window)
				stopAndWait()
			}
		case <-runCtx.Done():
			result.TimedOut = errors.Is(runCtx.Err(), context.DeadlineExceeded)
			result.Cancelled = !result.TimedOut
			_ = processgroup.Stop(cmd)
			timer := time.NewTimer(m.grace)
			select {
			case waitErr = <-wait:
				if !timer.Stop() {
					<-timer.C
				}
			case <-timer.C:
				// The grace period elapsed without the supervisor exiting.
				// Force it so Wait returns rather than leaking an orphaned
				// subreaper and its descendants.
				forceStop(cmd)
				waitErr = <-wait
			}
			finished = true
		}
	}
	stopObserver()
	if observe != nil {
		if err := <-observerDone; err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			return adapter.ProcessResult{}, err
		}
	}
	result.DoneSeen = live.done()
	result.EndedAt = time.Now().UTC()
	result.Stdout = stdout.Bytes()
	result.Stderr = stderr.Bytes()
	result.OutputTruncated = stdout.Truncated() || stderr.Truncated()
	result.ExitCode = exitCode(cmd, waitErr)
	if runCtx.Err() == nil && !result.Stalled && !result.StoppedAfterDone && !result.IdleTimedOut && cmd.ProcessState != nil {
		result.Interruption = ProcessInterruption(cmd.ProcessState, sleepAtStart)
	}
	if runtime.GOOS == "darwin" && errors.Is(waitErr, exec.ErrWaitDelay) {
		// The worker finished, and a tool it left in another session still
		// holds its output. On Linux the supervisor ends such tools first, so
		// output held open there has no known cause and is refused below.
		waitErr = nil
	}
	if waitErr != nil {
		var exitError *exec.ExitError
		if errors.Is(waitErr, exec.ErrWaitDelay) {
			return adapter.ProcessResult{}, outputHeldOpenError{waitErr}
		}
		if !errors.As(waitErr, &exitError) {
			return adapter.ProcessResult{}, fmt.Errorf("wait for worker process: %w", waitErr)
		}
	}
	if result.Stalled {
		return result, errors.New(result.StallReason)
	}
	return result, nil
}

// forceStop ends a worker whose supervisor did not finish in time. Killing the
// supervisor alone would leave the worker's tools running.
func forceStop(cmd *exec.Cmd) {
	supervisor, err := processgroup.Identify(cmd)
	// The command still accepts a signal after its identity was read, so the
	// identity is its own and not that of a reused PID.
	if err == nil && supervisor.PID > 0 && cmd.Process.Signal(syscall.Signal(0)) == nil {
		if _, err := processgroup.StopOwned(supervisor, processgroup.StopOptions{Grace: time.Second}); err == nil {
			return
		}
	}
	_ = processgroup.Kill(cmd)
}

// outputHeldOpenError reports a worker that ended while its output was still
// held open, so what it reported may be incomplete and is not used.
type outputHeldOpenError struct{ cause error }

func (outputHeldOpenError) Error() string {
	return "the worker ended, but its output stayed open afterwards, so its result could not be read in full and is not used; build the task again"
}

func (e outputHeldOpenError) Unwrap() error { return e.cause }

func exitCode(cmd *exec.Cmd, waitErr error) int {
	if cmd.ProcessState == nil {
		return -1
	}
	code := cmd.ProcessState.ExitCode()
	if code >= 0 {
		return code
	}
	if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	if waitErr != nil {
		return 1
	}
	return 0
}

type limitedBuffer struct {
	mu        sync.Mutex
	data      []byte
	limit     int
	truncated bool
	keepTail  bool
	observe   func([]byte)
}

func (b *limitedBuffer) Write(value []byte) (int, error) {
	if b.observe != nil {
		b.observe(value)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.keepTail && b.limit > 0 && len(b.data)+len(value) > b.limit {
		joined := append(b.data, value...)
		head := b.limit / 2
		b.data = append(append([]byte(nil), joined[:head]...), joined[len(joined)-(b.limit-head):]...)
		b.truncated = true
		return len(value), nil
	}
	remaining := b.limit - len(b.data)
	if remaining > 0 {
		count := len(value)
		if count > remaining {
			count = remaining
		}
		b.data = append(b.data, value[:count]...)
	}
	if len(value) > remaining {
		b.truncated = true
	}
	return len(value), nil
}

func (b *limitedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.data...)
}

func (b *limitedBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}
