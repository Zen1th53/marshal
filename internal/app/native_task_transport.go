package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

// NativeTaskOptions contains launch policy and evidence ports. These functions
// must be independent of any attached terminal view.
type NativeTaskOptions struct {
	Root, Session string
	Service       *MarshalService
	Relay         func(context.Context, string, string, string, bool) ([]string, error)
	Preflight     func(context.Context, string, string) error
	Configure     func(driver.Driver, func() NativeAgentRecord) driver.Driver
	Retain        func(string, string, string, NativeAgentRecord) error
	AuthFailure   func(string, string) bool
	// Windowless starts workers without a window. Everything else about the
	// worker is the same; Session and Relay are then not used.
	Windowless bool
}

type NativeTaskView struct {
	Record   NativeAgentRecord
	WindowID string
	Handle   *driver.Handle
	Driver   driver.Driver
}

type nativeTask struct {
	view        NativeTaskView
	options     NativeTaskOptions
	monitorDone chan struct{}
	launchDone  chan struct{}
	cleanupMu   sync.Mutex
	cleaned     bool
	resumable   bool
	cancel      context.CancelFunc
	// ended is how the worker ended, once it did (guarded by the transport).
	ended string
	// attemptMu orders the writes of the attempt record; nothing is written
	// after the final one.
	attemptMu    sync.Mutex
	attemptFinal bool
}

type NativeTaskDriver struct {
	transport *NativeTransport
	inner     driver.Driver
	options   NativeTaskOptions
	monitors  sync.Map
}

func (n *NativeTransport) TaskDriver(inner driver.Driver, options NativeTaskOptions) driver.Driver {
	return &NativeTaskDriver{transport: n, inner: inner, options: options}
}
func (t *NativeTaskDriver) Mode() marshal.WorkerMode { return t.inner.Mode() }
func nativeTaskID(req driver.Request) string {
	if req.RunID != "" {
		return "task-" + req.RunID + "-" + req.Task.PlanTaskID
	}
	return "task-" + req.Task.PlanTaskID
}

func (n *NativeTransport) Tasks() []NativeTaskView {
	n.mu.Lock()
	defer n.mu.Unlock()
	views := make([]NativeTaskView, 0, len(n.tasks))
	for _, task := range n.tasks {
		views = append(views, task.view)
	}
	return views
}
func (t *NativeTaskDriver) Launch(ctx context.Context, req driver.Request) (*driver.Handle, error) {
	launch, err := t.begin(ctx, req)
	if err != nil {
		return nil, err
	}
	h, err := launch.driver.Launch(launch.ctx, req)
	if err != nil {
		return nil, launch.fail(err)
	}
	launch.adopt(h)
	return h, nil
}

// HoldsLaunch reports whether this driver can hold its worker behind the
// launch receipt. A launch into a window is never held: the window opens with
// the process.
func (t *NativeTaskDriver) HoldsLaunch() bool {
	return t.options.Windowless && driver.HoldsLaunch(t.inner)
}

// LaunchHeld is Launch with the inner driver's startup barrier. The caller
// always ends it with Release or Abort.
func (t *NativeTaskDriver) LaunchHeld(ctx context.Context, req driver.Request, key string) (*driver.HeldStart, error) {
	if !t.HoldsLaunch() {
		return nil, fmt.Errorf("%w: this worker cannot be held before it starts", driver.ErrLaunchUnsupported)
	}
	launch, err := t.begin(ctx, req)
	if err != nil {
		return nil, err
	}
	inner, ok := launch.driver.(driver.SupervisedLauncher)
	if !ok {
		return nil, launch.fail(fmt.Errorf("%w: this worker cannot be held before it starts", driver.ErrLaunchUnsupported))
	}
	launch.held = true
	start, err := inner.LaunchHeld(launch.ctx, req, key)
	if err != nil {
		return nil, launch.fail(err)
	}
	if start.Unheld != nil {
		launch.adopt(start.Unheld)
		return start, nil
	}
	held := *start
	held.Release = func() (*driver.Handle, error) {
		h, err := start.Release()
		if err == nil && h != nil {
			launch.adopt(h)
		}
		return h, err // on an error the caller aborts
	}
	held.Abort = func() error {
		err := start.Abort()
		_ = launch.fail(nil)
		return err
	}
	return &held, nil
}

