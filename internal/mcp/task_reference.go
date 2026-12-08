package mcp

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// runTaskView is task_get's answer for a task of the last run that has no
// store record of its own: what the Board and run_digest show for it.
type runTaskView struct {
	ID           string            `json:"id"`
	Title        string            `json:"title,omitempty"`
	State        marshal.TaskState `json:"state"`
	Worker       string            `json:"worker,omitempty"`
	Files        []string          `json:"files,omitempty"`
	DependsOn    []string          `json:"depends_on,omitempty"`
	ResultCommit string            `json:"result_commit,omitempty"`
	RunID        string            `json:"run_id"`
	// MarshalRun holds the worker's and the reviewer's own words.
	MarshalRun *app.MarshalTaskReport `json:"marshal_run,omitempty"`
}

// storedTaskView is a stored task with the report of its Marshal run beside
// its own fields.
type storedTaskView struct {
	model.Task
	MarshalRun *app.MarshalTaskReport `json:"marshal_run,omitempty"`
}

// taskByReference answers task_get. The full store ID reads that task. A task
// the Board, run_digest and the run-closed notice name by its short plan name
// ("greet") resolves within the current or last run: the exact plan name
// first, else one plan name or title equal ignoring case. More than one match
// is refused with the candidates; nothing matching keeps the not-found error.
func (s *Server) taskByReference(ctx context.Context, ref string) (any, error) {
	task, err := s.runtime.Task(ctx, ref)
	if err == nil || !errors.Is(err, model.ErrNotFound) {
		return task, err
	}
	runID, run, rerr := s.runtime.CurrentMarshalRun(ctx)
	if errors.Is(rerr, model.ErrNotFound) {
		return nil, err
	}
	if rerr != nil {
		return nil, rerr
	}
	var matches []marshal.Task
	for _, t := range run.Tasks {
		if t.PlanTaskID == ref {
			matches = []marshal.Task{t}
			break
		}
		if strings.EqualFold(t.PlanTaskID, ref) || strings.EqualFold(strings.TrimSpace(t.Title), ref) {
			matches = append(matches, t)
		}
	}
	switch len(matches) {
	case 0:
		// Each default-edition order is its own run: look in the older ones,
		// newest first, for the exact plan name.
		runs, rerr := s.runtime.Store().MarshalRuns(ctx, s.runtime.ProjectID())
		if rerr != nil {
			return nil, err
		}
		ids := make([]string, 0, len(runs))
		for id := range runs {
			ids = append(ids, id)
		}
		sort.Sort(sort.Reverse(sort.StringSlice(ids)))
		for _, id := range ids {
			for _, t := range runs[id].Value.Tasks {
				if t.PlanTaskID == ref {
					runID, run, matches = id, runs[id].Value, []marshal.Task{t}
					break
				}
			}
			if len(matches) == 1 {
				break
			}
		}
		if len(matches) == 0 {
			return nil, err
		}
	case 1:
	default:
		names := make([]string, 0, len(matches))
		for _, t := range matches {
			names = append(names, fmt.Sprintf("%s (%s)", t.PlanTaskID, t.Title))
		}
		return nil, fmt.Errorf("%w: %q names more than one task of the last run: %s; pass one of these names", model.ErrInvalid, ref, strings.Join(names, ", "))
	}
	t := matches[0]
	report := s.runtime.MarshalTaskReport(ctx, runID, run, t)
	if stored, serr := s.runtime.Task(ctx, app.PlanTaskStoreID(run.PlanID, run.PlanVersion, t.PlanTaskID)); serr == nil {
		return storedTaskView{Task: stored, MarshalRun: &report}, nil
	} else if !errors.Is(serr, model.ErrNotFound) {
		return nil, serr
	}
	view := projectRunTask(runID, t)
	view.MarshalRun = &report
	return view, nil
}

func projectRunTask(runID string, task marshal.Task) runTaskView {
	return runTaskView{ID: task.PlanTaskID, Title: task.Title, State: task.State, Worker: task.Worker, Files: task.Files, DependsOn: task.DependsOn, ResultCommit: task.ResultCommit, RunID: runID}
}
