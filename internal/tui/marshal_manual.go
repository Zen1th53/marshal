package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/google/uuid"
)

const manualPlanningUsage = `  /marshal plan [<goal>]           Save requirements and design for the goal
  /marshal tasks [import]          Generate tasks or import the bound draft
  /marshal build <task>            Build a task, carrying its last hand-in on a rebuild
  /marshal build <task> --from-scratch  Start a fresh build
  /marshal review <task>           Review one hand-in
  /marshal merge <task>            Integrate one accepted task
  /marshal check                   Run the final check
  /marshal close                   Deliver the run: the merged work goes on your branch
  in the chat, say it              "plan it", "make the tasks", "build <task>", "review <task>", "draw the architecture"
  y on Home                       Do the next step From you names
`

// manualFreeUsage is the default edition's Manual usage: a merge accepts and
// delivers, so review, check and close are optional.
const manualFreeUsage = `  /marshal plan [<goal>]           Save requirements and design for the goal
  /marshal tasks [<request>|import]  Generate tasks or import the bound draft
  /marshal build <task>            Build a task, carrying its last hand-in on a rebuild
  /marshal build <task> --from-scratch  Start a fresh build
  /marshal review <task>           Review one hand-in (optional)
  /marshal merge <task>            ` + app.ManualMergeAction + ` (accepts it)
  /marshal check                   Run the final check (optional)
  /marshal close                   Deliver the run (optional: the last merge delivers)
  /marshal drop <task>             Drop a task in any state but merged; its work is kept
  in the chat, say it              "plan it", "make the tasks", "build <task>", "review <task>", "merge <task>", "deliver the run"
  y on Home                       Do the next step From you names
`

func manualUsage() string {
	if marshal.ManualSafeguardsOptional {
		return manualFreeUsage
	}
	return manualPlanningUsage
}

func (w *Workspace) manualMode(ctx context.Context) (bool, error) {
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	if rt == nil {
		return false, nil
	}
	return rt.ManualWorkMode(ctx)
}

func (w *Workspace) manualGoal(ctx context.Context) (model.GoalContract, error) {
	return w.runtime.ManualGoal(ctx)
}

func (w *Workspace) manualOwner(ctx context.Context) (context.Context, error) {
	source := w.controlSource()
	if source == nil {
		return nil, model.ErrUnauthorized
	}
	a, _ := source.Authority.(*runtimeControlAuthority)
	if a == nil || a.localControl == nil || a.runtime != w.runtime || !w.runtime.IsLifecycleOwner() {
		return nil, model.ErrUnauthorized
	}
	return a.localControl.Context(ctx), nil
}

// manualPlanningCommand is used by the terminal and the Web Board. The
// browser passes the exact goal it advertised, including an empty binding
// when the command was offered before goal intake.
func (w *Workspace) manualPlanningCommand(ctx context.Context, stage, text string, expected *model.GoalContract) (_ string, err error) {
	manual, err := w.manualMode(ctx)
	if err != nil {
		return "", err
	}
	if !manual {
		return "", marshal.ErrManualWorkModeUnavailable
	}
	if strings.HasPrefix(stage, manualChatStagePrefix) {
		ctx = context.WithValue(ctx, commandSourceKey{}, commandSourceChat)
	}
	// Default-edition orders use the run writer and the store's revision
	// checks, so a session-wide planning reservation is unnecessary.
	if stage != manualOrderStage || !marshal.ManualSafeguardsOptional {
		var release func()
		var refusal string
		var resume func(context.Context) (string, error)
		if oneOf(strings.TrimPrefix(stage, manualChatStagePrefix), "goal", "plan", "architecture", "tasks") {
			resume = func(ctx context.Context) (string, error) {
				return w.manualPlanningCommand(ctx, stage, text, expected)
			}
		}
		ctx, release, refusal = w.beginManualStage(ctx, stage, resume)
		if refusal != "" {
			return "", plainSentence(refusal, nil)
		}
		// The audit log records the stage's start and its end with its time
		// and outcome, so a stage that runs long or dies is never silent.
		stageID, source, began := uuid.NewString(), sourceOfContext(ctx), time.Now()
		w.auditManualStage(stageID, stage, source, "started", 0, nil)
		defer func() {
			release()
			state := "ended"
			switch {
			case errors.Is(err, context.Canceled):
				state = "stopped"
			case err != nil:
				state = "failed"
			}
			w.auditManualStage(stageID, stage, source, state, time.Since(began), err)
		}()
	}
	if w.executionClient != nil && w.executionHost == nil {
		goal, err := w.manualGoal(ctx)
		if err != nil && !errors.Is(err, model.ErrGoalNotFound) {
			return "", err
		}
		key := uuid.NewString()
		e := app.CommandEnvelope{ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID,
			TargetID: goal.ID, ExpectedVersion: goal.Revision, IdempotencyKey: key}
		if goal.ID == "" {
			e.TargetID = "GOAL-" + key
		}
		result, err := w.submitManualPlanning(ctx, e, stage, text)
		if err != nil {
			return "", err
		}
		if result.ReviewURL != "" {
			// The host owns this review and its Board can find the session.
			w.openManualReviewBrowser(ctx, w.marshalSession(), "")
		}
		if result.RunID != "" {
			m := w.marshalSession()
			m.mu.Lock()
			m.runID, m.service, m.amended, m.pending = result.RunID, nil, false, nil
			m.approvals = nil
			m.mu.Unlock()
			if snapshot, err := w.executionClient.Snapshot(ctx, control.MarshalExecution{ID: result.RunID}); err == nil {
				w.marshalPublish(m, result.RunID, hostMarshalPanel(snapshot.MarshalExecution, ""))
			}
		}
		return result.Text, nil
	}
	ctx, err = w.manualOwner(ctx)
	if err != nil {
		return "", err
	}
	return w.runManualPlanning(ctx, stage, text, w.sessionID, "", expected, nil)
}

func manualPlanningNeedsGoal() error {
	return plainSentence("There is no active goal.\nUse /marshal plan <outcome> to save what you want to achieve.", model.ErrGoalNotFound)
}

