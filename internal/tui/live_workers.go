package tui

import (
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/processgroup"
)

// runningWorker is a worker the workspace shows, with the exact process it is.
type runningWorker struct {
	ID, RunID, TaskID, Provider, State string
	Supervisor                         processgroup.Reference
	// ExecutionRunID and CanonicalTaskID name the same attempt the way the
	// governed execution does.
	ExecutionRunID, CanonicalTaskID string
}

// liveWorkers is what the workspace shows of the workers that run now, and
// which of their notices the owner already has.
type liveWorkers struct {
	mu   sync.Mutex
	byID map[string]*runningWorker
	told map[string]bool
}

// showWorkers makes the list of shown workers the ones that run. It reports
// whether anything changed.
func (w *Workspace) showWorkers(workers []app.NativeTaskView, survivors []agentRecord) (changed bool) {
	w.live.mu.Lock()
	defer w.live.mu.Unlock()
	now := make(map[string]*runningWorker, len(workers)+len(survivors))
	show := func(r agentRecord) {
		a := &runningWorker{ID: r.ID, RunID: r.RunID, TaskID: r.TaskID, Provider: r.Provider, State: r.Outcome, Supervisor: r.Supervisor, ExecutionRunID: r.ExecutionRunID, CanonicalTaskID: r.CanonicalTaskID}
		old := w.live.byID[r.ID]
		changed = changed || old == nil || *old != *a
		now[r.ID] = a
	}
	for _, r := range survivors {
		show(r)
	}
	for _, view := range workers {
		show(view.Record)
	}
	changed = changed || len(now) != len(w.live.byID)
	w.live.byID = now
	return changed
}

// runningWorkers lists the task workers this workspace shows.
func (w *Workspace) runningWorkers() []runningWorker {
	w.live.mu.Lock()
	defer w.live.mu.Unlock()
	var out []runningWorker
	for _, a := range w.live.byID {
		if a.TaskID != "" {
			out = append(out, *a)
		}
	}
	return out
}

// noteAlert gives the workers an alert is about its state.
func (w *Workspace) noteAlert(alert app.EgressAlert) {
	w.live.mu.Lock()
	defer w.live.mu.Unlock()
	for _, a := range w.live.byID {
		if alert.TaskID != "" && alertMatchesWorker(alert, a) {
			a.State = alert.State
		}
	}
}

func alertMatchesWorker(alert app.EgressAlert, a *runningWorker) bool {
	if a.CanonicalTaskID != "" && a.ExecutionRunID == "" && a.CanonicalTaskID == alert.TaskID {
		return true // this task was made for this one start, which reports no run
	}
	scope := alertScope(alert)
	return (a.TaskID == alert.TaskID && a.RunID == scope) || (a.CanonicalTaskID == alert.TaskID && a.ExecutionRunID == scope)
}

// workerShown reports a worker that runs.
func (w *Workspace) workerShown() bool {
	w.live.mu.Lock()
	defer w.live.mu.Unlock()
	return len(w.live.byID) > 0
}

// openProviderSessions names the conversation of the owner's own that is open.
func (w *Workspace) openProviderSessions() []string {
	w.hand.mu.Lock()
	defer w.hand.mu.Unlock()
	if s := w.hand.open; s != nil {
		return []string{strings.TrimSpace(s.name)}
	}
	return nil
}