// nativeTaskLaunch is one launch between its admission and its worker. It ends
// with adopt or fail.
type nativeTaskLaunch struct {
	t        *NativeTaskDriver
	task     *nativeTask
	req      driver.Request
	driver   driver.Driver
	ctx      context.Context
	stopHost func() bool
	// resumed is a launch that continues an attempt recorded before.
	resumed bool
	// held is a launch behind the startup barrier: until it is released its
	// process exists but no worker has run.
	held bool
}

func (l *nativeTaskLaunch) end() {
	close(l.task.launchDone)
	l.t.transport.launches.Done()
}

// fail ends a launch that produced no worker.
func (l *nativeTaskLaunch) fail(err error) error {
	n, task := l.t.transport, l.task
	task.cancel()
	l.stopHost()
	n.mu.Lock()
	record := task.view.Record
	delete(n.tasks, record.ID)
	n.mu.Unlock()
	if record.Pane != "" {
		_ = tmux.KillPane(context.Background(), record.Pane)
	}
	if l.resumed || !l.held && record.Supervisor.PID != 0 {
		err = errors.Join(err, task.saveAttempt(n, "failed", true))
	} else {
		// No worker ran, so there is no attempt to remember.
		err = errors.Join(err, task.dropAttempt())
	}
	l.end()
	return err
}

// begin does everything a worker needs before it starts, with or without a
// window: sign-in check, reserved identity, cleared outcome, saved attempt,
// observers and the edition's driver settings.
func (t *NativeTaskDriver) begin(ctx context.Context, req driver.Request) (*nativeTaskLaunch, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.Task.ImportedResult == nil && t.options.Preflight != nil {
		binary := ""
		if d, ok := t.inner.(driver.Native); ok {
			binary = d.Binary
		}
		if err := t.options.Preflight(ctx, req.Task.Worker, binary); err != nil {
			return nil, err
		}
	}
	n, opts := t.transport, t.options
	id := nativeTaskID(req)
	attemptID, err := newWorkerAttemptID()
	if err != nil {
		return nil, err
	}
	// Reserve an identity before any process or terminal effects.
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil, os.ErrClosed
	}
	previous := n.tasks[id]
	if previous != nil && !previous.resumable {
		n.mu.Unlock()
		return nil, fmt.Errorf("%w: task transport %s already exists", model.ErrConflict, id)
	}
	n.launches.Add(1)
	launchCtx, cancel := context.WithCancel(ctx)
	stopHost := context.AfterFunc(n.ctx, cancel)
	task := &nativeTask{view: NativeTaskView{Record: NativeAgentRecord{Namespace: statepath.DirName, AttemptID: attemptID, StartedAt: time.Now().UTC(), ID: id, Role: "task", LaunchOrigin: NativeLaunchAutomated, TaskID: req.Task.PlanTaskID, Provider: req.Task.Worker, RunID: req.RunID, Label: "Task " + req.Task.PlanTaskID + " (" + req.Task.Worker + ")", Outcome: "working", Project: projectid.PathHash(opts.Root), Session: opts.Session}, Driver: t.inner}, options: opts, monitorDone: make(chan struct{}), launchDone: make(chan struct{}), cancel: cancel}
	launch := &nativeTaskLaunch{t: t, task: task, req: req, driver: t.inner, stopHost: stopHost}
	if previous != nil {
		// Only an explicit continuation after Wait may reuse a retained pane.
		// It is the same attempt, so it keeps its attempt record too.
		previous.cancel()
		task.view.Record.Pane = previous.view.Record.Pane
		task.view.Record.Window = previous.view.Record.Window
		task.view.Record.PanePID = previous.view.Record.PanePID
		task.view.WindowID = previous.view.WindowID
		if previous.view.Record.AttemptID != "" {
			launch.resumed = true
			task.view.Record.AttemptID, task.view.Record.StartedAt = previous.view.Record.AttemptID, previous.view.Record.StartedAt
		}
	}
	n.tasks[id] = task
	n.mu.Unlock()
	if err := ResetNativeAgentOutcome(opts.Root, id); err != nil {
		return nil, launch.fail(err)
	}
	if err := task.saveAttempt(n, "", false); err != nil {
		return nil, launch.fail(err)
	}
	snapshot := func() NativeAgentRecord { n.mu.Lock(); defer n.mu.Unlock(); return task.view.Record }
	persist := func() error {
		if err := task.saveAttempt(n, "", false); err != nil {
			return err
		}
		if opts.Windowless {
			return nil
		}
		return SaveNativeAgentRecord(opts.Root, opts.Session, snapshot())
	}
	if !opts.Windowless {
		launchCtx = workerterminal.WithHost(launchCtx, t.windowHost(task, req, snapshot))
	}
	launchCtx = workerterminal.WithLifecycle(launchCtx, func(ref processgroup.Reference) error {
		n.mu.Lock()
		task.view.Record.Supervisor = ref
		n.mu.Unlock()
		return persist()
	})
	launchCtx = workerterminal.WithCompletion(launchCtx, NativeAgentCompletion(opts.Root, id))
	launchCtx = workerterminal.WithIdentity(launchCtx, func(identity workerterminal.Identity) error {
		n.mu.Lock()
		task.view.Record.ExecutionRunID, task.view.Record.CanonicalTaskID = identity.ExecutionRunID, identity.CanonicalTaskID
		n.mu.Unlock()
		return persist()
	})
	launch.ctx = withWorkerAttemptID(launchCtx, task.view.Record.AttemptID)
	if opts.Configure != nil {
		launch.driver = opts.Configure(t.inner, snapshot)
	}
	return launch, nil
}

