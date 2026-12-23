package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

// workerList is what a workspace knows of its running workers.
type workerList struct {
	mu sync.Mutex
	// transport owns the workers of a workspace without an execution host.
	transport *app.NativeTransport
	// survivors are workers an earlier Marshal started that still run.
	survivors map[string]agentRecord
	// showing keeps an older list from replacing a newer one.
	showing sync.Mutex
}

// workerTransport owns the worker processes: the execution host's, or one that
// ends with this workspace.
func (w *Workspace) workerTransport() *app.NativeTransport {
	if w.executionHost != nil {
		return w.executionHost.NativeTransport()
	}
	l := &w.workerList
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.transport == nil {
		transport := w.runtime.NewWorkerTransport()
		l.transport = transport
		if !w.startBackground(w.workers.context(), func(ctx context.Context) {
			<-ctx.Done()
			if err := transport.Close(); err != nil {
				w.logTUIError("stop workers", err)
			}
		}) {
			_ = transport.Close() // the workspace is closed; it refuses launches
		}
	}
	return l.transport
}

// wrapServiceDrivers gives every worker of service its duties: sign-in
// check, identity on disk, notices, evidence and its place among the running
// workers. No worker opens a window.
func (w *Workspace) wrapServiceDrivers(service *app.MarshalService) {
	if service == nil {
		return
	}
	transport := w.workerTransport()
	for _, drivers := range []map[string]driver.Driver{service.Drivers, service.GovernedDrivers} {
		for name, d := range drivers {
			if _, ok := d.(*app.NativeTaskDriver); !ok {
				drivers[name] = transport.TaskDriver(d, w.workerOptions(service, d))
			}
		}
	}
	if w.executionHost != nil {
		w.observeHostTasks()
	}
}

func (w *Workspace) workerOptions(service *app.MarshalService, d driver.Driver) app.NativeTaskOptions {
	// The project's folder: Marshal can be opened in a folder below it.
	root, binary := w.providerRoot(), ""
	if native, ok := d.(driver.Native); ok {
		binary = native.Binary
	}
	return app.NativeTaskOptions{
		Root: root, Service: service,
		Preflight: func(ctx context.Context, provider, binary string) error {
			if canonicalAuthProvider(provider) == "" {
				return nil
			}
			return w.preflightProviderAuth(ctx, provider, binary, workerenv.PinWorkerEnv(ctx, provider, nil))
		},
		Configure: func(d driver.Driver, identity func() app.NativeAgentRecord) driver.Driver {
			return configureHostedWorkerDriver(d, root, identity)
		},
		Retain: func(root, id, evidence string, record app.NativeAgentRecord) error {
			_, err := writeRuntimeEvidence(root, id, evidence, runtimeEvidenceMeta{RunID: record.RunID, LaunchID: record.AttemptID, Event: "agent-retain:" + record.Outcome, Source: "worker-output", Actor: record.Provider})
			return err
		},
		AuthFailure: detectProviderAuthFailure,
		SignInWaits: func(record app.NativeAgentRecord) {
			_ = w.deliverEgressAlert(app.EgressAlert{RunID: record.RunID, ParentRunID: record.RunID, TaskID: record.TaskID, Worker: record.Provider, Kind: "task sign-in", State: "waiting",
				Message: "Task " + record.TaskID + " stands still: " + providerNotSignedInMessage(record.Provider) + ", then stop the task and build it again."})
		},
		Changed: w.workerChanged,
		Finished: func(ctx context.Context, h *driver.Handle, record app.NativeAgentRecord, handin marshal.HandIn, err error, waiting bool) error {
			return w.workerFinished(ctx, binary, h, record, handin, err, waiting)
		},
	}
}

// syncHostTasks shows the workers whose process runs. A task that is only
// being prepared, or that imports a result, has no process.
func (w *Workspace) syncHostTasks() {
	l := &w.workerList
	l.showing.Lock()
	defer l.showing.Unlock()
	var workers []app.NativeTaskView
	for _, view := range w.workerTransport().Tasks() {
		if view.Record.Supervisor.PID > 0 {
			workers = append(workers, view)
		}
	}
	l.mu.Lock()
	survivors := make([]agentRecord, 0, len(l.survivors))
	for _, record := range l.survivors {
		survivors = append(survivors, record)
	}
	l.mu.Unlock()
	if w.showWorkers(workers, survivors) {
		w.requestRepaint()
	}
}

func (w *Workspace) observeHostTasks() {
	w.hostTaskObserver.Do(func() {
		w.syncHostTasks()
		w.startBackground(w.workers.context(), func(ctx context.Context) {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					w.syncHostTasks()
				}
			}
		})
	})
}

