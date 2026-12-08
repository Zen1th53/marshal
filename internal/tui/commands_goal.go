package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/google/uuid"
)

const goalUsage = "Usage: /goal create <request> | edit <outcome> | add-constraint <text> | rm-constraint <id|text> | cancel <reason|confirm>"

func (h *CommandHandler) activeCommandGoal(ctx context.Context, authority *runtimeControlAuthority, manual bool) (model.GoalContract, error) {
	if manual {
		return h.ws.manualGoal(ctx)
	}
	return authority.CurrentGoal(ctx)
}

// The adapter supplies only the exact envelope and input. Formation, provenance,
// constraint revisions, receipts and read-back belong to the application.
func (h *CommandHandler) handleGoalMutation(ctx context.Context, verb, text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return goalUsage, nil
	}
	manual, err := h.ws.manualMode(ctx)
	if err != nil {
		return "", err
	}
	if manual && verb == "create" {
		return h.ws.manualPlanningCommand(ctx, "goal", text, nil)
	}
	source := h.ws.controlSource()
	authority, ok := source.Authority.(*runtimeControlAuthority)
	if !ok || authority == nil || authority.runtime == nil {
		return msgNothingChanged + "\n" + goalUsage, nil
	}
	if authority.localControlErr != nil {
		return "", authority.localControlErr
	}
	goal, err := h.activeCommandGoal(ctx, authority, manual)
	if err != nil && !errors.Is(err, model.ErrGoalNotFound) {
		return "", err
	}
	key := uuid.NewString()
	envelope := app.CommandEnvelope{ProjectID: authority.runtime.ProjectIdentity(), SessionID: h.ws.sessionID, TargetID: goal.ID, ExpectedVersion: goal.Revision, IdempotencyKey: key}
	if manual && goal.ID != "" {
		envelope.SessionID = goal.SessionID
	}
	if verb == "create" {
		envelope.TargetID = "GOAL-" + uuid.NewString()
		envelope.ExpectedVersion = 0
	}
	stored, err := authority.GoalMutation(ctx, envelope, verb, text)
	if err != nil {
		return "", err
	}
	h.ws.mu.Lock()
	h.ws.state.Goal = stored
	secrets := append([]string{}, h.ws.state.KnownSecrets...)
	h.ws.mu.Unlock()
	return fmt.Sprintf("Goal %s [rev %d] %s: %s", stored.ID, stored.Revision, stored.Confirmation, RedactContent(stored.DesiredOutcome, secrets)), nil
}

// handleGoalCancel prepares the exact revision and submits the canonical
// owner cancellation only after a separate confirmation.
func (h *CommandHandler) handleGoalCancel(ctx context.Context, reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "Usage: /goal cancel <reason>", nil
	}
	if manual, err := h.ws.manualMode(ctx); err != nil {
		return "", err
	} else if manual {
		return h.handleManualGoalCancel(ctx, reason)
	}
	source := h.ws.controlSource()
	if _, ok := source.Authority.(goalCancellationAuthority); !ok {
		return msgNothingChanged, nil
	}
	goal, err := source.Authority.CurrentGoal(ctx)
	if err != nil && !errors.Is(err, model.ErrGoalNotFound) {
		return "", err
	}
	if goal.ID == "" || goal.Confirmation == model.ConfirmationCancelled {
		return "No active goal to cancel.", nil
	}
	binding := goalCancelBinding(source)
	if !binding.Bound() {
		return "Goal cancellation isn't available in this version.", nil
	}

	if strings.EqualFold(reason, "confirm") {
		p := h.ws.takeGoalCancel()
		if p == nil || p.manualSession != "" {
			return "Nothing to confirm. Type /goal cancel <reason> first.", nil
		}
		current, err := binding.Prepare(ctx)
		if err != nil {
			return "The goal changed since you asked, so nothing was cancelled. Type /goal cancel <reason> again.", nil
		}
		if moved, _ := targetMoved(p.target, current); moved {
			return "The goal changed since you asked, so nothing was cancelled. Type /goal cancel <reason> again.", nil
		}
		req := ActionRequest{Action: binding.Action, Title: binding.Title, Safety: binding.Safety, Target: current,
			SessionID: source.SessionID, ProjectID: source.ProjectID, Inputs: map[string]string{"reason": p.reason},
			IdempotencyKey: p.key, PreparedAt: time.Now()}
		outcome, err := binding.Execute(ctx, req)
		if err == nil && outcome.Succeeded() {
			return "The goal was cancelled.", nil
		}
		detail := firstLine(outcome.Detail)
		if detail == "" && err != nil {
			detail = firstLine(err.Error())
		}
		return "The goal was not cancelled: " + detail, nil
	}

	target, err := binding.Prepare(ctx)
	if err != nil {
		return "The goal can't be cancelled right now: " + firstLine(err.Error()), nil
	}
	h.ws.askGoalCancel(&pendingGoalCancel{target: target, reason: reason, key: uuid.NewString()})
	return fmt.Sprintf("This cancels the current goal: \"%s\".\n"+
		"  Type /goal cancel confirm to cancel it. Any other command keeps the goal.",
		goalCancelSummary(goal.DesiredOutcome)), nil
}