// windowHost shows the worker of task in its window.
func (t *NativeTaskDriver) windowHost(task *nativeTask, req driver.Request, snapshot func() NativeAgentRecord) workerterminal.Host {
	n, opts, id := t.transport, t.options, nativeTaskID(req)
	return func(ctx context.Context, socket string) error {
		var argv []string
		var err error
		if opts.Relay != nil {
			argv, err = opts.Relay(ctx, socket, opts.Root, id, t.Mode() == marshal.Governed)
			if err != nil {
				return err
			}
		}
		record := snapshot()
		if record.Pane != "" {
			if err := tmux.RespawnPaneIn(ctx, record.Pane, req.Worktree, argv); err == nil {
				return tmux.SetPaneReadOnly(ctx, record.Pane, true)
			}
		}
		name := tmux.TaskWindowName(strings.TrimPrefix(id, "task-"), opts.Root)
		pane, err := HostNativeWindow(ctx, opts.Session, name, req.Worktree, socket, NativeLaunchAutomated, argv)
		if err != nil {
			return err
		}
		n.mu.Lock()
		task.view.Record.Pane, task.view.Record.Window = pane, name
		n.mu.Unlock()
		panes, err := tmux.ListPanes(ctx, opts.Session)
		if err != nil {
			return err
		}
		n.mu.Lock()
		for _, p := range panes {
			if p.PaneID == pane {
				task.view.Record.PanePID = p.PID
				task.view.WindowID = p.WindowID
				break
			}
		}
		n.mu.Unlock()
		if err := tmux.SetWindowOption(ctx, pane, "remain-on-exit", "on"); err != nil {
			return err
		}
		return tmux.SetPaneReadOnly(ctx, pane, true)
	}
}

