package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

// NativeTaskOptions contains launch policy and evidence ports. These functions
// must be independent of any attached terminal view.
type NativeTaskOptions struct {
	Root, Session string
	Service       *MarshalService
	Preflight     func(ctx context.Context, provider, binary string) error
	Configure     func(driver.Driver, func() NativeAgentRecord) driver.Driver
	// Retain keeps what a worker printed as evidence of its attempt.
	Retain      func(root, id, evidence string, record NativeAgentRecord) error
	AuthFailure func(provider, text string) bool
	// SignInWaits is told when a running worker waits because its provider
	// refused the sign-in. It says nothing about the provider itself.
	SignInWaits func(record NativeAgentRecord)
	// Changed is told when the worker's process starts and when its state
	// changes while it runs or as it ends. cause is how an ended worker failed.
	Changed func(record NativeAgentRecord, h *driver.Handle, cause error)
	// Finished is told once Wait has the worker's hand-in or failure. waiting
	// is a worker that stopped for an approval and is continued later.
	Finished func(ctx context.Context, h *driver.Handle, record NativeAgentRecord, handin marshal.HandIn, err error, waiting bool) error
}

type NativeTaskView struct {
	Record NativeAgentRecord
	Handle *driver.Handle
	Driver driver.Driver
}

// NativeStoppedByOperator is the outcome of a worker that StopTask ended.
const NativeStoppedByOperator = "stopped by operator"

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
	// stopping is a stop that was ordered, and ownerStopped one that came
	// through StopTask (guarded by the transport).
	stopping, ownerStopped bool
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

// NewWorkerTransport returns a transport whose workers are in r's list of live
// workers. A workspace that has no execution host of its own uses one.
func (r *Runtime) NewWorkerTransport() *NativeTransport { return newHostNativeTransport(r) }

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
// launch receipt.
func (t *NativeTaskDriver) HoldsLaunch() bool { return driver.HoldsLaunch(t.inner) }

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
	// output is what the viewers read; copied feeds it for a native worker.
	output    *workerOutputLog
	copied    *governedRecorder
	signIn    *signInWatch
	outputEnd sync.Once
}

