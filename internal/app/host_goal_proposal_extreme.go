//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
)

// prepareGoalProposal uses the host's workspace session, not the provider's
// native session. A detached client cannot change the canonical Goal binding.
func (h *ExecutionHost) prepareGoalProposal(ctx context.Context, launch MCPLaunch, payload json.RawMessage) (func(string) error, error) {
	var p struct{ Action, Value, Criteria string }
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, err
	}
	invalid := func() (func(string) error, error) {
		return nil, mcpProposalRefusal(marshal.RefusalCodeParseInvalid, errors.New("invalid goal proposal"))
	}
	if len(payload)+len("MARSHAL_PROPOSAL ") > proposalmcp.MaxProposalBytes || strings.TrimSpace(p.Value) == "" || len(p.Value) > 2000 || strings.ContainsFunc(p.Value+p.Criteria, unicode.IsControl) {
		return invalid()
	}
	var criteria []string
	if p.Criteria != "" {
		if err := json.Unmarshal([]byte(p.Criteria), &criteria); err != nil || len(criteria) < 1 || len(criteria) > 12 {
			return invalid()
		}
		for i, c := range criteria {
			c = strings.TrimSpace(c)
			if c == "" || len(c) > 500 || strings.ContainsFunc(c, unicode.IsControl) {
				return invalid()
			}
			criteria[i] = c
		}
	}
	h.mu.Lock()
	local := h.proposalControl
	session := ""
	if h.recovery != nil {
		session = h.recovery.sessionID
	}
	h.mu.Unlock()
	if session == "" || local == nil {
		return nil, model.ErrUnavailable
	}
	return func(id string) error {
		goal, err := h.runtime.formalizeBrokerGoal(local.Context(ctx), session, launch.Session, id, strings.TrimSpace(p.Value), criteria)
		if err != nil {
			return err
		}
		if err := h.runtime.store.ResolveMarshalProposal(ctx, h.runtime.ProjectID(), id, "applied"); err != nil {
			return err
		}
		if err := h.runtime.MCPService(nil).RecordProposalState(ctx, id, "applied", "goal formalized"); err != nil {
			return err
		}
		h.hub.Publish("goal", goal.Revision)
		return nil
	}, nil
}

func (r *Runtime) formalizeBrokerGoal(ctx context.Context, session, sourceSession, occurrence, outcome string, criteria []string) (model.GoalContract, error) {
	current, err := r.store.GetActiveGoalContract(ctx, session)
	switch {
	case errors.Is(err, model.ErrGoalNotFound) || (err == nil && current.Confirmation == model.ConfirmationCancelled):
		id, err := model.NewID("GOAL-")
		if err != nil {
			return current, err
		}
		current, err = r.CommandCreateGoal(ctx, CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: session, TargetID: id, IdempotencyKey: occurrence + ":create"}, outcome)
		if err != nil {
			return current, err
		}
	case err != nil:
		return current, err
	}
	if current.DesiredOutcome != outcome || (criteria != nil && !slices.Equal(criteria, current.SuccessCriteria)) {
		current, err = r.CommandEditGoal(ctx, CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: session, TargetID: current.ID, ExpectedVersion: current.Revision, IdempotencyKey: occurrence + ":edit"}, GoalEdit{DesiredOutcome: outcome, SuccessCriteria: criteria, Reason: "Marshal formalized the owner's request"})
		if err != nil {
			return current, err
		}
	}
	if !current.Confirmation.Settled() {
		const reason = "Marshal: the Marshal confirmed the Goal it formalized from the owner's request"
		decision, err := r.ResolveDecision(ctx, session, fmt.Sprintf("goal:%s@%d", current.ID, current.Revision))
		if err != nil {
			return current, err
		}
		_, err = r.CommandDecideApproval(ctx, ApprovalDecision{Envelope: CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: session, TargetID: decision.ID, ExpectedVersion: decision.Version, IdempotencyKey: occurrence + ":confirm"}, Digest: decision.Digest, Approve: true, Reason: reason})
		if err != nil {
			return current, err
		}
		current, err = r.store.GetActiveGoalContract(ctx, session)
		if err != nil || !current.Confirmation.Settled() {
			return current, errors.Join(err, errors.New("goal is not confirmed after the Marshal decision"))
		}
		id := fmt.Sprintf("marshal-goal-confirm:%s@%d", current.ID, current.Revision)
		_, err = r.EmitEvent(ctx, events.Event{ID: id, Type: events.EventTypeApprovalGranted, Subject: current.ID, ResourceID: current.ID, At: time.Now().UTC(), IdempotencyKey: id, Data: map[string]any{"operation": "GOAL_CONFIRM", "decider": "Marshal", "goal_revision": current.Revision, "proposal": occurrence, "source_session": sourceSession, "reason": reason}})
	}
	return current, err
}