func (w *Workspace) runManualPlanning(ctx context.Context, stage, text, sessionID, goalID string, expected *model.GoalContract, hosted *control.ManualPlanningResult) (string, error) {
	stage, fromChat := strings.CutPrefix(stage, manualChatStagePrefix)
	if fromChat {
		// A chat order prepares the review; only the owner's a opens a browser.
		ctx = context.WithValue(withoutBrowser(ctx), commandSourceKey{}, commandSourceChat)
	}
	ctx = app.WithManualPlanningSource(ctx, sourceOfContext(ctx))
	switch stage {
	case "goal", "plan", "architecture", "tasks", manualOrderStage:
	default:
		return "", model.ErrInvalid
	}
	goal, err := w.manualGoal(ctx)
	if err != nil && !errors.Is(err, model.ErrGoalNotFound) {
		return "", err
	}
	if expected != nil && (expected.ID != goal.ID || expected.Revision != goal.Revision) {
		return "", model.ErrGoalConflict
	}
	if stage == manualOrderStage {
		if goal.ID != "" {
			goalID = ""
		}
		return w.runManualOrder(ctx, text, sessionID, goalID, hosted)
	}
	text = strings.TrimSpace(text)
	importTasks := stage == "tasks" && text == "import" && (!fromChat || !marshal.ManualSafeguardsOptional)
	if stage == "goal" && goal.ID != "" {
		return "", model.ErrGoalConflict
	}
	if goal.ID == "" && stage != "architecture" {
		if text == "" && fromChat {
			return "", errors.New("say what the work is for: there is no goal yet, so the request text becomes the goal")
		}
		if stage == "tasks" && marshal.ManualSafeguardsOptional && (text == "" || importTasks) {
			return "", plainSentence("Describe the work with /marshal tasks <request> to save a goal and draft its tasks.", nil)
		}
		if text == "" || stage == "tasks" && !fromChat && !marshal.ManualSafeguardsOptional {
			return "", manualPlanningNeedsGoal()
		}
		if goalID == "" {
			goalID = "GOAL-" + uuid.NewString()
		}
		goal, err = w.runtime.CommandCreateGoal(ctx, app.CommandEnvelope{
			ProjectID: w.runtime.ProjectIdentity(), SessionID: sessionID,
			TargetID: goalID, IdempotencyKey: goalID,
		}, text)
		if err != nil {
			return "", err
		}
		w.mu.Lock()
		w.state.Goal = goal
		w.mu.Unlock()
		w.wakeArch()
		w.requestRepaint()
		if stage == "goal" || !fromChat && !marshal.ManualSafeguardsOptional {
			return "Goal saved. Use /marshal plan to draft requirements and design.", nil
		}
	} else if goal.ID != "" && !fromChat && stage != "tasks" && text != "" && text != goal.DesiredOutcome && text != goal.OriginalRequest {
		return "", plainSentence("This command applies to the active goal.\nUse /goal edit to change the goal, or run /marshal "+stage+" without a new outcome.", model.ErrGoalConflict)
	}

	m := w.marshalSession()
	runCtx, holderID, cancel, err := w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{Kind: stage, Title: "Manual " + stage})
	if err != nil {
		return "", err
	}
	defer m.finishHolder(holderID, cancel, false)
	stop := context.AfterFunc(ctx, ownerStop(ctx, cancel))
	defer stop()
	runID := fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
	switch stage {
	case "plan":
		var notes store.ManualPlanNotes
		_, provider, err := w.withManualPlanner(runCtx, true, func(service *app.MarshalService) error {
			var err error
			notes, err = w.runtime.ManualPlan(runCtx, service, goal)
			return err
		})
		if err != nil {
			return "", err
		}
		receipt := "Drafted using " + marshalDisplayName(provider) + "."
		w.RecordActivity(receipt)
		return "Requirements and design saved. " + receipt + "\n\nRequirements\n" + notes.Requirements + "\n\nDesign\n" + notes.Design, nil
	case "architecture":
		if goal.ID == "" {
			// "Draft the architecture from the code" with no goal: MARSHAL's own
			// structure draft, in seconds and with no model, when nothing is
			// accepted yet. A revision is stored before the Board offers Accept.
			session, reply, ok, err := w.manualStructureArchitecture(runCtx)
			if err != nil {
				// Already a sentence for the chat: the cause and the next step.
				return "", err
			}
			if ok {
				if hosted != nil {
					hosted.ReviewURL = session.URL
				} else if expected == nil {
					w.openManualReviewBrowser(ctx, m, session.URL)
				}
				return reply, nil
			}
		}
		service, _, _, err := w.marshalService(runCtx, runID)
		if err != nil {
			return "", err
		}
		session, err := w.openManualArchitecture(runCtx, m, service, goal)
		if err != nil {
			return "", err
		}
		if hosted != nil {
			hosted.ReviewURL = session.URL
		} else if expected == nil {
			w.openManualReviewBrowser(ctx, m, session.URL)
		}
		return "Architecture review is ready in the Web Board, Architecture section.", nil
	case "tasks":
		var run marshal.Run
		service, provider, err := w.withManualPlanner(runCtx, !importTasks, func(service *app.MarshalService) error {
			var data []byte
			if importTasks {
				raw, found, err := consumeMarshalDraft(service.Repository)
				if err != nil {
					return err
				}
				if !found {
					return errors.New("there is no published task draft to import")
				}
				data, text = raw, ""
			}
			savedID, savedRun, err := w.runtime.ManualTasks(runCtx, service, runID, goal, text, data)
			if err == nil {
				runID, run = savedID, savedRun
			}
			return err
		})
		if err != nil {
			if marshal.ManualSafeguardsOptional {
				return "", w.manualTasksError(err)
			}
			return "", err
		}
		if hosted != nil {
			if err := w.executionHost.BindMarshal(runID, service); err != nil {
				return "", err
			}
			hosted.RunID = runID
		}
		m.mu.Lock()
		m.runID, m.service, m.provider, m.amended, m.pending = runID, service, provider, false, nil
		m.approvals = nil
		m.mu.Unlock()
		var workers []string
		for _, task := range run.Tasks {
			name := marshalDisplayName(task.Worker)
			if task.Worker != "" && !slices.Contains(workers, name) {
				workers = append(workers, name)
			}
		}
		receipt := "Drafted using " + marshalDisplayName(provider) + "."
		if importTasks {
			receipt = "Published tasks imported."
		}
		if len(workers) > 0 {
			receipt += " Assigned task workers are " + strings.Join(workers, ", ") + "."
		}
		w.RecordActivity(receipt)
		if marshal.ManualSafeguardsOptional {
			w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "tasks saved"))
			return "Tasks saved. " + receipt + " Build a task when you want it to start.", nil
		}
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "tasks saved · /marshal approve"))
		return "Tasks saved for the active goal. " + receipt + " Use /marshal approve to record approval.", nil
	}
	return "", model.ErrInvalid
}