// workerFinished tells the owner and the Marshal how a worker's turn ended.
func (w *Workspace) workerFinished(ctx context.Context, binary string, h *driver.Handle, record app.NativeAgentRecord, handin marshal.HandIn, err error, waiting bool) error {
	defer w.syncHostTasks()
	if app.IsManualAttemptStopped(context.Cause(ctx)) && (err == nil || errors.Is(err, context.Canceled)) {
		return nil
	}
	if record.Outcome == app.NativeStoppedByOperator {
		return nil // the owner stopped it: that is no failure to report
	}
	request := h.Request()
	taskID, worker := request.Task.PlanTaskID, request.Task.Worker
	hasFailure, failedChecks := failedCheckExits(handin, err)
	// authFailed only reports this task's exit; providerFailed (the CLI's own
	// sign-in error, or codex confirmed by `codex login status`) alone marks
	// the provider. Neither comes from the worker's reply or its hand-in.
	authFailed, providerFailed := cliLaunchAuthFailure(ctx, worker, binary, workerenv.PinWorkerEnv(ctx, worker, nil), h)
	if providerFailed {
		w.markProviderAuthUnavailable(worker, providerNotSignedInMessage(worker))
	} else if !authFailed && err == nil && !hasFailure && handin.ResultCommit != "" {
		// A launch that ended with a hand-in is the provider answering.
		w.providerAnswered(worker)
	}
	if record.Supervisor.PID == 0 {
		return nil // no worker ran, as for an imported result
	}
	approvalID, _ := taskHandleApprovalWait(record, h, err)
	authMessage := ""
	if authFailed {
		authMessage = providerNotSignedInMessage(worker)
	}
	state, message := taskExitAnnouncement(taskID, app.TaskAttempt(request.Task), approvalID, waiting, err, hasFailure, authMessage, failedChecks)
	return w.deliverEgressAlert(app.EgressAlert{RunID: request.RunID, ParentRunID: request.RunID, TaskID: taskID, Worker: worker, Kind: "task " + state, State: state, Message: message})
}

// failedCheckExits separates a worker failure from a check that did not
// pass. The records after the worker's own are one per approved check; a
// non-zero check exit on a hand-in that has a result commit is reported by
// name and exit code, not as a failed worker.
func failedCheckExits(handin marshal.HandIn, err error) (failed bool, checks []string) {
	failed = err != nil
	checksFrom := len(handin.RuntimeObserved) - len(handin.CheckResults)
	if checksFrom < 0 {
		checksFrom = len(handin.RuntimeObserved)
	}
	for i, record := range handin.RuntimeObserved {
		if record.ExitCode == 0 {
			continue
		}
		if i >= checksFrom && err == nil && handin.ResultCommit != "" && record.Command == handin.CheckResults[i-checksFrom].Command {
			text := fmt.Sprintf("%s (exit %d)", oneLine(RedactContent(record.Command, nil)), record.ExitCode)
			if record.CheckCouldNotRun() {
				text = "check could not run: " + text
			} else {
				text = "check did not pass: " + text
			}
			checks = append(checks, text)
			continue
		}
		failed = true
	}
	if failed {
		checks = nil
	}
	return failed, checks
}

// recoverSurvivingWorkers finds the workers an earlier Marshal started that
// still run, by the identity of their process. They are shown and can be
// stopped. Windows of earlier versions, a chat in one of them included, are
// neither taken over nor closed.
func (w *Workspace) recoverSurvivingWorkers(projectRoot string) {
	if w.executionClient != nil && w.executionHost == nil {
		return // they are the workers of the host this terminal is attached to
	}
	own := map[string]bool{}
	for _, view := range w.workerTransport().Tasks() {
		own[view.Record.AttemptID] = true
	}
	records, err := app.WorkerAttempts(projectRoot)
	if err != nil {
		w.logTUIError("read worker records", err)
	}
	for _, record := range records {
		if record.AttemptID != "" && own[record.AttemptID] || !workerRuns(record) {
			continue
		}
		// It gets a name of its own: its task may start another worker.
		if record.AttemptID != "" {
			record.ID = record.AttemptID
		}
		l := &w.workerList
		l.mu.Lock()
		_, known := l.survivors[record.ID]
		if !known {
			if l.survivors == nil {
				l.survivors = map[string]agentRecord{}
			}
			l.survivors[record.ID] = record
		}
		l.mu.Unlock()
		if !known {
			w.RecordActivity("The worker for task " + strings.TrimSpace(record.TaskID) + " still runs; an earlier Marshal started it.")
			w.startBackground(w.workers.context(), func(ctx context.Context) { w.followSurvivor(ctx, record) })
		}
	}
	w.syncHostTasks()
}

// followSurvivor lists the worker until its process is gone. How it ended is
// not known here.
func (w *Workspace) followSurvivor(ctx context.Context, record agentRecord) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for workerMayRun(record) {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
	l := &w.workerList
	l.mu.Lock()
	delete(l.survivors, record.ID)
	l.mu.Unlock()
	w.RecordActivity("The worker for task " + strings.TrimSpace(record.TaskID) + " that an earlier Marshal started has ended. How it ended is not known here: only the Marshal that started it could see its result.")
	w.syncHostTasks()
}