// adopt ends the launch with its running worker and watches it until it ends.
func (l *nativeTaskLaunch) adopt(h *driver.Handle) {
	t, task, req := l.t, l.task, l.req
	n, opts := t.transport, task.options
	n.mu.Lock()
	task.view.Handle = h
	n.mu.Unlock()
	t.monitors.Store(h, task)
	// A governed run registers its own attempt, with the heartbeats of its
	// worker process. A native worker is a child of this process, and its open
	// handle is the proof that it has not ended.
	beat, untrack := func() {}, func() {}
	if t.Mode() != marshal.Governed {
		var tracked context.Context
		tracked, untrack = n.runtime.trackWorker(l.ctx, req.RunID, req.Task.PlanTaskID, req.Task.Worker)
		beat = func() { noteWorkerBeat(tracked) }
		beat()
	}
	// end records how the worker ended, for the live view and its record.
	end := func(state, ended string) {
		n.mu.Lock()
		if state != "" {
			task.view.Record.Outcome = state
		}
		task.ended = ended
		n.mu.Unlock()
		_ = task.saveAttempt(n, ended, false)
	}
	go func() {
		defer close(task.monitorDone)
		defer l.stopHost()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		lastBeat := time.Now()
		for {
			select {
			case <-n.ctx.Done():
				if _, _, done := h.Outcome(); done {
					untrack()
					end(l.ended(h))
					return
				}
				// The host is closing and stops this worker.
				end("", "stopped")
				go func() { <-h.Done(); untrack() }()
				return
			case <-h.Done():
				untrack()
				end(l.ended(h))
				return
			case <-ticker.C:
				if time.Since(lastBeat) >= workerBeatInterval {
					beat()
					lastBeat = time.Now()
				}
				n.mu.Lock()
				record := task.view.Record
				n.mu.Unlock()
				before := record.Outcome
				waiting := n.nativeTaskWaiting(task, record)
				n.mu.Lock()
				if waiting {
					task.view.Record.Outcome = "waiting"
				} else if task.view.Record.Outcome == "waiting" {
					task.view.Record.Outcome = "working"
				}
				changed := task.view.Record.Outcome != before
				n.mu.Unlock()
				if changed {
					_ = task.saveAttempt(n, "", false)
				}
				if record.Pane == "" || opts.AuthFailure == nil {
					continue
				}
				text, err := tmux.CaptureVisiblePane(n.ctx, record.Pane)
				if err == nil && opts.AuthFailure(record.Provider, text) {
					n.mu.Lock()
					task.view.Record.Outcome = "unavailable"
					n.mu.Unlock()
				}
			}
		}
	}()
	l.end()
}

// ended names how the finished worker of h ended: for the live view, and for
// its attempt record, which also tells a stopped worker from a failed one.
func (l *nativeTaskLaunch) ended(h *driver.Handle) (state, recorded string) {
	n, req, opts := l.t.transport, l.req, l.task.options
	n.mu.Lock()
	record := l.task.view.Record
	n.mu.Unlock()
	observed, cause, _ := h.Outcome()
	state = "exited"
	if cause != nil || observed.ExitCode != 0 {
		state = "failed"
	}
	executionID, taskID, _, waiting := MarshalApprovalWaitBinding(cause)
	if waiting && record.RunID == req.RunID && record.TaskID == req.Task.PlanTaskID && taskID == record.TaskID && record.ExecutionRunID != "" && executionID == record.ExecutionRunID {
		return "waiting", "waiting"
	}
	if state == "failed" && l.ctx.Err() != nil {
		return state, "stopped"
	}
	// Without a window there is no screen to read: the CLI's own failed launch
	// says that its provider is signed out. The text is never stored.
	if state == "failed" && record.Pane == "" && opts.AuthFailure != nil && opts.AuthFailure(record.Provider, workerLaunchFailureText(h, marshal.HandIn{})) {
		state = "unavailable"
	}
	return state, state
}

func (t *NativeTaskDriver) Wait(ctx context.Context, h *driver.Handle) (marshal.HandIn, error) {
	handin, err := t.inner.Wait(ctx, h)
	value, ok := t.monitors.LoadAndDelete(h)
	if !ok {
		return handin, err
	}
	task := value.(*nativeTask)
	<-task.monitorDone
	n := t.transport
	n.mu.Lock()
	record := task.view.Record
	n.mu.Unlock()
	executionID, taskID, _, waiting := MarshalApprovalWaitBinding(err)
	waiting = waiting && record.RunID == h.Request().RunID && record.TaskID == h.Request().Task.PlanTaskID && taskID == record.TaskID && record.ExecutionRunID != "" && executionID == record.ExecutionRunID
	if waiting {
		n.mu.Lock()
		task.view.Record.Outcome = "waiting"
		task.resumable = true
		n.mu.Unlock()
		return handin, err
	}
	return handin, errors.Join(err, n.finishTask(task, "completed"))
}

