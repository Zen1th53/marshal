package tui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// webLaneBinding names the task attempt together with the exact process.
func webLaneBinding(task marshal.Task, a runningWorker) string {
	raw, _ := json.Marshal(struct {
		Task       string
		Supervisor processgroup.Reference
	}{app.TaskCommandDigest(task), a.Supervisor})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// webLane reports whether a is a worker of the run whose process is known.
func webLane(a runningWorker, runID string) bool {
	return a.RunID == runID && a.Supervisor.PID > 0 && a.Supervisor.Start != "" && a.State == "working"
}

// webLaneCapabilities offers a restart for every such worker. A worker has no
// input, so it cannot be asked for its status. In Manual the owner starts each
// step, so nothing there is built again by itself.
func (w *Workspace) webLaneCapabilities(run marshal.Run, runID string, revision int64) []webboard.SettingCapability {
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return nil
	}
	var caps []webboard.SettingCapability
	for _, a := range w.runningWorkers() {
		if !webLane(a, runID) {
			continue
		}
		for _, task := range run.Tasks {
			if task.PlanTaskID != a.TaskID {
				continue
			}
			caps = append(caps, webboard.SettingCapability{TaskID: task.PlanTaskID, Op: "lane/restart", Target: webboard.Target{Kind: "lane", ID: a.ID}, RunID: runID, Revision: revision, AttemptID: webLaneBinding(task, a)})
		}
	}
	return caps
}

// webBoundLane refuses another process, a changed attempt or the chat.
func (w *Workspace) webBoundLane(i store.WebIntent, run marshal.Run) (runningWorker, error) {
	workers := w.runningWorkers()
	at := slices.IndexFunc(workers, func(a runningWorker) bool { return a.ID == i.Key && webLane(a, i.RunID) })
	if at < 0 {
		return runningWorker{}, fmt.Errorf("The worker identity changed.")
	}
	a := workers[at]
	for _, task := range run.Tasks {
		if task.PlanTaskID == a.TaskID && webLaneBinding(task, a) == i.AttemptID {
			return a, nil
		}
	}
	return runningWorker{}, fmt.Errorf("The worker task attempt changed.")
}

// startedAgain reports whether the task of a got a newer worker, which may have
// ended already.
func startedAgain(root, runID string, a runningWorker) bool {
	newest, ok := app.NewestWorkerAttempt(root, runID, a.TaskID)
	return ok && newest.Supervisor.PID > 0 && newest.Supervisor != a.Supervisor
}

// waitStartedAgain gives the run the time that is left to start that worker.
func waitStartedAgain(ctx context.Context, root, runID string, a runningWorker) bool {
	for !startedAgain(root, runID, a) {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(20 * time.Millisecond):
		}
	}
	return true
}

