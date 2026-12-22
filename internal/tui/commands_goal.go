package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/google/uuid"
)

func (h *CommandHandler) handleGoalConstraints(ctx context.Context) (string, error) {
	h.ws.mu.RLock()
	goal := h.ws.state.Goal
	secrets := append([]string{}, h.ws.state.KnownSecrets...)
	h.ws.mu.RUnlock()

	if goal.ID == "" {
		return "No active goal. Use /goal <sentence>.", nil
	}
	if len(goal.Constraints) == 0 {
		return fmt.Sprintf("Goal %s [rev %d] has no constraints.",
			goal.ID, goal.Revision), nil
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("CONSTRAINTS — %s [rev %d] (%d):\n", goal.ID, goal.Revision, len(goal.Constraints)))
	for _, c := range goal.Constraints {
		kind := "guideline"
		if c.IsHard {
			kind = "hard"
		}
		b.WriteString(fmt.Sprintf("  %-14s %-10s %s\n", c.ID, kind, RedactContent(c.Text, secrets)))
	}
	return b.String(), nil
}

const goalUsage = "Usage: /goal <sentence> (a new goal, or a change to the current one) | create <request> | edit <outcome> | add-constraint <text> | rm-constraint <id|text> | cancel <reason|confirm> | constraints | version [revision] | diff [from to] | criteria | donotdo | progress"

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
	if editionExtreme && !manual && verb == "create" {
		h.ws.queueAutoGoalPlanning(stored)
	}
	return fmt.Sprintf("Goal %s [rev %d] %s: %s", stored.ID, stored.Revision, stored.Confirmation, RedactContent(stored.DesiredOutcome, secrets)), nil
}

// handleGoalShortForm implements "/goal <sentence>", the one command for a new
// goal or a change to the current one (/marshal amend <sentence> is its alias):
//
//   - no goal, or a cancelled one: the sentence creates the goal;
//   - a Marshal run past its draft (and not closed): the sentence is a plan
//     amendment, which the Marshal proposes and a major one waits for the owner;
//   - otherwise: the sentence edits the current goal, in Auto and Manual alike.
//
// Every branch uses the canonical mutation of its own verb (/goal create,
// /goal edit, the amendment); the adapter adds no rule of its own.
func (h *CommandHandler) handleGoalShortForm(ctx context.Context, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return goalUsage, nil
	}
	manual, err := h.ws.manualMode(ctx)
	if err != nil {
		return "", err
	}
	var goal model.GoalContract
	if manual {
		goal, err = h.ws.manualGoal(ctx)
	} else {
		source := h.ws.controlSource()
		authority, ok := (*runtimeControlAuthority)(nil), false
		if source != nil {
			authority, ok = source.Authority.(*runtimeControlAuthority)
		}
		if !ok || authority == nil || authority.runtime == nil || authority.localControlErr != nil {
			// No runtime authority: the canonical mutation says so itself.
			return h.handleGoalMutation(ctx, "create", text)
		}
		goal, err = authority.CurrentGoal(ctx)
	}
	switch {
	case errors.Is(err, model.ErrGoalNotFound) || (err == nil && (goal.ID == "" || goal.Confirmation == model.ConfirmationCancelled)):
		return h.handleGoalMutation(ctx, "create", text)
	case err != nil:
		return "", err
	}
	if !manual && h.ws.marshalRunPastDraft() {
		return h.ws.marshalAmend(ctx, text)
	}
	return h.handleGoalMutation(ctx, "edit", text)
}

// marshalRunPastDraft reports whether the Marshal has a run whose plan is out
// of its draft and not yet closed: the only time a change to the goal is an
// amendment of that plan rather than an edit of the goal.
func (w *Workspace) marshalRunPastDraft() bool {
	m := w.marshalSession()
	m.mu.Lock()
	runID, pending := m.runID, m.pending
	m.mu.Unlock()
	panel := w.marshalPanel()
	if runID == "" || panel == nil || panel.RunID != runID || panel.run.PlanID == "" {
		return false
	}
	if pending != nil {
		return true
	}
	return panel.run.State != marshal.Drafting && panel.run.State != marshal.Closed && panel.run.State != ""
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
		p := h.takeGoalCancel(ctx)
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
	h.askGoalCancel(ctx, &pendingGoalCancel{target: target, reason: reason, key: uuid.NewString()})
	return fmt.Sprintf("This cancels the current goal: \"%s\".\n"+
		"  Type /goal cancel confirm to cancel it. Any other command keeps the goal.",
		goalCancelSummary(goal.DesiredOutcome)), nil
}