// withManualPlanner keeps the selected planner while it is usable. Without
// one, prefer observed sign-ins. A provider without a read-only sign-in check
// can establish its sign-in by completing the requested turn.
func (w *Workspace) withManualPlanner(ctx context.Context, turn bool, run func(*app.MarshalService) error) (*app.MarshalService, string, error) {
	preferred := w.currentMarshalProvider()
	candidates := w.marshalCandidates(ctx)
	var names []string
	ranks := make(map[string]int, len(candidates))
	for _, c := range candidates {
		if !c.canPlan() {
			continue
		}
		names = append(names, c.provider)
		switch {
		case c.provider == preferred:
			ranks[c.provider] = 0
		case w.runtime.ProviderCheckSnapshot(c.provider).Auth.Status == app.AuthStatusSignedIn:
			ranks[c.provider] = 1
		default:
			ranks[c.provider] = 2
		}
	}
	names = plannerRank(names)
	slices.SortStableFunc(names, func(a, b string) int { return ranks[a] - ranks[b] })
	for _, provider := range names {
		settings, err := w.marshalOwnRecord(ctx)
		if err != nil {
			return nil, "", err
		}
		if !settings.Value.ProviderEnabled(provider) {
			continue
		}
		if turn {
			binary, err := project.FindBinary(provider)
			if err != nil {
				continue
			}
			if err := w.preflightProviderAuth(ctx, marshalChatProvider(provider), binary, nil); err != nil {
				if ctx.Err() != nil {
					return nil, "", ctx.Err()
				}
				continue
			}
		}
		service, err := w.marshalServiceForProvider(provider)
		if err != nil {
			return nil, "", err
		}
		if err := run(service); err != nil {
			var disabled *app.ProviderDisabledError
			if turn && ((errors.As(err, &disabled) && disabled.Provider == provider) ||
				app.IsMarshalTurnSignInFailure(err)) {
				continue
			}
			return nil, "", err
		}
		if turn {
			w.runtime.NoteProviderSignedIn(provider, "Manual planning turn")
			w.picker.selectionMu.Lock()
			root := w.providerRoot()
			if root != "" && provider != project.SavedPlanner(root) {
				_ = w.savePlannerProvider(root, provider)
			}
			w.picker.selectionMu.Unlock()
		}
		return service, provider, nil
	}
	return nil, "", errors.New("No enabled provider is ready for Manual planning. Check provider sign-in and limits on the Board.")
}

func (w *Workspace) manualTasksError(err error) error {
	var rejected *app.DraftRejection
	if errors.As(err, &rejected) {
		return plainSentence("Could not save tasks. "+rejected.Reason()+".", err)
	}
	w.mu.RLock()
	cause := RedactContent(err.Error(), w.state.KnownSecrets)
	w.mu.RUnlock()
	return plainSentence("Could not save tasks. "+architectureCause(errors.New(cause)), err)
}

func (w *Workspace) submitManualPlanning(ctx context.Context, e app.CommandEnvelope, stage, text string, taskDigest ...string) (control.ManualPlanningResult, error) {
	// The host runs the stage on this request's context: the command lane's
	// deadline must not end it there either, only the owner's stop (ownerStop).
	submitCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	stop := context.AfterFunc(ctx, ownerStop(ctx, cancel))
	defer stop()
	op := control.ManualPlanning{Stage: stage, Text: text, Source: sourceOfContext(ctx)}
	if stage == "review" || stage == orderedChatStagePrefix+"review" {
		op.ReviewProvider = app.ManualReviewProvider(ctx)
	}
	if len(taskDigest) != 0 {
		op.TaskDigest = taskDigest[0]
	}
	receipt, err := w.executionClient.Submit(submitCtx, control.Command{
		RequestID: e.IdempotencyKey, IdempotencyKey: e.IdempotencyKey, ProjectID: e.ProjectID,
		SessionID: e.SessionID, TargetID: e.TargetID, ExpectedRevision: e.ExpectedVersion,
		Operation: op,
	})
	if err != nil {
		return control.ManualPlanningResult{}, err
	}
	if receipt.State != control.Completed || receipt.ManualPlanning == nil {
		return control.ManualPlanningResult{}, model.ErrUnavailable
	}
	return *receipt.ManualPlanning, nil
}

