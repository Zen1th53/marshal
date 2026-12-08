package mcp

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

type manualRunStatus struct {
	app.Status
	RunID       string           `json:"run_id"`
	State       marshal.RunState `json:"state"`
	PlanID      string           `json:"plan_id"`
	PlanVersion int64            `json:"plan_version"`
	Tasks       []runTaskView    `json:"tasks"`
}

// Read on each call so a long-lived planner sees the plan the Board just saved.
func (s *Server) currentManualRun(ctx context.Context) (string, marshal.Run, error) {
	id, run, err := s.runtime.CurrentMarshalRun(ctx)
	if errors.Is(err, model.ErrNotFound) || (err == nil && (run.State == marshal.Closed || run.Settings.EffectiveWorkMode() != marshal.WorkModeManual)) {
		return "", marshal.Run{}, nil
	}
	return id, run, err
}

func runTaskViews(runID string, run marshal.Run) []runTaskView {
	tasks := make([]runTaskView, 0, len(run.Tasks))
	for _, task := range run.Tasks {
		tasks = append(tasks, projectRunTask(runID, task))
	}
	return tasks
}

func (s *Server) listTasks(ctx context.Context) (any, error) {
	id, run, err := s.currentManualRun(ctx)
	if err != nil {
		return nil, err
	}
	if id != "" {
		return runTaskViews(id, run), nil
	}
	tasks, err := s.runtime.Tasks(ctx)
	if tasks == nil {
		tasks = []model.Task{}
	}
	return tasks, err
}

func (s *Server) marshalStatus(ctx context.Context) (any, error) {
	status, err := s.runtime.Status(ctx)
	if err != nil || s.role == "worker" {
		return status, err
	}
	id, run, err := s.currentManualRun(ctx)
	if err != nil || id == "" {
		return status, err
	}
	tasks := runTaskViews(id, run)
	status.TaskCount = len(tasks)
	return manualRunStatus{Status: status, RunID: id, State: run.State, PlanID: run.PlanID, PlanVersion: run.PlanVersion, Tasks: tasks}, nil
}
