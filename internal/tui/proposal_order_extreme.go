//go:build !governed

package tui

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/store"
)

// manualOrderMCP serves marshal_proposal_submit {"action":"order"}: the
// live Marshal turns the owner's chat order into one task and starts its
// build. The caller already validated the live lease, so only the bound
// Marshal of this workspace reaches here. In the default edition the
// owner's chat message is the authorization, so the current Marshal turn
// must be one the owner's own message started; Auto mode refuses the order.
// handled is false for every other action.
func (w *Workspace) manualOrderMCP(ctx context.Context, l *proposalMCPLease, raw json.RawMessage) (json.RawMessage, bool, error) {
	var args proposalMCPSubmission
	if err := proposalmcp.DecodeStrict(raw, &args); err != nil {
		return nil, false, nil
	}
	var probe struct {
		Action string `json:"action"`
	}
	if json.Unmarshal(args.Proposal, &probe) != nil || probe.Action != "order" && probe.Action != "stage" {
		return nil, false, nil
	}
	if !validProposalID(args.SubmissionID) {
		return nil, true, proposalParseRefusal(errors.New("invalid proposal submission"))
	}
	if len(args.Proposal) > proposalmcp.MaxProposalBytes {
		return nil, true, innerLimit(proposalmcp.LimitKindProposal, len(args.Proposal), proposalParseRefusal(errors.New("order is too long; shorten the instructions")))
	}
	if err := proposalmcp.ValidateProposal(args.Proposal); err != nil {
		return nil, true, proposalParseRefusal(err)
	}
	var payload struct {
		Action string `json:"action"`
		Stage  string `json:"stage"`
		TaskID string `json:"task_id"`
		Value  string `json:"value"`
		app.ManualOrder
	}
	if err := proposalmcp.DecodeStrict(args.Proposal, &payload); err != nil {
		return nil, true, proposalParseRefusal(err)
	}
	order := payload.ManualOrder
	apply := func() (string, error) { return w.manualOrderCommand(app.WithMarshalChatOrder(ctx), order) }
	if payload.Action == "order" {
		if err := order.Validate(); err != nil {
			return nil, true, proposalParseRefusal(err)
		}
	} else {
		run, err := w.manualChatStage(payload.Stage, payload.TaskID, payload.Value)
		if err != nil {
			return nil, true, proposalParseRefusal(err)
		}
		apply = func() (string, error) { return run(ctx) }
	}
	if manual, err := w.manualMode(ctx); err != nil {
		return nil, true, err
	} else if !manual {
		return nil, true, proposalAuthRefusal(marshal.ErrManualWorkModeUnavailable, "/marshal")
	}
	// Only a turn the owner's own message started carries their order: a
	// decision request, task notice or wake the runtime delivered is not the
	// owner asking, whatever text it quotes. Checked before admission, so a
	// refused call leaves nothing a later turn could replay.
	// In the provider's own terminal (tmux chat) the owner types straight
	// into the pane, where the runtime cannot see each message; there the
	// live bound chat is the owner's own session and its orders stand, as
	// the default edition's Manual mode promises no forced safeguards.
	if !w.marshalTurnFromOwner() && !w.ownerDrivesTmuxChat() {
		return nil, true, proposalAuthRefusal(app.ErrManualStageRequiresOwner, "/marshal")
	}
	id := w.liveOccurrenceMCP(ctx, l, args.SubmissionID)
	if existing, err := w.store.MCPProposal(ctx, w.projectID, id); err == nil {
		sum := sha256.Sum256(args.Proposal)
		if existing.Digest != hex.EncodeToString(sum[:]) {
			return nil, true, proposalStaleBindingRefusal(errors.New("submission id binds another payload"))
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, true, err
	}
	p, fresh, err := w.store.AdmitMCPProposal(ctx, w.projectID, store.MCPProposal{ID: id, Launch: l.id, Owner: l.owner, Provider: l.provider, Submission: args.SubmissionID, Payload: string(args.Proposal)})
	if err != nil {
		return nil, true, err
	}
	if fresh || p.State == "admitted" {
		if err := w.store.SetMCPProposalState(ctx, w.projectID, id, "applying", payload.Action+" application admitted"); err != nil {
			return nil, true, err
		}
		state, reason := "applied", ""
		text, orderErr := apply()
		if orderErr != nil {
			state, reason = "rejected", RedactContent(orderErr.Error(), nil)
		} else {
			reason = RedactContent(text, nil)
		}
		w.RecordActivity(manualOwnerWords(reason))
		if err := w.store.SetMCPProposalState(context.WithoutCancel(ctx), w.projectID, id, state, reason); err != nil {
			return nil, true, err
		}
		// Settle the proposal journal too: left pending, the next recovery
		// pass recorded an applied order or stage as rejected (Manual
		// refuses those actions as chat proposals).
		if err := w.store.ResolveMarshalProposal(context.WithoutCancel(ctx), w.projectID, id, state); err != nil {
			return nil, true, err
		}
	}
	p, err = w.store.MCPProposal(ctx, w.projectID, id)
	if err != nil {
		return nil, true, err
	}
	out, err := w.marshalProposalMCPReceipt(ctx, p)
	return out, true, err
}

// manualChatStage checks one MARSHAL function the owner asked for in chat
// and returns its start. Each function stands alone: no earlier stage has
// to be complete. A function runs in the background and the call waits a
// bounded time for it: a build until its worker starts or is refused, any
// other function until its result, so the Marshal's tool result carries the
// outcome (and "review and merge" fits one turn). Whatever outlasts the wait
// reports to the Activity and the Board. The owner authority comes from
// manualPlanningCommand and manualRunCommand, exactly as for the typed
// commands.
func (w *Workspace) manualChatStage(stage, taskID, value string) (func(context.Context) (string, error), error) {
	if len(value) > 2000 || strings.ContainsFunc(value+taskID, unicode.IsControl) {
		return nil, errors.New("stage value must be one short line")
	}
	var start func(context.Context) (string, error)
	switch stage {
	case "plan", "architecture", "tasks":
		start = func(ctx context.Context) (string, error) {
			return w.manualPlanningCommand(ctx, manualChatStagePrefix+stage, value, nil)
		}
	case "build", "build.skip-tests", "review", "accept-unreviewed", "merge":
		if taskID == "" {
			return nil, errors.New("stage " + stage + " needs task_id")
		}
		args := []string{taskID}
		name := stage
		if stage == "build.skip-tests" {
			name, args = "build", append(args, "--skip-tests")
		}
		start = func(ctx context.Context) (string, error) { return w.manualRunCommand(ctx, name, args) }
	case "check", "close":
		if taskID != "" {
			return nil, errors.New("stage " + stage + " takes no task_id")
		}
		start = func(ctx context.Context) (string, error) { return w.manualRunCommand(ctx, stage, nil) }
	default:
		return nil, errors.New("unknown stage")
	}
	return func(ctx context.Context) (string, error) {
		if stage == "build" && !strings.EqualFold(strings.TrimSpace(value), "again") {
			if reply, ok := w.manualBuiltAlready(ctx, taskID); ok {
				return reply, nil
			}
		}
		if manualBuildStage(stage) {
			m := w.marshalSession()
			m.mu.Lock()
			runID := m.runID
			m.mu.Unlock()
			if runID == "" {
				runID, _, _ = w.latestAdmittedMarshalRun(ctx)
			}
			started, err := w.startManualBuild(ctx, runID, taskID, func(bg context.Context) (string, error) {
				return start(app.WithMarshalChatOrder(bg))
			}, chatCallWait(ctx, manualBuildStartWait))
			if err != nil {
				return "", fmt.Errorf("the build of %s did not start: %w", taskID, manualPlainError(err))
			}
			if !started {
				return "MARSHAL build of " + taskID + " is still starting; its result appears in the Activity and on the Board." + manualChatOnlyNote, nil
			}
			return manualBuildStartedReply(taskID), nil
		}
		reply, done, err := w.runManualChatStage(ctx, stage, start, chatCallWait(ctx, manualChatStageWait))
		if err != nil {
			return "", manualPlainError(err)
		}
		if !done {
			return "MARSHAL " + stage + " started and still runs; its result appears in the Activity and on the Board." + manualChatOnlyNote, nil
		}
		return reply, nil
	}, nil
}

// manualBuildStartedReply is the chat's answer once a build it asked for has
// its worker. Merge puts the work on the owner's branch; a review is offered
// as optional, never as a required next step.
func manualBuildStartedReply(taskID string) string {
	return "A worker is building " + taskID + " now; its result appears in the Activity and on the Board." + manualChatOnlyNote + " When the owner wants the work on his branch, merge it (" + manualStageCall("merge", taskID) + "); a review first is optional, only if he asks."
}

// ownerDrivesTmuxChat reports whether the Marshal chat is the provider's own
// terminal in tmux (no structured chat running) and is live.
func (w *Workspace) ownerDrivesTmuxChat() bool {
	if w.nativeChatActive() {
		return false
	}
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	active := w.tmuxActiveWins["marshal-chat"]
	return active != nil && active.role == "marshal-chat" && active.state != "done" && active.state != "failed"
}