func (w *Workspace) hostManualPlanning(ctx context.Context, c control.Command, op control.ManualPlanning) (control.ManualPlanningResult, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ctx = w.workers.bind(ctx)
	ctx = context.WithValue(ctx, commandSourceKey{}, op.Source)
	expected := model.GoalContract{Revision: c.ExpectedRevision, SessionID: c.SessionID, ProjectID: c.ProjectID}
	if c.ExpectedRevision > 0 {
		expected.ID = c.TargetID
	}
	var result control.ManualPlanningResult
	var err error
	if op.ReviewProvider != "" {
		if op.Stage != "review" && op.Stage != orderedChatStagePrefix+"review" {
			return result, model.ErrInvalid
		}
		ctx = app.WithManualReviewProvider(app.WithMarshalChatOrder(ctx), op.ReviewProvider)
	}
	switch op.Stage {
	case ownerSequenceStage:
		result.Text, err = w.saveOwnerSequence(ctx, op.Text, c.TargetID)
	case cancelOwnerSequenceStage:
		result.Text, err = w.submitOwnerSequence(ctx, op.Stage, op.Text)
	case orderedChatStagePrefix + "review", orderedChatStagePrefix + "accept-unreviewed", orderedChatStagePrefix + "merge",
		orderedChatStagePrefix + "build", orderedChatStagePrefix + "build.skip-tests", orderedChatStagePrefix + "build.from-scratch":
		stage := strings.TrimPrefix(op.Stage, orderedChatStagePrefix)
		result.RunID = c.TargetID
		// The operator endpoint has already authenticated the owner. Keep
		// the explicit run and task on the host side for this one step.
		ctx = context.WithValue(app.WithMarshalChatMergeOrder(ctx, c.TargetID, op.Text), orderedChatStepKey{}, true)
		ctx = app.WithManualAttemptRequest(ctx, c.RequestID)
		result.Text, err = w.runTargetedManualCommand(ctx, c.TargetID, stage, op.Text, c.ExpectedRevision, op.TaskDigest)
	case "chat:build", "chat:build.skip-tests", "chat:build.from-scratch":
		if !marshal.ManualSafeguardsOptional {
			return result, model.ErrInvalid
		}
		stage := strings.TrimPrefix(op.Stage, manualChatStagePrefix)
		task := op.Text
		started, err := w.startManualBuild(ctx, c.TargetID, task, func(bg context.Context) (string, error) {
			bg = app.WithManualBuildQueue(app.WithMarshalChatOrder(bg), op.TaskDigest, nil)
			return w.runManualRunStage(bg, c.TargetID, c.ExpectedRevision, stage, task)
		}, chatCallWait(ctx, manualBuildStartWait))
		if err != nil {
			return result, err
		}
		result.RunID, result.Text = c.TargetID, manualChatBuildReply(task, started)
	case "retry", "retry.fresh-session":
		args := []string{c.TargetID + "/" + op.Text}
		if op.Stage == "retry.fresh-session" {
			args = append(args, "fresh-session")
		}
		result.Text, err = w.marshalRetry(ctx, args)
		result.RunID = c.TargetID
	case "build", "build.skip-tests", "build.from-scratch", "review", "accept-unreviewed", "merge", "check", "close", "drop":
		result.RunID = c.TargetID
		if op.Stage == "review" {
			ctx = app.WithManualReviewTarget(ctx, op.TaskDigest)
		}
		result.Text, err = w.saveBoardCommand(ctx, c.TargetID, op.Text, op.Stage, false, nil)
		if result.Text == "" && err == nil {
			result.Text, err = w.runManualRunStage(app.WithManualAttemptRequest(ctx, c.RequestID), c.TargetID, c.ExpectedRevision, op.Stage, op.Text)
			var review *app.ManualReviewWait
			if errors.As(err, &review) {
				result.Text, err = w.saveBoardCommand(ctx, c.TargetID, op.Text, op.Stage, false, err)
			}
		}
	case "cancel":
		result.Text, err = w.executeManualCancellation(ctx, expected, c.IdempotencyKey, op.Text)
	default:
		result.Text, err = w.runManualPlanning(ctx, op.Stage, op.Text, c.SessionID, c.TargetID, &expected, &result)
	}
	return result, err
}

func (w *Workspace) manualPlanningVisible() bool {
	manual, _ := w.manualMode(context.Background())
	return manual
}

func (w *Workspace) approveManualPlan(ctx context.Context, expectedRun string, expectedRevision int64, reviewed *app.PlanApprovalSnapshot) (string, error) {
	ctx, err := w.manualOwner(ctx)
	if err != nil {
		return "", err
	}
	m, service, id, provider, err := w.marshalActive(ctx)
	if err != nil {
		return "", err
	}
	if expectedRun != "" && id != expectedRun {
		return "", model.ErrConflict
	}
	runCtx, holder, cancel, err := w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{RunID: id, Kind: "approve", Title: "Approving Manual plan"})
	if err != nil {
		return "", err
	}
	defer m.finishHolder(holder, cancel, false)
	run, err := service.Snapshot(runCtx, id)
	if err != nil {
		return "", err
	}
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return "", app.ErrManualStageRequiresOwner
	}
	snapshot, err := service.PlanApprovalSnapshot(runCtx, id)
	if err != nil {
		return "", err
	}
	if expectedRevision != 0 && expectedRevision != snapshot.Revision || reviewed != nil && *reviewed != snapshot {
		return "", model.ErrConflict
	}
	approved := *service
	approved.ApprovalActor = func(_ context.Context, runID, purpose string) (string, error) {
		if runID != id || purpose != "plan" {
			return "", model.ErrUnauthorized
		}
		return marshalOperator(), nil
	}
	run, err = approved.Approve(runCtx, id, snapshot)
	if err != nil {
		return "", err
	}
	w.marshalPublish(m, id, newMarshalPanel(id, provider, run, "plan approved"))
	return "Plan approval recorded.", nil
}

func (w *Workspace) useManualPlan(ctx context.Context, p plan.ExecutionPlan) (string, error) {
	ctx, err := w.manualOwner(ctx)
	if err != nil {
		return "", err
	}
	runID := fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
	m := w.marshalSession()
	runCtx, holder, cancel, err := w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{RunID: runID, Kind: "use_plan", Title: "Binding approved plan"})
	if err != nil {
		return "", err
	}
	defer m.finishHolder(holder, cancel, false)
	service, provider, _, err := w.marshalService(runCtx, runID)
	if err != nil {
		return "", err
	}
	run, err := service.BindManualApprovedPlan(runCtx, runID, p.ID, p.Version)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.runID, m.service, m.provider, m.amended, m.pending = runID, service, provider, false, nil
	m.approvals = nil
	m.mu.Unlock()
	w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "approved plan bound"))
	return "Approved plan bound to the goal.", nil
}

