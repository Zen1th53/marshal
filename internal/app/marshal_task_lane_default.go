//go:build governed

package app

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
)

func (r *Runtime) prepareProcess05TaskLaneParent(ctx context.Context, s *MarshalService, run marshal.Run, req driver.Request, parent *execution.ExecutionRun) (*execution.ExecutionRun, error) {
	if s != nil {
		pin, err := s.admitLaunchBase(ctx, req.RunID, run, req.Task, nil)
		if err != nil {
			return nil, err
		}
		if req.Task.BaseCommit != pin.AdmittedBaseCommit {
			return nil, newStaleBaseRefusal(marshal.EffectsNone, LaunchBaseRefusalError{
				TaskID:          req.Task.PlanTaskID,
				ApprovedRef:     pin.DeliveryRef,
				ApprovedCommit:  pin.ApprovedBaseCommit,
				CurrentRef:      pin.DeliveryRef,
				CurrentCommit:   pin.DeliveryCommit,
				IntegrationRef:  pin.IntegrationRef,
				IntegrationHead: pin.IntegrationHead,
				Route:           "refresh task base before launching governed task",
				Reason:          fmt.Sprintf("stale_base: governed task base %s differs from admitted base %s", req.Task.BaseCommit, pin.AdmittedBaseCommit),
				NextCommands:    []string{"/marshal amend", "/marshal use-plan"},
			})
		}
		if parent != nil && parent.BaseCommit != "" && parent.BaseCommit != run.BaseCommit {
			return nil, newStaleBaseRefusal(marshal.EffectsNone, LaunchBaseRefusalError{
				TaskID:         req.Task.PlanTaskID,
				ApprovedRef:    pin.DeliveryRef,
				ApprovedCommit: pin.ApprovedBaseCommit,
				CurrentRef:     pin.DeliveryRef,
				CurrentCommit:  parent.BaseCommit,
				Route:          "review and approve a plan on the current delivery base",
				Reason:         "stale_base: execution parent base differs from approved delivery base",
				NextCommands:   []string{"/marshal amend", "/marshal use-plan"},
			})
		}
	}
	return parent, nil
}

func (r *Runtime) openProcess05TaskLane(_ context.Context, _ marshal.Run, _ driver.Request, parent *execution.ExecutionRun) (*execution.ExecutionRun, error) {
	return parent, nil
}

// closeOrphanProcess05Lane has nothing to close: this edition runs no task lanes.
func (r *Runtime) closeOrphanProcess05Lane(context.Context, marshal.Run, marshal.Task) error {
	return execution.ErrRunInvalid
}

// taskExecutionID is the canonical run every attempt runs in: the root.
func taskExecutionID(root execution.ExecutionRun, _ marshal.Run, _ marshal.Task) string {
	return root.RunID
}

func retireInterruptedLane(*marshal.Task) {}

func bindPrivateProcess05Parallel(*marshal.Run, plan.ExecutionPlan) {}

// continuePriorTaskLanes has nothing to number: this edition runs no task lanes.
func continuePriorTaskLanes(context.Context, *MarshalService, *marshal.Run, model.GoalContract, projectid.ID) error {
	return nil
}

// parkedTaskLaneBase: this edition runs no task lanes.
func (s *MarshalService) parkedTaskLaneBase(context.Context, marshal.Run, marshal.Task) string {
	return ""
}
