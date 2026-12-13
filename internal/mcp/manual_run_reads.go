package mcp

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/boardevents"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

type manualRunStatus struct {
	app.Status
	RunID         string                              `json:"run_id"`
	State         marshal.RunState                    `json:"state"`
	PlanID        string                              `json:"plan_id"`
	PlanVersion   int64                               `json:"plan_version"`
	Tasks         []runTaskView                       `json:"tasks"`
	BoardEvents   []string                            `json:"board_events,omitempty"`
	ReviewReturns map[string]*app.MarshalReviewReturn `json:"review_returns,omitempty"`
}

// statusWithEvents is the status of a Marshal chat with no Manual run.
type statusWithEvents struct {
	app.Status
	BoardEvents   []string                            `json:"board_events,omitempty"`
	ReviewReturns map[string]*app.MarshalReviewReturn `json:"review_returns,omitempty"`
}

// boardEvents are the Board's events the Marshal chat has not been given
// yet: commands the owner typed on the Board with their answers, and task
// state changes (boardevents). Only the Marshal's own server takes them.
func (s *Server) boardEvents() []string {
	if s.role != "marshal" || s.runtime == nil {
		return nil
	}
	lines, err := boardevents.TakeUnseen(s.runtime.ProjectRoot(), "marshal")
	if err != nil {
		return nil
	}
	return lines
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
	status.CodexAccount = s.runtime.PlannerCodexAccount()
	id, run, err := s.runtime.CurrentMarshalRun(ctx)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return status, err
	}
	var returns map[string]*app.MarshalReviewReturn
	if id != "" {
		returns, err = s.runtime.MarshalReviewReturns(ctx, id)
		if err != nil {
			return status, err
		}
	}
	boardEvents := s.boardEvents()
	if id == "" || run.State == marshal.Closed || run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		if len(boardEvents) > 0 || len(returns) > 0 {
			return statusWithEvents{Status: status, BoardEvents: boardEvents, ReviewReturns: returns}, nil
		}
		return status, nil
	}
	tasks := runTaskViews(id, run)
	status.TaskCount = len(tasks)
	return manualRunStatus{Status: status, RunID: id, State: run.State, PlanID: run.PlanID, PlanVersion: run.PlanVersion, Tasks: tasks,
		BoardEvents: boardEvents, ReviewReturns: returns}, nil
}
