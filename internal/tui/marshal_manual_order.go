package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// manualOrderStage is the Marshal's chat order. It answers once the build
// has started; the build's outcome goes to the Activity and the Board.
const manualOrderStage = "order"

// manualChatStagePrefix marks a Manual stage the owner asked for in the
// Marshal chat. Such a stage stands alone (see runManualPlanning).
const manualChatStagePrefix = "chat:"

// manualOrderCommand serves the Marshal's chat order. It needs the owner's
// local authority, like every Manual stage.
func (w *Workspace) manualOrderCommand(ctx context.Context, order app.ManualOrder) (string, error) {
	if err := order.Validate(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(order)
	if err != nil {
		return "", err
	}
	return w.manualPlanningCommand(ctx, manualOrderStage, string(raw), nil)
}

// runManualOrder adds the order's task to the active goal's run (or a new
// goal and run), records the owner's approval of that one task and starts
// its build. Review, merge, the final check and close stay owner commands.
func (w *Workspace) runManualOrder(ctx context.Context, text, sessionID, goalID string, hosted *control.ManualPlanningResult) (string, error) {
	var order app.ManualOrder
	if err := json.Unmarshal([]byte(text), &order); err != nil {
		return "", model.ErrInvalid
	}
	if goalID == "" {
		goalID = "GOAL-" + uuid.NewString()
	}
	activeID := ""
	if _, _, id, _, err := w.marshalActive(ctx); err == nil {
		activeID = id
	}
	m := w.marshalSession()
	runCtx, holderID, cancel, err := w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{RunID: activeID, Kind: "order", Title: "Manual order"})
	if err != nil {
		return "", err
	}
	result, err := func() (app.ManualOrderResult, error) {
		defer m.finishHolder(holderID, cancel, false)
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
		newRunID := fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
		target := activeID
		if target == "" {
			target = newRunID
		}
		service, provider, _, err := w.marshalService(runCtx, target)
		if err != nil {
			return app.ManualOrderResult{}, err
		}
		envelope := app.CommandEnvelope{ProjectID: w.runtime.ProjectIdentity(), SessionID: sessionID, TargetID: goalID, IdempotencyKey: goalID}
		result, err := w.runtime.ManualOrder(runCtx, service, envelope, activeID, newRunID, order)
		if err != nil {
			return result, err
		}
		if hosted != nil {
			if err := w.executionHost.BindMarshal(result.RunID, service); err != nil {
				return result, err
			}
			hosted.RunID = result.RunID
		}
		m.mu.Lock()
		m.runID, m.service, m.provider, m.amended, m.pending = result.RunID, service, provider, false, nil
		m.approvals = nil
		m.mu.Unlock()
		if run, err := service.Snapshot(context.WithoutCancel(runCtx), result.RunID); err == nil {
			w.marshalPublish(m, result.RunID, newMarshalPanel(result.RunID, provider, run, "owner order "+result.TaskID+" · building"))
		}
		return result, nil
	}()
	if err != nil {
		return "", err
	}
	w.mu.Lock()
	if goal, err := w.runtime.ManualGoal(ctx); err == nil {
		w.state.Goal = goal
	}
	w.mu.Unlock()
	w.requestRepaint()
	where := "the run " + result.RunID
	if result.FollowUp {
		where = "the current run " + result.RunID
	}
	started := fmt.Sprintf("Order task %s (%s) added to %s and its build started.", result.TaskID, result.Title, where)
	next := "Next: /marshal review " + result.TaskID
	if marshal.ManualSafeguardsOptional {
		next += " (or /marshal accept-unreviewed " + result.TaskID + ")"
	}
	next += ", then /marshal merge " + result.TaskID + "."
	bound := context.WithoutCancel(ctx)
	if !w.startBackground(bound, func(bg context.Context) {
		reply, err := w.runManualRunStage(bg, result.RunID, result.Revision, "build", result.TaskID)
		if err != nil {
			reply = "Order build " + result.TaskID + " stopped: " + err.Error()
		}
		w.RecordActivity(strings.TrimSpace(reply))
	}) {
		return "", errors.New("the workspace is closing; the order task is saved, start it with /marshal build " + result.TaskID)
	}
	return started + " " + next, nil
}
