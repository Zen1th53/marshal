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
	defer n.launches.Done()
	launchCtx, cancel := context.WithCancel(ctx)
	stopHost := context.AfterFunc(n.ctx, cancel)
	task := &nativeTask{view: NativeTaskView{Record: NativeAgentRecord{Namespace: statepath.DirName, ID: id, Role: "task", LaunchOrigin: NativeLaunchAutomated, TaskID: req.Task.PlanTaskID, Provider: req.Task.Worker, RunID: req.RunID, Label: "Task " + req.Task.PlanTaskID + " (" + req.Task.Worker + ")", Outcome: "working", Project: tmux.ProjectHash(opts.Root), Session: opts.Session}, Driver: t.inner}, options: opts, monitorDone: make(chan struct{}), launchDone: make(chan struct{}), cancel: cancel}
	if previous != nil {
		// Only an explicit continuation after Wait may reuse a retained pane.
		previous.cancel()
		task.view.Record.Pane = previous.view.Record.Pane
		task.view.Record.Window = previous.view.Record.Window
		task.view.Record.PanePID = previous.view.Record.PanePID
		task.view.WindowID = previous.view.WindowID
	}
	n.tasks[id] = task
	defer close(task.launchDone)
	n.mu.Unlock()
	fail := func(err error) (*driver.Handle, error) {
		cancel()
		stopHost()
		n.mu.Lock()
		pane := task.view.Record.Pane
		delete(n.tasks, id)
		n.mu.Unlock()
		if pane != "" {
			_ = tmux.KillPane(context.Background(), pane)
		}
		return nil, err
	}
	if err := ResetNativeAgentOutcome(opts.Root, id); err != nil {
		return fail(err)
	}
	snapshot := func() NativeAgentRecord { n.mu.Lock(); defer n.mu.Unlock(); return task.view.Record }
	persist := func() error { return SaveNativeAgentRecord(opts.Root, opts.Session, snapshot()) }
	host := func(ctx context.Context, socket string) error {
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
	launchCtx = workerterminal.WithHost(launchCtx, host)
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
	launching := t.inner
	if opts.Configure != nil {
		launching = opts.Configure(launching, snapshot)
	}
	h, err := launching.Launch(launchCtx, req)
	if err != nil {
		return fail(err)
	}
	n.mu.Lock()
	task.view.Handle = h
	n.mu.Unlock()
	t.monitors.Store(h, task)
	go func() {
		defer close(task.monitorDone)
		defer stopHost()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-n.ctx.Done():
				return
			case <-h.Done():
				observed, cause, _ := h.Outcome()
				record := snapshot()
				state := "exited"
				if cause != nil || observed.ExitCode != 0 {
					state = "failed"
				}
				executionID, taskID, _, waiting := MarshalApprovalWaitBinding(cause)
				if waiting && record.RunID == req.RunID && record.TaskID == req.Task.PlanTaskID && taskID == record.TaskID && record.ExecutionRunID != "" && executionID == record.ExecutionRunID {
					state = "waiting"
				}
				n.mu.Lock()
				task.view.Record.Outcome = state
				n.mu.Unlock()
				return
			case <-ticker.C:
				record := snapshot()
				waiting := n.nativeTaskWaiting(task, record)
				n.mu.Lock()
				if waiting {
					task.view.Record.Outcome = "waiting"
				} else if task.view.Record.Outcome == "waiting" {
					task.view.Record.Outcome = "working"
				}
				n.mu.Unlock()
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
	return h, nil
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