func manualStageArguments(stage string, args []string) (verb, task string, err error) {
	runWide := stage == "check" || stage == "close"
	switch {
	case runWide && len(args) == 0:
	case !runWide && len(args) == 1:
		task = args[0]
	case stage == "build" && len(args) == 2 && args[1] == "--skip-tests":
		stage, task = "build.skip-tests", args[0]
	case stage == "build" && len(args) == 2 && args[1] == "--from-scratch":
		stage, task = "build.from-scratch", args[0]
	case runWide:
		return "", "", fmt.Errorf("usage: /marshal %s", stage)
	default:
		return "", "", fmt.Errorf("usage: /marshal %s <task>", stage)
	}
	return stage, task, nil
}

func (w *Workspace) manualCommandTarget(ctx context.Context, task string) (string, string, error) {
	if run, name, qualified := strings.Cut(task, "/"); qualified {
		return run, name, nil
	}
	m := w.marshalSession()
	m.mu.Lock()
	id := m.runID
	m.mu.Unlock()
	if id == "" {
		var err error
		id, _, err = w.latestAdmittedMarshalRun(ctx)
		if err != nil {
			return "", "", err
		}
	}
	if task != "" {
		id, task = w.manualTaskTarget(ctx, id, task)
	}
	return id, task, nil
}

// Auto drop names a task of the selected run. Searching past it could select
// the same task ID in an earlier Manual run.
func (w *Workspace) dropCommandTarget(ctx context.Context, task string) (string, string, error) {
	if run, id, qualified := strings.Cut(task, "/"); qualified {
		return run, id, nil
	}
	run, _, err := w.manualCommandTarget(ctx, "")
	if err != nil {
		return "", "", err
	}
	record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), run)
	if err != nil {
		return "", "", err
	}
	if record.Value.Settings.EffectiveWorkMode() == marshal.WorkModeAuto {
		for _, t := range record.Value.Tasks {
			if strings.EqualFold(t.PlanTaskID, task) {
				return run, t.PlanTaskID, nil
			}
		}
		return run, task, nil
	}
	run, task = w.manualTaskTarget(ctx, run, task)
	return run, task, nil
}

func (w *Workspace) manualRunCommand(ctx context.Context, stage string, args []string) (string, error) {
	return w.manualRunCommandFor(ctx, "", stage, args)
}

// A Board key belongs only to the run that offered it, even if the
// selected run changes while the command waits for admission.
func (w *Workspace) manualRunCommandFor(ctx context.Context, expectedRun, stage string, args []string) (string, error) {
	if isAutomaticProposalContext(ctx) {
		return "", app.ErrManualStageRequiresOwner
	}
	stage, task, err := manualStageArguments(stage, args)
	if err != nil {
		return "", err
	}
	target := w.manualCommandTarget
	if stage == "drop" {
		target = w.dropCommandTarget
	}
	id, task, err := target(ctx, task)
	if err != nil {
		return "", err
	}
	if expectedRun != "" && id != expectedRun {
		return "", errPausedRunChanged
	}
	if stage == "merge" {
		if err := app.CheckMarshalChatMergeOrder(ctx, id, task); err != nil {
			return "", err
		}
	}
	finalCheck, bound := ctx.Value(finalCheckContinueKey{}).(finalCheckTarget)
	if bound && finalCheck.runID != id {
		return "", errPausedRunChanged
	}
	if saved, err := w.saveBoardCommand(ctx, id, task, stage, false, nil); saved != "" || err != nil {
		return saved, err
	}
	if marshal.ManualSafeguardsOptional && task != "" && manualBuildStage(stage) && !app.IsMarshalChatOrder(ctx) {
		if saved, ok := w.saveTypedOwnerBuild(ctx, id+"/"+task, stage, ""); ok {
			return saved, nil
		}
	}
	record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), id)
	if err != nil {
		return "", fmt.Errorf("cannot read run %s: %w", id, err)
	}
	if bound {
		run := record.Value
		if run.State != marshal.AwaitingUser || pauseCause(run.Pause) != pauseFinalCheck ||
			finalCheck.pauseBinding != finalCheckPauseBinding(id, run.Pause) {
			return "", errPausedRunChanged
		}
		if err := checkFinalCheckPause(run); err != nil {
			return "", err
		}
	}
	digest := ""
	if stage == "review" {
		i := manualTaskIndex(record.Value, task)
		if i < 0 {
			return "", fmt.Errorf("there is no task %q in this run", task)
		}
		digest = app.TaskCommandDigest(record.Value.Tasks[i])
	}
	if stage == "review" && !app.IsMarshalChatOrder(ctx) {
		if !w.startBackground(context.WithoutCancel(ctx), func(bg context.Context) {
			reply, err := w.runTargetedManualCommand(bg, id, stage, task, record.Revision, digest)
			if err != nil {
				w.recordActivityFrom(bg, "Review of "+task+" stopped. "+manualPlainError(err).Error())
				w.logTUIError("Manual review", err)
				return
			}
			w.recordActivityFrom(bg, reply)
		}) {
			return "", errors.New("the workspace is closing")
		}
		return "Review requested for " + task + ". The Board shows queued reviews and their outcomes.", nil
	}
	chatBuild := marshal.ManualSafeguardsOptional && manualBuildStage(stage) && app.IsMarshalChatOrder(ctx)
	if marshal.ManualSafeguardsOptional && task != "" && app.IsMarshalChatOrder(ctx) {
		w.markChatOrdered(id, task)
	}
	if i := manualTaskIndex(record.Value, task); chatBuild && i >= 0 {
		digest = app.TaskCommandDigest(record.Value.Tasks[i])
	}
	return w.runTargetedManualCommand(ctx, id, stage, task, record.Revision, digest)
}

