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
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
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
	if json.Unmarshal(args.Proposal, &probe) != nil {
		return nil, false, nil
	}
	if probe.Action == "return" || probe.Action == "reassign" {
		// The legacy return action uses the same owner-turn check as stage return in Manual;
		// so does reassign, the owner's choice of worker, model and effort for a task.
		if manual, err := w.manualMode(ctx); err != nil || !manual {
			return nil, false, nil
		}
	} else if probe.Action != "order" && probe.Action != "stage" {
		return nil, false, nil
	}
	if !validProposalID(args.SubmissionID) {
		return nil, true, proposalParseRefusal(errors.New("invalid proposal submission"))
	}
	if cap := proposalmcp.ProposalCap(args.Proposal); len(args.Proposal) > cap {
		err := proposalParseRefusal(errors.New("the proposal is too long; shorten it"))
		if cap == proposalmcp.MaxOrderProposalBytes {
			err = proposalParseRefusal(orderTooLong(0))
		}
		return nil, true, model.NewLimitError(err, model.Limit{Kind: proposalmcp.LimitKindProposal, Subject: "proposal", ActualBytes: int64(len(args.Proposal)), CapBytes: int64(cap), Action: proposalmcp.ProposalLimitAction})
	}
	// One rule for the owner's text: its raw size, whatever its escaping.
	var sizes struct {
		Action       string `json:"action"`
		Instructions string `json:"instructions"`
		Value        string `json:"value"`
	}
	if json.Unmarshal(args.Proposal, &sizes) == nil && (sizes.Action == "order" || sizes.Action == "stage") {
		if n := max(len(sizes.Instructions), len(sizes.Value)); n > proposalmcp.MaxOrderTextBytes {
			return nil, true, proposalParseRefusal(orderTooLong(n))
		}
	}
	if err := proposalmcp.ValidateProposal(args.Proposal); err != nil {
		return nil, true, proposalParseRefusal(err)
	}
	var payload struct {
		Action string `json:"action"`
		Stage  string `json:"stage"`
		TaskID string `json:"task_id"`
		Value  string `json:"value"`
		ID     string `json:"id"`
		Reason string `json:"reason"`
		// DependsOn, when present on stage edit, replaces the tasks the task waits for.
		DependsOn *[]string `json:"depends_on"`
		// TargetWorker is the reassign action's provider; its model and
		// effort arrive in the order's fields of the same names.
		TargetWorker string `json:"target_worker"`
		app.ManualOrder
	}
	if err := proposalmcp.DecodeStrict(args.Proposal, &payload); err != nil {
		return nil, true, proposalParseRefusal(err)
	}
	if payload.Action == "return" {
		payload.Stage, payload.TaskID, payload.Value = "return", payload.ID, payload.Reason
	}
	order := payload.ManualOrder
	apply := func(ctx context.Context) (string, error) {
		return w.manualOrderCommand(app.WithMarshalChatOrder(ctx), order)
	}
	if payload.Action == "order" {
		if err := order.Validate(); err != nil {
			return nil, true, proposalParseRefusal(err)
		}
	} else if payload.Action == "reassign" {
		if payload.Effort != "" && payload.Model == "" {
			return nil, true, proposalParseRefusal(errors.New("reassign with an effort needs the model named too"))
		}
		args := append([]string{payload.TaskID}, strings.Fields(marshal.WorkerWords(payload.TargetWorker, payload.Model, payload.Effort))...)
		apply = func(ctx context.Context) (string, error) {
			reply, done, err := w.runManualChatStage(ctx, "reassign", func(bg context.Context) (string, error) {
				return w.marshalReassign(bg, args)
			}, chatCallWait(ctx, manualChatStageWait))
			if err != nil {
				return "", manualPlainError(err)
			}
			if !done {
				return "Reassignment is in progress. The result will appear in Activity and on the Board." + manualChatNoLineNote, nil
			}
			return reply, nil
		}
	} else if payload.Stage == "edit" {
		if payload.TaskID == "" {
			return nil, true, proposalParseRefusal(errors.New(textForSource(commandSourceChat, "stage edit needs task_id. On the Board use /marshal files <task> <file>..., /marshal criteria <task> <c1; c2>, /marshal note <task> <text> or /marshal edit <task> check <command>")))
		}
		edit := app.ManualTaskEdit{Instructions: payload.Instructions, Note: payload.Value, Check: payload.Check, Title: payload.Title}
		for _, f := range payload.Files {
			if name, remove := strings.CutPrefix(f, "-"); remove {
				edit.RemoveFiles = append(edit.RemoveFiles, name)
			} else {
				edit.AddFiles = append(edit.AddFiles, f)
			}
		}
		if payload.Acceptance != nil {
			edit.Criteria = payload.Acceptance
		}
		if payload.DependsOn != nil {
			edit.SetDependsOn, edit.DependsOn = true, append([]string{}, (*payload.DependsOn)...)
		}
		taskID := payload.TaskID
		apply = func(ctx context.Context) (string, error) {
			return w.manualEditTask(app.WithMarshalChatOrder(ctx), taskID, edit)
		}
	} else {
		run, err := w.manualChatStage(payload.Stage, payload.TaskID, payload.Value)
		if err != nil {
			return nil, true, proposalParseRefusal(err)
		}
		apply = run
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
		reason := payload.Action + " application admitted"
		if payload.Action == "order" {
			reason = "Order accepted and waiting to save. The result will appear in Activity."
		}
		if err := w.store.SetMCPProposalState(ctx, w.projectID, id, "applying", reason); err != nil {
			return nil, true, err
		}
		finish := func(applyCtx context.Context) error {
			// The owner gave this in the Marshal chat: every line it leaves in
			// Activity names the chat, never the Board.
			applyCtx = context.WithValue(applyCtx, commandSourceKey{}, commandSourceChat)
			text, err := apply(applyCtx)
			state := "applied"
			if err != nil {
				state, text = "rejected", err.Error()
			}
			text = RedactContent(text, nil)
			w.recordActivityFrom(applyCtx, manualOwnerWords(text))
			saveCtx := context.WithoutCancel(applyCtx)
			if err := w.store.SetMCPProposalState(saveCtx, w.projectID, id, state, text); err != nil {
				return err
			}
			return w.store.ResolveMarshalProposal(saveCtx, w.projectID, id, state)
		}
		if payload.Action == "order" {
			// Collection can hold the run writer longer than the chat tool
			// call. Keep the admitted order alive on the workspace context.
			done := make(chan error, 1)
			if !w.startBackground(context.WithoutCancel(ctx), func(bg context.Context) {
				err := finish(bg)
				if err != nil {
					w.logTUIError("save Manual chat order", err)
				}
				done <- err
			}) {
				err := errors.New("the workspace closed before the order could be saved")
				_ = w.store.SetMCPProposalState(context.WithoutCancel(ctx), w.projectID, id, "rejected", err.Error())
				return nil, true, err
			}
			timer := time.NewTimer(chatCallWait(ctx, manualChatStageWait))
			defer timer.Stop()
			select {
			case err := <-done:
				if err != nil {
					return nil, true, err
				}
			case <-timer.C:
				w.RecordActivity(reason)
			case <-ctx.Done():
				return nil, true, ctx.Err()
			}
		} else if err := finish(ctx); err != nil {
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
	if len(value) > proposalmcp.MaxOrderTextBytes {
		return nil, orderTooLong(len(value))
	}
	// The owner's text is carried whole, line breaks included; only the
	// task name must be one plain word.
	if strings.ContainsFunc(taskID, unicode.IsControl) || orderTextHasControl(value) {
		return nil, errors.New("stage value holds control characters; send the text without them")
	}
	if stage == "resume" {
		if taskID != "" {
			return nil, errors.New("stage resume takes no task_id")
		}
		return func(ctx context.Context) (string, error) {
			reply, handled, err := w.continueManualChat(context.WithoutCancel(ctx), "continue")
			if !handled {
				return "", errors.New("the current run is not paused at the Manual task wall-time ceiling")
			}
			return reply, err
		}, nil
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
	case "drop":
		if taskID == "" {
			return nil, errors.New(textForSource(commandSourceChat, "stage drop needs task_id. On the Board use /marshal drop <task>"))
		}
		start = func(ctx context.Context) (string, error) {
			return w.manualRunCommand(app.WithMarshalChatOrder(ctx), "drop", []string{taskID})
		}
	case "return":
		if taskID == "" || strings.TrimSpace(value) == "" {
			return nil, errors.New(textForSource(commandSourceChat, "stage return needs task_id and a reason in value. On the Board use /marshal return <task> <reason>"))
		}
		start = func(ctx context.Context) (string, error) { return w.marshalReturn(ctx, []string{taskID, value}) }
	case "stop":
		if taskID != "" {
			return func(ctx context.Context) (string, error) {
				return w.stopManualChatBuild(ctx, taskID)
			}, nil
		}
		start = func(context.Context) (string, error) {
			if reply, ok := w.stopManualStage(); ok {
				return reply, nil
			}
			return "Nothing is being planned now, so there is nothing to stop.", nil
		}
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
			if w.executionClient != nil && w.executionHost == nil {
				return start(app.WithMarshalChatOrder(ctx))
			}
			m := w.marshalSession()
			m.mu.Lock()
			runID := m.runID
			m.mu.Unlock()
			if runID == "" {
				runID, _, _ = w.latestAdmittedMarshalRun(ctx)
			}
			targetRun, targetTask := w.manualTaskTarget(ctx, runID, taskID)
			label := taskID
			if targetRun != runID {
				label = targetRun + "/" + targetTask
			}
			started, err := w.startManualBuild(app.WithMarshalChatOrder(ctx), targetRun, targetTask, func(bg context.Context) (string, error) {
				return start(app.WithMarshalChatOrder(bg))
			}, chatCallWait(ctx, manualBuildStartWait))
			if err != nil {
				return "", fmt.Errorf("the build of %s did not start: %w", label, manualPlainError(err))
			}
			return manualChatBuildReply(label, started), nil
		}
		reply, done, err := w.runManualChatStage(ctx, stage, start, chatCallWait(ctx, manualChatStageWait))
		if err != nil {
			return "", manualPlainError(err)
		}
		if !done {
			note := manualChatNoLineNote
			if manualBuildStage(stage) {
				note = manualChatOnlyNote
			}
			label := stage
			if stage == "tasks" {
				label = "task preparation"
			}
			return "Marshal is running " + label + ". The result will appear in Activity and on the Board." + note, nil
		}
		return reply, nil
	}, nil
}