func (h *CommandHandler) handleManualGoalCancel(ctx context.Context, reason string) (string, error) {
	w := h.ws
	confirm := strings.EqualFold(reason, "confirm")
	var pending *pendingGoalCancel
	if confirm {
		pending = w.takeGoalCancel()
		if pending == nil || pending.manualSession == "" {
			return "Nothing to confirm. Type /goal cancel <reason> first.", nil
		}
	}
	goal, err := w.manualGoal(ctx)
	if err != nil && !errors.Is(err, model.ErrGoalNotFound) {
		return "", err
	}
	target := Target{Kind: "goal", ID: goal.ID, Revision: goal.Revision, Digest: goal.RequestDigest}
	if confirm {
		if moved, _ := targetMoved(pending.target, target); moved || goal.SessionID != pending.manualSession {
			return "The goal changed since you asked, so nothing was cancelled. Type /goal cancel <reason> again.", nil
		}
		if w.executionClient != nil && w.executionHost == nil {
			result, err := w.submitManualPlanning(ctx, app.CommandEnvelope{
				ProjectID: goal.ProjectID, SessionID: pending.manualSession, TargetID: pending.target.ID,
				ExpectedVersion: pending.target.Revision, IdempotencyKey: pending.key,
			}, "cancel", pending.reason)
			return result.Text, err
		}
		ctx, err = w.manualOwner(ctx)
		if err != nil {
			return "", err
		}
		return w.executeManualCancellation(ctx, goal, pending.key, pending.reason)
	}
	if goal.ID == "" {
		return "No active goal to cancel.", nil
	}
	w.askGoalCancel(&pendingGoalCancel{manualSession: goal.SessionID, target: target, reason: reason, key: uuid.NewString()})
	return fmt.Sprintf("This cancels the current goal: \"%s\".\n"+
		"  Type /goal cancel confirm to cancel it. Any other command keeps the goal.",
		goalCancelSummary(goal.DesiredOutcome)), nil
}

// goalCancelSummary renders the goal statement for the confirmation prompt: its
// first line, at most 80 runes, with a trailing … when it was cut.
func goalCancelSummary(outcome string) string {
	r := []rune(firstLine(outcome))
	if len(r) <= 80 {
		return string(r)
	}
	return string(r[:79]) + "…"
}

// goalCommandText removes the command and verb, preserving the argument's
// interior whitespace rather than reconstructing the original request from fields.
func goalCommandText(line string) string {
	for i := 0; i < 2; i++ {
		line = strings.TrimLeftFunc(line, unicode.IsSpace)
		index := strings.IndexFunc(line, unicode.IsSpace)
		if index < 0 {
			return ""
		}
		line = line[index:]
	}
	return strings.TrimLeftFunc(line, unicode.IsSpace)
}