func (w *Workspace) webLaneCommand(i store.WebIntent, _ webboard.SettingPayload, service *app.MarshalService, authority *runtimeControlAuthority) webboard.Result {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	run, err := service.Snapshot(ctx, i.RunID)
	if err != nil {
		return refusedErr(err)
	}
	if i.Op != "lane/restart" {
		// A page of an earlier version can still ask for it.
		return refused("A worker cannot be asked for its status. Open it on the Board to see its output.")
	}
	if !w.stopsWorkers() {
		return refused("This worker belongs to the Marshal that hosts the project. Restart it there.")
	}
	a, err := w.webBoundLane(i, run)
	if err != nil {
		return refusedErr(err)
	}
	alive, err := processgroup.RunningReference(a.Supervisor)
	if err != nil || !alive {
		return refused("The exact worker process cannot be verified.")
	}
	latest, loadErr := service.Snapshot(ctx, i.RunID)
	if loadErr != nil {
		return refusedErr(loadErr)
	}
	if _, checkErr := w.webBoundLane(i, latest); checkErr != nil {
		return refusedErr(checkErr)
	}
	original := run
	bound := slices.IndexFunc(latest.Tasks, func(task marshal.Task) bool { return task.PlanTaskID == a.TaskID })
	if err = w.store.StartWebRequest(ctx, i, i.AttemptID); err != nil {
		return refused("The worker action journal could not be recorded.")
	}
	// The fresh attempt is allowed before the worker ends: the run decides at
	// once what follows its end.
	undo, err := service.AllowOwnerRestart(authority.localControl.Context(ctx), i.RunID, a.TaskID, app.TaskCommandDigest(latest.Tasks[bound]))
	if err == nil {
		// The start time of the process is checked right before the signal, and
		// this waits until the worker and all it started are gone.
		if err = w.workerTransport().EndTaskProcess(a.ID, a.Supervisor); err != nil {
			err = errors.Join(err, undo())
		}
	}
	if err == nil {
		alive, err = processgroup.RunningReference(a.Supervisor)
		if alive {
			err = fmt.Errorf("Worker exit is not proven.")
		}
	}
	// In Auto the run often starts the next worker by itself. Then nothing is
	// left to ask for.
	root, again := authority.runtime.ProjectRoot(), false
	if err == nil {
		// Collection follows process exit on the run writer. Wait for that
		// exact attempt to settle before asking the writer to retry it.
		for {
			if again = startedAgain(root, i.RunID, a); again {
				break
			}
			run, err = service.Snapshot(ctx, i.RunID)
			settling := false
			if err == nil {
				for _, task := range run.Tasks {
					if task.PlanTaskID == a.TaskID && task.State == marshal.Dispatched {
						settling = true
					}
				}
			}
			if err == nil && settling && run.Pause != nil && original.Pause == nil {
				// The run asks the owner first; its card says what for.
				err = errors.New(run.Pause.DisplayReason())
			}
			if err != nil || !settling {
				break
			}
			select {
			case <-ctx.Done():
				err = ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
			if err != nil {
				break
			}
		}
		if err == nil && !again {
			if run.PlanID != original.PlanID || run.PlanVersion != original.PlanVersion || run.ApprovalScopeDigest != original.ApprovalScopeDigest {
				err = fmt.Errorf("The approved plan changed while the worker stopped.")
			}
			var task *marshal.Task
			for n := range run.Tasks {
				if run.Tasks[n].PlanTaskID == a.TaskID {
					task = &run.Tasks[n]
				}
			}
			if err == nil && (task == nil || task.Worker != a.Provider && a.Provider != "" || (task.State != marshal.Escalated && task.State != marshal.Returned)) {
				// The run moved the task on by itself.
				if !waitStartedAgain(ctx, root, i.RunID, a) {
					err = fmt.Errorf("Worker stopped; retry awaits task reconciliation.")
				}
			} else if err == nil {
				receipt, applyErr := w.submitMarshalRunAction(service, authority.localControl.Context(ctx), app.CommandEnvelope{ProjectID: authority.runtime.ProjectIdentity(), SessionID: i.RunID, TargetID: a.TaskID, ExpectedVersion: i.Revision, IdempotencyKey: i.RequestID}, app.RunCommandInput{Operation: "retry", TaskID: a.TaskID, TaskDigest: app.TaskCommandDigest(*task), FreshSession: true})
				err = applyErr
				// The run was faster: it changed the task between the two.
				if errors.Is(err, model.ErrConflict) && waitStartedAgain(ctx, root, i.RunID, a) {
					err, receipt.State = nil, "applied"
				}
				if err == nil && receipt.State != "applied" && receipt.State != "queued" {
					err = fmt.Errorf("Retry %s: %s", receipt.State, receipt.Detail)
				}
			}
		}
	}
	status := "applied"
	result := webboard.Result{Status: "done", Text: strings.TrimPrefix(i.Op, "lane/") + " applied to the selected worker."}
	if err != nil {
		status = "interrupted"
		result = refusedErr(err)
	}
	_ = w.store.FinishWebRequest(context.Background(), i, store.WebReceipt{RequestID: i.RequestID, Status: status, Code: status, Revision: i.Revision, Effects: []string{"pane-action"}, Result: result.Text})
	return result
}
