package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/verification"
)

// A default-edition Manual draft can execute directly with native workers.
func standaloneManualRun(run marshal.Run) bool {
	return marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && !run.Process05Bound
}

type manualSkipChecksKey struct{}

func skipManualChecks(ctx context.Context, run marshal.Run) bool {
	skip, _ := ctx.Value(manualSkipChecksKey{}).(bool)
	return marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && skip
}

// ManualRunStage runs one owner-selected operation against the advertised run
// revision. Build includes collecting the worker's output as its result.
func (r *Runtime) ManualRunStage(ctx context.Context, s *MarshalService, runID string, revision int64, stage, taskID string) (string, error) {
	actor, err := r.requireManualPlanningOwner(ctx)
	if err != nil {
		return "", err
	}
	if s.runtime != r {
		return "", model.ErrUnauthorized
	}
	writer := s.runWriter(runID)
	writer.mu.Lock()
	defer writer.mu.Unlock()
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return "", err
	}
	if rev != revision {
		return "", model.ErrConflict
	}
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return "", ErrManualStageRequiresOwner
	}
	goal, err := r.ManualGoal(ctx)
	if err != nil {
		return "", err
	}
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return "", err
	}
	if !p.Goal.Matches(goal) {
		return "", model.ErrGoalConflict
	}
	if err := unfinishedMarshalOperation(run); err != nil {
		return "", err
	}
	if err := s.requireUncancelledScope(ctx, runID, run, rev); err != nil {
		return "", err
	}
	switch stage {
	case "build", "build.skip-tests":
		skip := stage == "build.skip-tests"
		if skip && !marshal.ManualSafeguardsOptional {
			return "", errors.New("task checks are required in this edition")
		}
		admission, release := reserveExecution(s.Gate)
		release()
		ctx = context.WithValue(ctx, admissionGateKey{}, admission)
		ctx = context.WithValue(ctx, manualSkipChecksKey{}, skip)
		d, err := s.dispatchWithBrief(ctx, runID, taskID, "", MarshalTaskBrief)
		if err != nil {
			return "", err
		}
		s.markDispatchLive(runID, []MarshalDispatch{d})
		defer s.clearDispatchLive(runID, taskID)
		h, err := s.CollectHandIn(ctx, runID, d)
		if err != nil {
			return "", err
		}
		if h.ResultCommit == "" {
			return "Build stopped. See the run for its current state.", nil
		}
		return "Build finished. See the task for its hand-in status.", nil
	case "review":
		verdict, err := s.Review(ctx, runID, taskID, unknownMarshalCharge())
		return fmt.Sprintf("Review result for %s: %s.", taskID, verdict), err
	case "accept-unreviewed":
		if !marshal.ManualSafeguardsOptional {
			return "", errors.New("task review is required in this edition")
		}
		i := taskIndex(run, taskID)
		if i < 0 || run.Tasks[i].State != marshal.HandedIn {
			return "", errors.New("task has no hand-in")
		}
		task := &run.Tasks[i]
		if err := marshal.SetTaskState(task, marshal.Accepted); err != nil {
			return "", err
		}
		event, err := s.decisionEvent(runID, taskID, events.EventTypeMarshalTaskAccepted, map[string]any{
			"actor": actor, "review_omitted": true, "result_commit": task.ResultCommit,
		})
		if err != nil {
			return "", err
		}
		return "Owner accepted the task without review.", s.saveMarshalState(ctx, runID, run, rev, &event, nil, 0)
	case "merge":
		return "Task integration finished. See the run for its current state.", s.Merge(ctx, runID, taskID)
	case "check":
		if run.State != marshal.Verifying && (run.Pause == nil || run.Pause.ResumeState != marshal.Verifying) {
			return "", errors.New("merge all tasks before running the final check")
		}
		result, err := s.VerifyMerged(ctx, runID, unknownMarshalCharge())
		if err != nil {
			return "", err
		}
		if result != verification.VerifiedComplete {
			return fmt.Sprintf("Final check: %s.", result), nil
		}
		return "Final check passed. Use /marshal close to deliver.", nil
	case "close":
		approved := *s
		approved.ApprovalActor = func(_ context.Context, id, purpose string) (string, error) {
			if id != runID || purpose != "close" {
				return "", model.ErrUnauthorized
			}
			return actor, nil
		}
		return "Run delivered.", approved.Close(ctx, runID)
	default:
		return "", model.ErrInvalid
	}
}