func (n *NativeTransport) finishTask(task *nativeTask, outcome string) error {
	task.cleanupMu.Lock()
	defer task.cleanupMu.Unlock()
	if task.cleaned {
		return nil
	}
	n.mu.Lock()
	record := task.view.Record
	attemptOutcome := outcome
	if task.ended != "" && task.ended != "exited" && outcome == "completed" {
		attemptOutcome = task.ended
	}
	current := n.tasks[record.ID] == task
	if current {
		task.resumable = false
	}
	n.mu.Unlock()
	if !current {
		return nil
	}

	task.cancel()
	record.Outcome = outcome
	if err := task.saveAttempt(n, attemptOutcome, true); err != nil && task.options.Service != nil && task.options.Service.RecordActivity != nil {
		// The worker's result does not depend on this record.
		task.options.Service.RecordActivity("Marshal could not save how the worker for task " + record.TaskID + " ended.")
	}
	if record.Pane == "" {
		n.mu.Lock()
		delete(n.tasks, record.ID)
		n.mu.Unlock()
		task.cleaned = true
		return nil
	}
	evidence, captureErr := tmux.CapturePaneJoined(context.Background(), record.Pane)
	missing := false
	if captureErr != nil {
		panes, listErr := tmux.ListPanes(context.Background(), record.Session)
		if listErr != nil {
			return errors.Join(captureErr, listErr)
		}
		missing = true
		for _, pane := range panes {
			if pane.PaneID == record.Pane {
				missing = false
				break
			}
		}
		if !missing {
			return captureErr
		}
	} else {
		relayPath := filepath.Join(task.options.Root, statepath.DirName, "evidence", record.ID+"-relay-latest.txt")
		if pathErr := statepath.CheckPath(task.options.Root, relayPath); pathErr != nil {
			return pathErr
		}
		if raw, readErr := os.ReadFile(relayPath); readErr == nil {
			evidence += "\nFull relay output:\n" + string(raw)
		} else if !os.IsNotExist(readErr) {
			return readErr
		}
		if task.options.Retain != nil {
			if retainErr := task.options.Retain(task.options.Root, record.ID, evidence, record); retainErr != nil {
				return retainErr
			}
		}
	}
	if saveErr := SaveNativeAgentRecord(task.options.Root, record.Session, record); saveErr != nil {
		return saveErr
	}
	if !missing {
		if killErr := tmux.KillPane(context.Background(), record.Pane); killErr != nil {
			return killErr
		}
	}
	n.mu.Lock()
	delete(n.tasks, record.ID)
	n.mu.Unlock()
	task.cleaned = true
	return nil
}

// StopTask serializes cancellation and evidence retention with driver Wait.
func (n *NativeTransport) StopTask(ctx context.Context, id string) (bool, error) {
	n.mu.Lock()
	task := n.tasks[id]
	n.mu.Unlock()
	if task == nil {
		return false, nil
	}
	if err := ctx.Err(); err != nil {
		return true, err
	}
	select {
	case <-task.launchDone:
	case <-ctx.Done():
		return true, ctx.Err()
	}
	if task.view.Handle != nil {
		if err := task.view.Driver.Cancel(task.view.Handle); err != nil {
			return true, err
		}
	}
	return true, n.finishTask(task, "stopped by operator")
}

func (t *NativeTaskDriver) Cancel(h *driver.Handle) error {
	err := t.inner.Cancel(h)
	if value, ok := t.monitors.LoadAndDelete(h); ok {
		task := value.(*nativeTask)
		<-task.monitorDone
		return errors.Join(err, t.transport.finishTask(task, "stopped by operator"))
	}
	return err
}

func (n *NativeTransport) nativeTaskWaiting(task *nativeTask, record NativeAgentRecord) bool {
	if n.runtime == nil {
		return false
	}
	for _, row := range n.runtime.EgressStatus() {
		if (row.TaskID == record.TaskID || row.TaskID == record.CanonicalTaskID) && (row.ParentRunID == record.RunID || row.RunID == record.RunID || row.ParentRunID == record.ExecutionRunID) && len(row.Pending) > 0 {
			return true
		}
	}
	service := task.options.Service
	if service == nil || service.Store == nil || record.RunID == "" || n.runtime.Execution() == nil {
		return false
	}
	run, err := service.Snapshot(n.ctx, record.RunID)
	if err != nil {
		return false
	}
	runs, err := n.runtime.Execution().ListRuns(n.ctx)
	if err != nil {
		return false
	}
	for _, current := range runs {
		if record.ExecutionRunID != "" && current.RunID != record.ExecutionRunID {
			continue
		}
		if string(current.ProjectID) != string(service.CanonicalPlanProjectID()) || current.PlanID != run.PlanID || current.PlanVersion != run.PlanVersion || current.State != execution.RunNeedsApproval {
			continue
		}
		for _, task := range current.Tasks {
			if task.TaskID == record.TaskID && task.State == execution.TaskNeedsApproval && task.NativeTurn != nil {
				return true
			}
		}
	}
	return false
}
