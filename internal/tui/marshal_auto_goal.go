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
	if w.waitForAutoMode(ctx) == nil {
		if w.nativeChatActive() {
			w.chat.mu.Lock()
			provider := w.chat.provider
			w.chat.mu.Unlock()
			if provider != "" {
				w.ensureMarshalDraftWatch(w.providerRoot(), provider, "")
			}
		}
		drafted := w.untilNextDraft()
		w.tellMarshalUnless(autoPlanNotice, func() bool { return w.planningGoesOn(goal.UpdatedAt, drafted) })
	}
}

func (w *Workspace) ensureAutoPlanner(ctx context.Context) error {
	if err := w.waitForAutoMode(ctx); err != nil {
		return err
	}
	return w.ensureMarshalChat(ctx)
}

// Register before SQLite can expose a new mode. Publications can overlap
// after the target lock is released. A refusal must leave any earlier
// chat restart intact, so keep this barrier separate from modeReady.
func (b *chatBindingState) beginModeWrite() func() {
	b.mu.Lock()
	if b.modeWriters == 0 {
		b.modePending = make(chan struct{})
	}
	b.modeWriters++
	b.modeWrites++
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		b.modeWriters--
		if b.modeWriters == 0 {
			close(b.modePending)
			b.modePending = nil
		}
		b.mu.Unlock()
	}
}

// modeChanging reports whether a work mode is being saved or the chat is still
// being started again for it. The chat that is open then may be about to close.
func (b *chatBindingState) modeChanging() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.modePending != nil {
		return true
	}
	if b.modeReady == nil {
		return false
	}
	select {
	case <-b.modeReady:
		return false
	default:
		return true
	}
}

// modeMark is a moment in the life of the chat, to find out later whether a
// change of the work mode was under way then or has begun since.
type modeMark struct {
	changing bool
	writes   uint64
}

func (b *chatBindingState) markMode() modeMark {
	// The count comes first: a change that begins in between is seen as under way.
	b.mu.Lock()
	writes := b.modeWrites
	b.mu.Unlock()
	return modeMark{changing: b.modeChanging(), writes: writes}
}

func (b *chatBindingState) modeChangedSince(mark modeMark) bool {
	if mark.changing || b.modeChanging() {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.modeWrites != mark.writes
}

func (w *Workspace) waitForAutoMode(ctx context.Context) error {
	b := &w.chatBinding
	for {
		b.mu.Lock()
		pending, ready := b.modePending, b.modeReady
		b.mu.Unlock()
		if pending != nil {
			select {
			case <-pending:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if ready != nil {
			select {
			case <-ready:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		manual, err := w.manualMode(ctx)
		if err != nil {
			return err
		}
		// A writer may have started or published during the mode read.
		b.mu.Lock()
		current := b.modePending == nil && ready == b.modeReady
		b.mu.Unlock()
		if !current {
			continue
		}
		if manual {
			return errors.New("the work mode is Manual")
		}
		return nil
	}
}
