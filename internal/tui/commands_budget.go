package tui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/google/uuid"
)

const goalLimitsUsage = "Usage: /budget [set calls=<positive integer> duration=<duration such as 30m> tokens=<n> cost=<USD> handoffs=<n> reserve=<n>|clear]"

func (h *CommandHandler) handleGoalLimits(ctx context.Context, args []string) (string, error) {
	a, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority)
	if !ok || a == nil || a.runtime == nil || a.localControl == nil {
		if len(args) == 0 {
			return h.formatBudgetConsumption(ctx) + "\n" + goalLimitsUsage, nil
		}
		return msgNothingChanged, nil
	}
	manual, err := h.ws.manualMode(ctx)
	if err != nil {
		return "", err
	}
	goal, err := h.activeCommandGoal(ctx, a, manual)
	if errors.Is(err, model.ErrGoalNotFound) || err == nil && (goal.ID == "" || goal.Confirmation == model.ConfirmationCancelled) {
		if len(args) == 0 {
			return h.formatBudgetConsumption(ctx) + "\nNo active goal.", nil
		}
		return "There is no active goal to change limits for.", nil
	}
	if err != nil {
		return "", err
	}
	var limits model.BudgetLimit
	if goal.BudgetLimits != nil {
		limits = *goal.BudgetLimits
	}
	if len(args) == 0 {
		return h.formatBudgetConsumption(ctx) + "\n" + formatGoalLimits(limits) + "\n" + goalLimitsUsage, nil
	}
	switch strings.ToLower(args[0]) {
	case "clear":
		if len(args) != 1 {
			return goalLimitsUsage, nil
		}
		limits = model.BudgetLimit{}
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
			case "tokens":
				n, err := strconv.ParseInt(value, 10, 64)
				if err != nil || n <= 0 {
					return "Budget limits were NOT changed: tokens must be a positive whole number.", nil
				}
				limits.MaxTotalTokens = &n
			case "cost":
				f, err := strconv.ParseFloat(value, 64)
				if err != nil || f <= 0 || math.IsNaN(f) || math.IsInf(f, 0) {
					return "Budget limits were NOT changed: cost must be a positive number.", nil
				}
				limits.MaxCostUSD = &f
			case "handoffs":
				n, err := strconv.Atoi(value)
				if err != nil || n <= 0 {
					return "Budget limits were NOT changed: handoffs must be a positive whole number.", nil
				}
				limits.MaxHandoffs = n
			case "reserve":
				n, err := strconv.Atoi(value)
				if err != nil || n <= 0 {
					return "Budget limits were NOT changed: reserve must be a positive whole number.", nil
				}
				limits.VerificationReserveCalls = n
			default:
				return goalLimitsUsage, nil
			}
		}
	default:
		return goalLimitsUsage, nil
	}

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
	var text strings.Builder
	fmt.Fprintf(&text, "Goal limits: model calls %s, wall time %s.", calls, duration)
	if limits.MaxTotalTokens != nil {
		fmt.Fprintf(&text, " Tokens: %d.", *limits.MaxTotalTokens)
	}
	if limits.MaxCostUSD != nil {
		fmt.Fprintf(&text, " Cost: $%g.", *limits.MaxCostUSD)
	}
	if limits.MaxHandoffs > 0 {
		fmt.Fprintf(&text, " Handoffs: %d.", limits.MaxHandoffs)
	}
	if limits.VerificationReserveCalls > 0 {
		fmt.Fprintf(&text, " Calls reserved for verification: %d.", limits.VerificationReserveCalls)
	}
	return text.String()
}

func (h *CommandHandler) formatBudgetConsumption(ctx context.Context) string {
	h.ws.mu.RLock()
	usage := h.ws.state.BudgetConsumed
	h.ws.mu.RUnlock()
	tokens, cost := "unknown", "unknown"
	if usage.TotalTokens != nil && !usage.UnreportedTokens {
		tokens = strconv.FormatInt(*usage.TotalTokens, 10)
	}
	if usage.CostUSD != nil && !usage.UnreportedCost {
		cost = fmt.Sprintf("$%.4f", *usage.CostUSD)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "BUDGET CONSUMED:\n  Tokens: %s\n  Cost: %s\n  Model Calls: %d\n  Handoffs: %d\n  Wall-clock: %s",
		tokens, cost, usage.ModelCalls, usage.Handoffs, usage.Duration.Round(time.Millisecond))
	_, runs, err := h.sessionRuns(ctx)
	if err == nil && len(runs) > 0 {
		b.WriteString("\nRUN CONSUMPTION (counted by the engine):")
		for _, run := range runs {
			fmt.Fprintf(&b, "\n  %s %s: %d model calls, running for %s", run.RunID, run.State, run.BudgetConsumed.ModelCalls, time.Since(run.StartedAt).Round(time.Second))
		}
	}
	return b.String()
}