func (w *Workspace) runTargetedManualCommand(ctx context.Context, id, stage, task string, revision int64, digest string) (string, error) {
	chatBuild := marshal.ManualSafeguardsOptional && manualBuildStage(stage) && app.IsMarshalChatOrder(ctx)
	if w.executionClient != nil && w.executionHost == nil {
		if isOrderedChatStep(ctx) {
			stage = orderedChatStagePrefix + stage
		} else if chatBuild {
			stage = manualChatStagePrefix + stage
		}
		key := uuid.NewString()
		result, err := w.submitManualPlanning(ctx, app.CommandEnvelope{
			ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID, TargetID: id,
			ExpectedVersion: revision, IdempotencyKey: key,
		}, stage, task, digest)
		if err != nil && manualBuildStage(stage) {
			w.noteManualRefusal(id, task, false, err)
		}
		return result.Text, manualPlainError(err)
	}
	ctx, err := w.manualOwner(ctx)
	if err != nil {
		return "", err
	}
	if stage == "review" {
		ctx = app.WithManualReviewTarget(ctx, digest)
	}
	if chatBuild {
		return w.runManualRunStage(app.WithManualBuildQueue(ctx, digest, nil), id, revision, stage, task)
	}
	if _, bound := ctx.Value(finalCheckContinueKey{}).(finalCheckTarget); bound {
		return w.runManualRunStage(ctx, id, revision, stage, task)
	}
	if marshal.ManualSafeguardsOptional && manualBuildStage(stage) && task != "" {
		// A build runs as background work with its own tracking: it does
		// not hold the command lane while its worker works, so a merge,
		// drop, reassign or edit of another task runs at once meanwhile.
		started, err := w.startManualBuild(ctx, id, task, func(bg context.Context) (string, error) {
			return w.runManualStageRetrying(bg, id, revision, stage, task)
		}, manualBuildStartWait)
		if _, step := app.ManualRunBusyStep(err); step != "" {
			if saved, ok := w.saveTypedOwnerBuild(context.WithoutCancel(ctx), id+"/"+task, stage, step); ok {
				return saved, nil
			}
		}
		if err != nil {
			return w.saveBoardCommand(ctx, id, task, stage, false, err)
		}
		if !started {
			return fmt.Sprintf("The build of %s is still starting; its result appears in the Activity and on the Board.", task), nil
		}
		return fmt.Sprintf("A worker is building %s now; its result appears in the Activity and on the Board. Commands for other tasks run meanwhile; %s.", task, manualStopKeyHint), nil
	}
	reply, err := w.runManualStageRetrying(ctx, id, revision, stage, task)
	var review *app.ManualReviewWait
	if errors.As(err, &review) {
		return w.saveBoardCommand(ctx, id, task, stage, false, err)
	}
	return reply, err
}

// runManualStageRetrying runs a Manual stage and, in the default edition,
// gives it again on the run's current revision when another task of the run
// changed it at the same moment (a build handing in, another merge): such a
// change is not the owner's business, so the step does not fail on it. The
// stage itself still checks the task it names.
func (w *Workspace) runManualStageRetrying(ctx context.Context, id string, revision int64, stage, task string) (string, error) {
	reply, err := w.runManualRunStage(ctx, id, revision, stage, task)
	for try := 0; try < 3 && stage != "review" && marshal.ManualSafeguardsOptional && errors.Is(err, model.ErrConflict) && ctx.Err() == nil; try++ {
		record, readErr := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), id)
		if readErr != nil || record.Revision == revision {
			break
		}
		revision = record.Revision
		reply, err = w.runManualRunStage(ctx, id, revision, stage, task)
	}
	return reply, err
}