func (w *Workspace) stopManualChatBuild(ctx context.Context, taskID string) (string, error) {
	const noBuild = "Nothing is building for that task."
	stopped := func(task string) string {
		return "Stop requested for the build of " + task + " on the owner's chat order."
	}
	runID, task, qualified := strings.Cut(taskID, "/")
	var running []marshal.ManualAttempt
	if qualified {
		if runID == "" || task == "" {
			return noBuild, nil
		}
		taskID = task
		running = slices.DeleteFunc(w.manualAttempts(ctx, runID), func(a marshal.ManualAttempt) bool {
			return !a.Finished.IsZero()
		})
	} else {
		running = w.runningManualAttempts(ctx)
	}
	if a, ok := namedManualAttempt(running, taskID, "build"); ok {
		err := w.stopManualAttempt(ctx, a.RunID, a.RequestID)
		if err == nil {
			return stopped(a.TaskID), nil
		}
		if !errors.Is(err, errManualAttemptFinished) {
			return "", err
		}
	} else {
		starting := w.startingManualBuilds(running)
		if qualified {
			starting = slices.DeleteFunc(starting, func(b *startingBuild) bool { return b.runID != runID })
		}
		if b := namedStartingBuild(starting, taskID); b != nil {
			b.stopped.Store(true)
			w.cancelStartingBuild(ctx, b)
			return stopped(b.task), nil
		}
	}
	return noBuild, nil
}

// manualBuildStartedReply is the chat's answer once a build it asked for has
// its worker. Merge puts the work on the owner's branch; a review is offered
// as optional, never as a required next step.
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

// orderTooLong is the one refusal of an order whose text is over the limit.
func orderTooLong(n int) error {
	size := ""
	if n > 0 {
		size = fmt.Sprintf(" is %d bytes and", n)
	}
	return fmt.Errorf("the order text%s is more than the %d-byte limit of one chat order; nothing was sent. Split it into two orders, or put the detail in a project file and name that file", size, proposalmcp.MaxOrderTextBytes)
}

// orderTextHasControl reports a control character other than the line
// breaks and tabs an owner's text may hold.
func orderTextHasControl(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' })
}
