package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/google/uuid"
)

const goalLimitsUsage = "Usage: /budget [set calls=<positive integer> duration=<duration such as 30m>|clear]"

func (h *CommandHandler) handleGoalLimits(ctx context.Context, args []string) (string, error) {
	a, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority)
	if !ok || a == nil || a.runtime == nil || a.localControl == nil {
		return msgNothingChanged, nil
	}
	manual, err := h.ws.manualMode(ctx)
	if err != nil {
		return "", err
	}
	goal, err := h.activeCommandGoal(ctx, a, manual)
	if errors.Is(err, model.ErrGoalNotFound) || err == nil && (goal.ID == "" || goal.Confirmation == model.ConfirmationCancelled) {
		return "There is no active goal to read or change limits for.", nil
	}
	if err != nil {
		return "", err
	}
	var limits model.BudgetLimit
	if goal.BudgetLimits != nil {
		limits = *goal.BudgetLimits
	}
	if len(args) == 0 {
		return formatGoalLimits(limits) + "\n" + goalLimitsUsage, nil
	}
	switch strings.ToLower(args[0]) {
	case "clear":
		if len(args) != 1 {
			return goalLimitsUsage, nil
		}
		limits.MaxModelCalls, limits.MaxDuration, limits.VerificationReserveCalls = 0, 0, 0
	case "set":
		if len(args) < 2 {
			return goalLimitsUsage, nil
		}
		for _, arg := range args[1:] {
			key, value, ok := strings.Cut(arg, "=")
			if !ok {
				return goalLimitsUsage, nil
			}
			switch strings.ToLower(key) {
			case "calls":
				calls, err := strconv.Atoi(value)
				if err != nil || calls <= 0 {
					return goalLimitsUsage, nil
				}
				limits.MaxModelCalls = calls
			case "duration":
				duration, err := time.ParseDuration(value)
				if err != nil || duration <= 0 {
					return goalLimitsUsage, nil
				}
				limits.MaxDuration = duration
			default:
				return goalLimitsUsage, nil
			}
		}
	default:
		return goalLimitsUsage, nil
	}

	limits.MaxTotalTokens, limits.MaxCostUSD = nil, nil
	envelope := app.CommandEnvelope{
		ProjectID: a.runtime.ProjectIdentity(), SessionID: goal.SessionID, TargetID: goal.ID,
		ExpectedVersion: goal.Revision, IdempotencyKey: uuid.NewString(),
	}
	revised, err := a.runtime.CommandSetGoalBudget(a.localControl.Context(ctx), envelope, limits)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s\nGoal revision %d is pending. Confirm it with /approve goal:%s@%d.",
		formatGoalLimits(limits), revised.Revision, revised.ID, revised.Revision), nil
}

func formatGoalLimits(limits model.BudgetLimit) string {
	calls, duration := "unlimited", "unlimited"
	if limits.MaxModelCalls != 0 {
		calls = strconv.Itoa(limits.MaxModelCalls)
	}
	if limits.MaxDuration != 0 {
		duration = limits.MaxDuration.String()
	}
	return fmt.Sprintf("Goal limits: model calls %s, wall time %s.", calls, duration)
}