func (w *Workspace) runManualRunStage(ctx context.Context, id string, revision int64, stage, task string) (string, error) {
	sequenced := app.IsOwnerSequenceTask(ctx)
	m, service, runID, provider, err := w.manualStageService(ctx, id)
	if err != nil {
		return "", err
	}
	if runID != id {
		// Older Manual work remains available by run and task ID.
		if _, err := service.Snapshot(ctx, id); err != nil {
			return "", err
		}
	}
	if marshal.ManualSafeguardsOptional && task != "" && app.IsMarshalChatOrder(ctx) && !sequenced {
		// The owner asked for this in the chat: its result is told there.
		w.markChatOrdered(id, task)
	}
	var runCtx context.Context
	var cancel context.CancelFunc
	keepNativeTurn := false
	if marshal.ManualSafeguardsOptional || stage == "review" {
		// A task review and default-edition Manual functions take no
		// session-wide reservation. Stop and shutdown still reach them.
		if runCtx, cancel, err = w.manualOrderContext(ctx); err != nil {
			return "", err
		}
		done := m.trackDetached(cancel, !manualBuildStage(stage) && stage != "merge" && stage != "accept-unreviewed")
		defer func() {
			done()
			if keepNativeTurn {
				m.mu.Lock()
				m.nativeCancels = append(m.nativeCancels, cancel)
				m.mu.Unlock()
				return
			}
			cancel()
		}()
	} else {
		var holder string
		runCtx, holder, cancel, err = w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{RunID: id, TaskID: task, Kind: stage, Title: "Manual " + stage})
		if err != nil {
			return "", err
		}
		defer func() { m.finishHolder(holder, cancel, keepNativeTurn) }()
	}
	stop := context.AfterFunc(ctx, ownerStop(ctx, cancel))
	defer stop()
	// The operation context has its own cancellation, so carry the runtime
	// owner authority through the same local-control boundary as planning.
	runCtx, err = w.manualOwner(runCtx)
	if err != nil {
		return "", err
	}
	var began atomic.Bool
	stopProgress := func() {}
	if manualBuildStage(stage) {
		track := func() {
			stopProgress = w.trackManualBuild(m, service, id, provider, stage, task)
		}
		chatBuild := marshal.ManualSafeguardsOptional && app.IsMarshalChatOrder(runCtx)
		if !chatBuild {
			track()
		}
		runCtx = app.WithManualBuildHooks(runCtx, func() {
			began.Store(true)
			w.clearManualRefusal(id, task)
			if chatBuild {
				track()
			}
			w.requestRepaint()
		}, func(note string) { w.recordActivityFrom(ctx, note) })
	}
	if stage == "merge" && task != "" && service != nil {
		// The merge runs the task's check first, with no limit in some editions:
		// say so, and that the stop key ends it. The step runs off the UI
		// goroutine (command lane), so the screen stays live meanwhile.
		w.manualBuildsMu.Lock()
		if w.manualMerging == nil {
			w.manualMerging = map[string]int{}
		}
		w.manualMerging[id]++
		w.manualBuildsMu.Unlock()
		defer func() {
			w.manualBuildsMu.Lock()
			if w.manualMerging[id]--; w.manualMerging[id] <= 0 {
				delete(w.manualMerging, id)
			}
			w.manualBuildsMu.Unlock()
		}()
		if run, snapErr := service.Snapshot(context.WithoutCancel(ctx), id); snapErr == nil {
			if i := manualTaskIndex(run, task); i >= 0 && len(run.Tasks[i].Checks) > 0 && run.StandaloneManual() {
				w.marshalPublish(m, id, newMarshalPanel(id, provider, run, "merging "+task+": running your check… ("+manualStopKeyHint+")"))
			}
		}
	}
	if stage == "merge" && task != "" && !sequenced {
		// A refused merge answered on the Board also leaves one line in the
		// chat strip, whoever ordered the task.
		runCtx = app.WithMergeRefusalHook(runCtx, func(line string, original marshal.Task) {
			w.queueChatResult(chatResultLine{run: id, task: task, text: w.redactedLabel(line), at: time.Now(), failed: true, refused: true, attempt: app.MarshalReviewAttempt(original), commit: original.ResultCommit})
		})
	}
	reply, err := w.runtime.ManualRunStage(app.WithManualAttemptObserver(runCtx, w.requestRepaint), service, id, revision, stage, task)
	// Resume any saved order still waiting to start (for example for a slot).
	// A saved review already has a drainer, including during admission retries.
	if !sequenced {
		w.kickDeferredOwnerOrders(id)
	}
	stopProgress()
	if app.IsManualAttemptStopped(err) {
		reply, err = "Manual "+strings.TrimSuffix(strings.TrimSuffix(stage, ".skip-tests"), ".from-scratch")+" stopped.", nil
	}
	if manualBuildStage(stage) {
		reply = w.redactedLabel(reply)
		var review *app.ManualReviewWait
		if err != nil && !errors.Is(err, app.ErrManualRunBusy) && !errors.As(err, &review) {
			if text := w.redactedLabel(err.Error()); text != err.Error() {
				err = plainSentence(text, err)
			}
			// The Board keeps the reason until the task builds again.
			w.noteManualRefusal(id, task, began.Load(), err)
			// A build that ran and failed is reported to the chat as well.
			var failure *app.ManualBuildFailure
			if errors.As(err, &failure) {
				w.noteChatBuildFailed(id, task, buildFailureText(failure.Reason))
			} else if reason, failed := strings.CutPrefix(err.Error(), task+" build failed: "); failed {
				w.noteChatBuildFailed(id, task, reason)
			}
		}
	}
	if run, readErr := service.Snapshot(context.WithoutCancel(ctx), id); readErr == nil {
		keepNativeTurn = w.marshalNativeApprovalWaiting(service, run)
		note := "waiting for a Manual command"
		if stage == "drop" && run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto {
			note = reply
		}
		w.marshalPublish(m, id, newMarshalPanel(id, provider, run, note))
		if err == nil && stage == "drop" && runID == id && recoveredRunContinues(run) &&
			!w.marshalDriving(id) && run.CommandFence == "" {
			if _, resumeErr := w.marshalResume(ctx); resumeErr != nil {
				w.recordActivityFrom(ctx, "The run could not continue after the drop. "+resumeErr.Error())
			}
		}
		w.deliverApprovalNotices(context.WithoutCancel(ctx), id)
	}
	if runID != id {
		if err != nil {
			err = fmt.Errorf("task %s in run %s: %w", task, id, err)
		} else {
			reply = fmt.Sprintf("Run %s: %s", id, reply)
		}
	}
	return reply, manualPlainError(err)
}

func (w *Workspace) manualStageService(ctx context.Context, id string) (*marshalSession, *app.MarshalService, string, string, error) {
	m, service, current, provider, err := w.marshalActive(ctx)
	if err == nil || !isOrderedChatStep(ctx) || errors.Is(err, errPausedRunChanged) {
		return m, service, current, provider, err
	}
	// The order already binds a stored run. Failure to recover the selected
	// run must not prevent the runtime from checking this specific target.
	service, provider, _, err = w.marshalService(ctx, id)
	return m, service, id, provider, err
}

// workModeChanged follows a saved work-mode change, whichever surface made
// it (terminal, Web Board, another process): a chat held for the first
// choice starts now, briefed for it, and a chat that was already running
// restarts with the new mode's briefing. It runs off the caller's loop.
func (w *Workspace) workModeChanged(mode string) {
	w.mu.Lock()
	ready := w.setWorkModeLocked(mode)
	w.mu.Unlock()
	w.rebriefWorkMode(mode, ready)
}

func (w *Workspace) setWorkModeLocked(mode string) chan struct{} {
	ready := make(chan struct{})
	w.chatBinding.mu.Lock()
	w.chatBinding.modeReady = ready
	w.chatBinding.mu.Unlock()
	w.boardSettings.workMode, w.boardSettings.chooseWorkMode = mode, false
	w.boardSettings.generation++
	w.manualModeSeen.Store(mode == string(marshal.WorkModeManual))
	return ready
}

func (w *Workspace) rebriefWorkMode(mode string, ready chan struct{}) {
	w.requestRepaint()
	if !w.startBackground(context.Background(), func(ctx context.Context) {
		defer close(ready)
		// Only a chat that ran before the change is restarted; the held
		// launch released below already starts with the new briefing. The
		// chat is looked at under the launch lock, so a launch in flight
		// (which read the old mode) registers first and is restarted too.
		w.chatBinding.launchMu.Lock()
		tmuxLive, nativeLive := w.liveMarshalChat()
		w.chatBinding.launchMu.Unlock()
		// A newer choice or a new attachment may have superseded this
		// launch while it waited for the old chat to register.
		w.mu.RLock()
		w.chatBinding.mu.Lock()
		current := w.chatBinding.modeReady == ready && w.boardSettings.workMode == mode
		w.chatBinding.mu.Unlock()
		w.mu.RUnlock()
		if !current {
			return
		}
		w.releaseWorkModeHold()
		if tmuxLive || nativeLive {
			w.rebriefMarshalChatForMode(ctx, mode, tmuxLive)
		}
	}) {
		close(ready)
	}
}