// endOutput ends the output for its viewers once the last of it is masked. The
// launch does not wait for that.
func (l *nativeTaskLaunch) endOutput(over bool, exit *int) {
	l.outputEnd.Do(func() {
		go func() {
			l.copied.end(nil)
			l.output.end(over, exit)
		}()
	})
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
	l.endOutput(true, nil)
	if !l.resumed {
		n.runtime.dropWorkerOutput(record.AttemptID)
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

// begin does everything a worker needs before it starts: sign-in check, reserved identity, cleared outcome, saved attempt,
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
	task := &nativeTask{view: NativeTaskView{Record: NativeAgentRecord{Namespace: statepath.DirName, AttemptID: attemptID, StartedAt: time.Now().UTC(), ID: id, Role: "task", LaunchOrigin: NativeLaunchAutomated, TaskID: req.Task.PlanTaskID, Provider: req.Task.Worker, RunID: req.RunID, Worktree: req.Worktree, Label: "Task " + req.Task.PlanTaskID + " (" + req.Task.Worker + ")", Outcome: "working", Project: projectid.PathHash(opts.Root), Session: opts.Session}, Driver: t.inner}, options: opts, monitorDone: make(chan struct{}), launchDone: make(chan struct{}), cancel: cancel}
	launch := &nativeTaskLaunch{t: t, task: task, req: req, driver: t.inner, stopHost: stopHost}
	if previous != nil {
		// An explicit continuation after Wait is the same attempt, so it keeps
		// its attempt record.
		previous.cancel()
		if previous.view.Record.AttemptID != "" {
			launch.resumed = true
			task.view.Record.AttemptID, task.view.Record.StartedAt = previous.view.Record.AttemptID, previous.view.Record.StartedAt
		}
	}
	n.tasks[id] = task
	attemptID = task.view.Record.AttemptID
	n.mu.Unlock()
	launch.output = n.runtime.workerOutput(attemptID, true)
	launch.output.open()
	if t.Mode() != marshal.Governed {
		// A governed worker's output is copied where its record is written.
		launch.copied = nativeRecorder(launch.output)
	}
	if err := ResetNativeAgentOutcome(opts.Root, id); err != nil {
		return nil, launch.fail(err)
	}
	if err := task.saveAttempt(n, "", false); err != nil {
		return nil, launch.fail(err)
	}
	snapshot := func() NativeAgentRecord { n.mu.Lock(); defer n.mu.Unlock(); return task.view.Record }
	launchCtx = workerterminal.WithLifecycle(launchCtx, func(ref processgroup.Reference) error {
		n.mu.Lock()
		task.view.Record.Supervisor = ref
		n.mu.Unlock()
		if err := task.saveAttempt(n, "", false); err != nil {
			return err
		}
		task.changed(n, nil, nil)
		return nil
	})
	launchCtx = workerterminal.WithCompletion(launchCtx, NativeAgentCompletion(opts.Root, id))
	launchCtx = workerterminal.WithIdentity(launchCtx, func(identity workerterminal.Identity) error {
		n.mu.Lock()
		task.view.Record.ExecutionRunID, task.view.Record.CanonicalTaskID = identity.ExecutionRunID, identity.CanonicalTaskID
		n.mu.Unlock()
		return task.saveAttempt(n, "", false)
	})
	if launch.copied != nil {
		launch.signIn = &signInWatch{refused: opts.AuthFailure, records: marshal.WorkerProviderID(req.Task.Worker) == "agy"}
		launchCtx = workerterminal.WithOutputCopy(launchCtx, func(stream string, data []byte) {
			launch.signIn.output(stream, data, time.Now())
			launch.copied.write(stream, data)
		})
	}
	launch.ctx = withWorkerAttemptID(launchCtx, attemptID)
	if opts.Configure != nil {
		launch.driver = opts.Configure(t.inner, snapshot)
	}
	return launch, nil
}

// changed reports the task's current state to its observer.
func (t *nativeTask) changed(n *NativeTransport, h *driver.Handle, cause error) {
	if t.options.Changed == nil {
		return
	}
	n.mu.Lock()
	record := t.view.Record
	n.mu.Unlock()
	t.options.Changed(record, h, cause)
}

// adopt ends the launch with its running worker and watches it until it ends.
func (l *nativeTaskLaunch) adopt(h *driver.Handle) {
	t, task, req := l.t, l.task, l.req
	n := t.transport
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
		if observed, cause, done := h.Outcome(); done {
			exit := workerExit(observed.ExitCode, cause != nil)
			if ended == "stopped" {
				exit = nil
			}
			l.endOutput(ended != "waiting", exit)
		}
		if state != "" {
			_, cause, _ := h.Outcome()
			task.changed(n, h, cause)
		}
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
				go func() { <-h.Done(); untrack(); l.endOutput(true, nil) }()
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
				if task.options.SignInWaits != nil && l.signIn.waits(record.Provider, time.Now()) {
					task.options.SignInWaits(record)
				}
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
					task.changed(n, h, nil)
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
	record, stopping := l.task.view.Record, l.task.stopping || l.ctx.Err() != nil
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
	if state == "failed" && stopping {
		return "stopped", "stopped"
	}
	// The CLI's own failed launch says that its provider is signed out. The
	// text is never stored.
	if state == "failed" && opts.AuthFailure != nil && opts.AuthFailure(record.Provider, workerLaunchFailureText(h, marshal.HandIn{})) {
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
	if task.ownerStopped && task.ended == "stopped" {
		record.Outcome = NativeStoppedByOperator
	}
	n.mu.Unlock()
	executionID, taskID, _, waiting := MarshalApprovalWaitBinding(err)
	waiting = waiting && record.RunID == h.Request().RunID && record.TaskID == h.Request().Task.PlanTaskID && taskID == record.TaskID && record.ExecutionRunID != "" && executionID == record.ExecutionRunID
	if waiting {
		n.mu.Lock()
		task.view.Record.Outcome = "waiting"
		task.resumable = true
		n.mu.Unlock()
	} else {
		err = errors.Join(err, n.finishTask(task, "completed"))
	}
	if task.options.Finished != nil {
		err = errors.Join(err, task.options.Finished(ctx, h, record, handin, err, waiting))
	}
	return handin, err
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
	record.Outcome = attemptOutcome
	if err := task.saveAttempt(n, attemptOutcome, true); err != nil {
		// The worker's result does not depend on this record.
		task.note("Marshal could not save how the worker for task " + record.TaskID + " ended.")
	}
	if err := task.retain(record); err != nil {
		// Nor on this copy of its output.
		task.note("Marshal could not keep the output of the worker for task " + record.TaskID + " as evidence.")
	}
	n.mu.Lock()
	delete(n.tasks, record.ID)
	n.mu.Unlock()
	task.cleaned = true
	return nil
}

func (t *nativeTask) note(text string) {
	if t.options.Service != nil && t.options.Service.RecordActivity != nil {
		t.options.Service.RecordActivity(text)
	}
}

// retain keeps the saved output of the ended worker as evidence. A launch that
// started no process, such as an imported result, has none.
func (t *nativeTask) retain(record NativeAgentRecord) error {
	if t.options.Retain == nil || record.Supervisor.PID == 0 {
		return nil
	}
	output, err := WorkerOutput(t.options.Root, record.RunID, record.TaskID, record.StartedAt, workerEvidenceLimit)
	if err != nil || output == "" {
		return err
	}
	return t.options.Retain(t.options.Root, record.ID, output, record)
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
		n.mu.Lock()
		task.stopping, task.ownerStopped = true, true
		n.mu.Unlock()
		if err := task.view.Driver.Cancel(task.view.Handle); err != nil {
			return true, err
		}
	}
	return true, n.finishTask(task, NativeStoppedByOperator)
}

// EndTaskProcess stops exactly the process ref, for an owner who has the task
// built again. Its run learns of the end as of any other worker's, but it is
// not reported as a failure of the worker.
func (n *NativeTransport) EndTaskProcess(id string, ref processgroup.Reference) error {
	n.mu.Lock()
	if task := n.tasks[id]; task != nil && task.view.Record.Supervisor == ref {
		task.stopping, task.ownerStopped = true, true
	}
	n.mu.Unlock()
	return processgroup.StopReference(ref)
}

func (t *NativeTaskDriver) Cancel(h *driver.Handle) error {
	if value, ok := t.monitors.Load(h); ok {
		t.transport.mu.Lock()
		value.(*nativeTask).stopping = true
		t.transport.mu.Unlock()
	}
	err := t.inner.Cancel(h)
	if value, ok := t.monitors.LoadAndDelete(h); ok {
		task := value.(*nativeTask)
		<-task.monitorDone
		return errors.Join(err, t.transport.finishTask(task, NativeStoppedByOperator))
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