func (h *CommandHandler) handleManualGoalCancel(ctx context.Context, reason string) (string, error) {
	w := h.ws
	confirm := strings.EqualFold(reason, "confirm")
	var pending *pendingGoalCancel
	if confirm {
		pending = h.takeGoalCancel(ctx)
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
	h.askGoalCancel(ctx, &pendingGoalCancel{manualSession: goal.SessionID, target: target, reason: reason, key: uuid.NewString()})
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

func (h *CommandHandler) handleGoalReport(ctx context.Context, verb string, args []string) (string, error) {
	revisions := []int64{}
	expected := 0
	if verb == "version" {
		expected = 1
	}
	if verb == "diff" {
		expected = 2
	}
	if len(args) != 0 && len(args) != expected {
		return goalUsage, nil
	}
	for _, arg := range args {
		revision, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || revision < 1 {
			return "Revision must be a positive integer.\n" + goalUsage, nil
		}
		revisions = append(revisions, revision)
	}
	authority, ok := h.ws.controlSource().Authority.(*runtimeControlAuthority)
	if !ok || authority == nil {
		return "Canonical goal reporting is unavailable: no runtime authority.", nil
	}
	manual, err := h.ws.manualMode(ctx)
	if err != nil {
		return "", err
	}
	goal, err := h.activeCommandGoal(ctx, authority, manual)
	if errors.Is(err, model.ErrGoalNotFound) {
		return "No active goal. Use /goal <sentence>.", nil
	}
	if err != nil {
		return "", err
	}
	h.ws.mu.RLock()
	secrets := append([]string{}, h.ws.state.KnownSecrets...)
	h.ws.mu.RUnlock()
	render := func(v any) (string, error) {
		data, err := json.MarshalIndent(v, "", "  ")
		return RedactContent(string(data), secrets), err
	}
	read := func(rev int64) (model.GoalContract, error) {
		g, err := authority.GoalRevision(ctx, goal.ID, rev)
		if err != nil {
			return g, fmt.Errorf("goal revision %d: %w", rev, err)
		}
		return g, nil
	}
	switch verb {
	case "version":
		if len(revisions) > 0 {
			goal, err = read(revisions[0])
			if err != nil {
				return "", err
			}
		}
		return render(goal)
	case "diff":
		if len(revisions) == 0 {
			if goal.Revision == 1 {
				return "No previous goal revision to compare. Use /goal diff <from> <to>.", nil
			}
			revisions = []int64{goal.Revision - 1, goal.Revision}
		}
		from, err := read(revisions[0])
		if err != nil {
			return "", err
		}
		to, err := read(revisions[1])
		if err != nil {
			return "", err
		}
		diff := model.ComputeGoalDiff(from, to)
		return render(struct {
			Diff                   model.GoalDiff
			FromOutcome, ToOutcome string
		}{diff, from.DesiredOutcome, to.DesiredOutcome})
	case "criteria":
		return render(goal.SuccessCriteria)
	case "donotdo":
		return render(goal.DoNotDo)
	case "progress":
		progress, err := authority.GoalProgress(ctx)
		if err != nil {
			return "", err
		}
		var b strings.Builder
		fmt.Fprintf(&b, "GOAL PROGRESS [rev %d]\n", progress.Goal.Revision)
		if len(progress.Criteria) == 0 {
			b.WriteString("No success criteria.\n")
		}
		for _, row := range progress.Criteria {
			fmt.Fprintf(&b, "%s: %s — %s; evidence: %v\n", row.Criterion, row.Status, row.Detail, row.EvidenceIDs)
		}
		return RedactContent(b.String(), secrets), nil
	}
	return goalUsage, nil
}