// liveMarshalChat reports a provider-terminal chat whose pane may still run
// (any state but finished or failed, so also one whose MCP is unavailable
// or that is restarting) and a running docked chat.
func (w *Workspace) liveMarshalChat() (tmuxLive, nativeLive bool) {
	w.tmuxMu.Lock()
	agent := w.tmuxActiveWins["marshal-chat"]
	tmuxLive = agent != nil && agent.paneID != "" && !marshalChatStateEnded(agent.state)
	w.tmuxMu.Unlock()
	return tmuxLive, w.nativeChatActive()
}

func marshalChatStateEnded(state string) bool {
	return state == "done" || state == "failed" || state == "completed"
}

// retireChatForMode is the fail-closed end of a work-mode restart that
// could not stop the old chat: when the new mode confines the chat, the old
// (free) chat gets no more turns (sayPane skips a failed chat) and the
// plan-only guard watches its writes, until it is started again.
func (w *Workspace) retireChatForMode(ctx context.Context, provider string, cause error) {
	if w.manualChatFree(ctx) {
		w.RecordActivity("The Marshal chat keeps its earlier briefing until it restarts: " + cause.Error())
		return
	}
	w.tmuxMu.Lock()
	if a := w.tmuxActiveWins["marshal-chat"]; a != nil {
		a.state = "failed"
	}
	w.tmuxMu.Unlock()
	w.guard.mu.Lock()
	w.guard.marshalWrites = marshalWritesUnblocked
	w.guard.mu.Unlock()
	w.RecordActivity("The Marshal chat could not be restarted confined for the new work mode, so it gets no more messages until it starts again (press Enter on the Board): " + cause.Error())
}

// rebriefMarshalChatForMode restarts a running Marshal chat the way a
// provider switch does, so everything the chat's start decides by the work
// mode (its protocol, and the Auto draft watcher) is decided again. The
// chat learns the mode from its setup, never from a message in the owner's
// chat.
func (w *Workspace) rebriefMarshalChatForMode(ctx context.Context, mode string, tmuxChat bool) {
	m := w.marshalSession()
	if tmuxChat {
		w.tmuxMu.Lock()
		chat := copyAgentLocked(w.tmuxActiveWins["marshal-chat"])
		w.tmuxMu.Unlock()
		if chat == nil {
			return
		}
		// Join the chat's monitor before closing the pane, so recovery
		// cannot respawn it with the old briefing.
		if chat.cancel != nil {
			chat.cancel()
		}
		if chat.doneChan != nil {
			select {
			case <-chat.doneChan:
			case <-ctx.Done():
				w.retireChatForMode(context.WithoutCancel(ctx), chat.provider, ctx.Err())
				return
			}
		}
		if err := tmux.KillPane(ctx, chat.paneID); err != nil {
			w.retireChatForMode(context.WithoutCancel(ctx), chat.provider, err)
			return
		}
		w.tmuxMu.Lock()
		delete(w.tmuxActiveWins, "marshal-chat")
		w.tmuxMu.Unlock()
		chat.briefingDir.remove()
	} else {
		w.stopNativeChat()
	}
	m.mu.Lock()
	cancel, done := m.draftCancel, m.draftDone
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return
		}
	}
	var err error
	if tmuxChat {
		_, err = w.marshalChat(context.WithValue(ctx, tmuxBackgroundLaunchKey{}, true))
	} else {
		err = w.ensureMarshalChat(ctx)
	}
	if err != nil {
		w.logTUIError("restart the Marshal chat for the work mode", err)
		w.RecordActivity("The Marshal chat opens with the " + mode + " mode briefing when you press Enter: " + err.Error())
		return
	}
	w.RecordActivity("The Marshal chat restarted with the " + mode + " mode briefing.")
}

func (w *Workspace) manualTaskTarget(ctx context.Context, current, task string) (string, string) {
	if run, id, qualified := strings.Cut(task, "/"); qualified {
		return run, id
	}
	if run, ok := w.manualTaskRun(ctx, current, task); ok {
		return run, task
	}
	return current, task
}

// manualTaskRun is the run holding task: current when it has the task,
// otherwise the project's open Manual run that does, else its latest closed
// one (a merge asked again there only says it is delivered).
func (w *Workspace) manualTaskRun(ctx context.Context, current, task string) (string, bool) {
	runs, err := w.store.MarshalRuns(ctx, w.runtime.ProjectID())
	if err != nil {
		return "", false
	}
	plain := make(map[string]marshal.Run, len(runs))
	for id, record := range runs {
		plain[id] = record.Value
	}
	return pickTaskRun(plain, current, task)
}

func pickTaskRun(runs map[string]marshal.Run, current, task string) (string, bool) {
	has := func(run marshal.Run) bool {
		for _, t := range run.Tasks {
			if t.PlanTaskID == task {
				return true
			}
		}
		return false
	}
	if run, ok := runs[current]; ok && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && has(run) {
		return current, true
	}
	found, open := "", false
	for id, run := range runs {
		if !has(run) || run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
			continue
		}
		isOpen := run.State != marshal.Closed
		if found == "" || isOpen && !open || isOpen == open && id > found {
			found, open = id, isOpen
		}
	}
	return found, found != ""
}

func (w *Workspace) executeManualCancellation(ctx context.Context, goal model.GoalContract, key, reason string) (string, error) {
	current, err := w.manualGoal(ctx)
	if errors.Is(err, model.ErrGoalNotFound) {
		return "", model.ErrGoalConflict
	}
	if err != nil {
		return "", err
	}
	if current.ID != goal.ID || current.Revision != goal.Revision || current.SessionID != goal.SessionID {
		return "", model.ErrGoalConflict
	}
	result, err := w.runtime.CommandCancelGoal(ctx, app.CommandEnvelope{
		ProjectID: goal.ProjectID, SessionID: goal.SessionID, TargetID: goal.ID,
		ExpectedVersion: goal.Revision, IdempotencyKey: key,
	}, reason)
	if err != nil {
		return "", err
	}
	w.mu.Lock()
	w.state.Goal = result.Goal
	w.mu.Unlock()
	w.requestRepaint()
	return "The goal was cancelled.", nil
}
