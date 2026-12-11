package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/model"
)

const autoPlanNotice = marshalNotePrefix + "Continue planning the active Goal in Auto mode. Read marshal_project_contract_context and the inbox, then publish the plan. For the first architecture, submit it for the owner's review while planning continues."

// startAutoGoalPlanning sends explicit planning requests through the same live
// planner and context read as goals given in chat.
func (w *Workspace) startAutoGoalPlanning(ctx context.Context, request string) (string, error) {
	if w.store == nil || w.runtime == nil {
		return "", errNoRuntime
	}
	goal, err := w.store.GetActiveGoalContract(ctx, w.sessionID)
	if err != nil && !errors.Is(err, model.ErrGoalNotFound) {
		return "", err
	}
	if goal.ID == "" || goal.Confirmation == model.ConfirmationCancelled {
		if request == "" {
			return marshalPlanNeedsGoal, nil
		}
		if err := w.ensureAutoPlanner(ctx); err != nil {
			return "", err
		}
		w.sayToMarshal(ctx, request)
	} else {
		if request != "" && strings.TrimSpace(goal.OriginalRequest) != request && goal.DesiredOutcome != request {
			return "", errors.New("there is already an active goal. Use /goal edit to revise it, or /marshal plan to continue it")
		}
		if err := w.ensureAutoPlanner(ctx); err != nil {
			return "", err
		}
		w.tellMarshal(autoGoalNotice(goal))
	}
	return "The Marshal was asked to plan the goal in Auto.", nil
}

func (w *Workspace) queueAutoGoalPlanning(goal model.GoalContract) {
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		if err := w.ensureAutoPlanner(ctx); err != nil {
			w.RecordActivity("Your goal is saved. Open the Marshal chat with Enter and ask it to continue planning.")
			return
		}
		current, err := w.store.GetActiveGoalContract(ctx, w.sessionID)
		if err == nil && current.ID == goal.ID && current.Revision == goal.Revision && current.Confirmation != model.ConfirmationCancelled {
			w.tellMarshal(autoGoalNotice(current))
		}
	})
}

func autoGoalNotice(goal model.GoalContract) string {
	if goal.Confirmation.Settled() {
		return autoPlanNotice
	}
	return fmt.Sprintf("%sThe owner recorded this request as the active Goal: %q. Confirm it through the goal proposal and begin planning in Auto.", marshalNotePrefix, goal.DesiredOutcome)
}

func (w *Workspace) autoGoalConfirmed(ctx context.Context, goal model.GoalContract) {
	if !editionExtreme || goal.ID == "" || !goal.Confirmation.Settled() {
		return
	}
	if manual, err := w.manualMode(ctx); err == nil && !manual {
		if w.nativeChatActive() {
			w.chat.mu.Lock()
			provider := w.chat.provider
			w.chat.mu.Unlock()
			if provider != "" {
				w.ensureMarshalDraftWatch(w.providerRoot(), provider, "")
			}
		}
		w.tellMarshal(autoPlanNotice)
	}
}

func (w *Workspace) ensureAutoPlanner(ctx context.Context) error {
	w.chatBinding.mu.Lock()
	ready := w.chatBinding.modeReady
	w.chatBinding.mu.Unlock()
	if ready != nil {
		select {
		case <-ready:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if manual, err := w.manualMode(ctx); err != nil {
		return err
	} else if manual {
		return errors.New("the work mode is Manual")
	}
	return w.ensureMarshalChat(ctx)
}
