package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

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

// MarshalChatOrderVia names, in a stage's record, that the Marshal chat ran
// it on the owner's chat order rather than the owner running it directly.
const MarshalChatOrderVia = "marshal-chat on owner order"

type marshalChatOrderKey struct{}

// WithMarshalChatOrder marks ctx as a stage the Marshal chat runs on the
// owner's chat order. It grants nothing; it only labels the record.
func WithMarshalChatOrder(ctx context.Context) context.Context {
	return context.WithValue(ctx, marshalChatOrderKey{}, true)
}

func isMarshalChatOrder(ctx context.Context) bool {
	on, _ := ctx.Value(marshalChatOrderKey{}).(bool)
	return on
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
	if err := manualStageReady(run, stage, taskID); err != nil {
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
		changeTask := true
		if i := taskIndex(run, taskID); i >= 0 {
			changeTask = run.Tasks[i].EffectiveType() == marshal.TaskChange
		}
		if h.ResultCommit == "" || changeTask && (h.ResultCommit == h.BaseCommit || len(h.FilesTouched) == 0 && strings.TrimSpace(h.Diff) == "") {
			return "", fmt.Errorf("the worker stopped without changes to %s%s", taskID, workerReason(h))
		}
		if after, err := s.Snapshot(ctx, runID); err == nil {
			if i := taskIndex(after, taskID); i >= 0 && after.Tasks[i].State != marshal.HandedIn {
				return "", fmt.Errorf("the hand-in of %s was not kept (task is %s)%s; rebuild it with /marshal build %s", taskID, after.Tasks[i].State, workerReason(h), taskID)
			}
		}
		if !changeTask {
			return fmt.Sprintf("Build finished: %s handed in. Next: /marshal review %s.", taskID, taskID), nil
		}
		return fmt.Sprintf("Build finished: %s changed %s. Next: /marshal review %s.", taskID, strings.Join(h.FilesTouched, ", "), taskID), nil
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
		data := map[string]any{"actor": actor, "review_omitted": true, "result_commit": task.ResultCommit}
		if isMarshalChatOrder(ctx) {
			data["via"] = MarshalChatOrderVia
		}
		event, err := s.decisionEvent(runID, taskID, events.EventTypeMarshalTaskAccepted, data)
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

// workerReason quotes the worker's own last words, if it gave any.
func workerReason(h marshal.HandIn) string {
	for i := len(h.Claims) - 1; i >= 0; i-- {
		if claim := strings.TrimSpace(h.Claims[i]); claim != "" {
			if len(claim) > 600 {
				claim = claim[:600] + "…"
			}
			return ". The worker said: " + claim
		}
	}
	return ""
}

// manualStageReady names what the owner has to do first, instead of a bare
// state refusal from the stage itself.
func manualStageReady(run marshal.Run, stage, taskID string) error {
	unmerged := func() []string {
		var out []string
		for _, t := range run.Tasks {
			if t.State != marshal.Merged && t.State != marshal.Cancelled {
				out = append(out, t.PlanTaskID+" ("+string(t.State)+")")
			}
		}
		return out
	}
	switch stage {
	case "review", "accept-unreviewed", "merge":
		i := taskIndex(run, taskID)
		if i < 0 {
			return fmt.Errorf("there is no task %q in this run", taskID)
		}
		state := run.Tasks[i].State
		want := marshal.HandedIn
		if stage == "merge" {
			want = marshal.Accepted
		}
		if state == want {
			return nil
		}
		switch state {
		case marshal.Queued:
			return fmt.Errorf("task %s has not been built yet: /marshal build %s", taskID, taskID)
		case marshal.Returned, marshal.Reassigned:
			return fmt.Errorf("task %s was returned, so its earlier hand-in is not up for %s; build it again: /marshal build %s", taskID, stage, taskID)
		case marshal.HandedIn:
			return fmt.Errorf("task %s is waiting for review: /marshal review %s", taskID, taskID)
		case marshal.Accepted:
			return fmt.Errorf("task %s is already accepted: /marshal merge %s", taskID, taskID)
		case marshal.Merged:
			return fmt.Errorf("task %s is already merged", taskID)
		}
		return fmt.Errorf("task %s is %s, not ready for %s", taskID, state, stage)
	case "check", "close":
		if run.State == marshal.Verifying || run.Pause != nil && run.Pause.ResumeState == marshal.Verifying {
			return nil
		}
		if left := unmerged(); len(left) > 0 {
			return fmt.Errorf("merge every task before %s; not merged yet: %s", stage, strings.Join(left, ", "))
		}
	}
	return nil
}
