package tui

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func (w *Workspace) webManualCapabilities(ctx context.Context) []webboard.SettingCapability {
	if _, err := w.manualOwner(ctx); err != nil {
		return nil
	}
	return w.manualSteps(ctx)
}

// manualSteps reads which Manual steps the project's state allows now. It gives
// no right to take one: a window attached to a host can read them as well, and
// the command that takes the step has its own admission.
func (w *Workspace) manualSteps(ctx context.Context) []webboard.SettingCapability {
	caps := w.webDropCapabilities(ctx)
	if manual, err := w.manualMode(ctx); err != nil || !manual {
		return caps
	}
	goal, err := w.manualGoal(ctx)
	if err != nil && !errors.Is(err, model.ErrGoalNotFound) {
		return caps
	}
	target := webboard.Target{Kind: "goal", ID: goal.ID}
	if goal.ID == "" {
		target = webboard.Target{Kind: "project", ID: w.runtime.ProjectID()}
	}
	binding := webBindingHash(w.sessionID, goal.ID, fmt.Sprint(goal.Revision))
	add := func(op string) {
		caps = append(caps, webboard.SettingCapability{Op: "manual/" + op, Target: target, Revision: goal.Revision, AttemptID: binding})
	}
	if _, digest := w.runtime.AcceptedArchitecture(ctx); digest == "" {
		add("architecture")
	}
	if goal.ID == "" {
		add("goal")
	} else {
		boundGoal := store.ManualGoalBinding{ID: goal.ID, Revision: goal.Revision, Session: goal.SessionID}
		if notes, _ := w.store.ManualPlanNotes(ctx, w.runtime.ProjectID(), boundGoal); notes.Requirements == "" {
			add("plan")
		}
		p, err := w.store.GetActivePlan(ctx, projectid.ID(w.runtime.ProjectIdentity()))
		hasTaskPlan := p.Goal.GoalID == goal.ID && p.Goal.Revision == goal.Revision &&
			(p.State == plan.StateReady || p.State == plan.StateApproved)
		if errors.Is(err, plan.ErrPlanNotFound) || err == nil && !hasTaskPlan {
			add("tasks")
			if marshalDraftReady(w.runtime.ProjectRoot()) {
				add("tasks.import")
			}
		}
		if err == nil && p.State == plan.StateApproved && p.Goal.Matches(goal) && len(p.Routes) > 0 {
			add("use-plan")
			caps[len(caps)-1].AttemptID = webBindingHash(binding, p.ID, fmt.Sprint(p.Version))
		}
		m := w.marshalSession()
		m.mu.Lock()
		runID := m.runID
		m.mu.Unlock()
		if record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), runID); err == nil && record.Value.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
			run := record.Value
			if p, err := w.store.GetPlan(ctx, run.PlanID, run.PlanVersion); err == nil && p.Goal.Matches(goal) {
				addRun := func(stage, task string) {
					attempt := webBindingHash(binding, p.ID, fmt.Sprint(p.Version), task)
					if i := manualTaskIndex(run, task); i >= 0 && run.StandaloneManual() {
						attempt = w.webTaskBinding(runID, run.Tasks[i])
					}
					caps = append(caps, webboard.SettingCapability{Op: "manual/" + stage, Target: webboard.Target{Kind: "run", ID: runID},
						TaskID: task, Revision: record.Revision, RunID: runID, AttemptID: attempt})
				}
				addMerge := func(task marshal.Task, legacy bool) {
					option, err := app.ReadManualCheckedMerge(ctx, w.store, runID, task)
					if err != nil || option.Attempt == 0 && !legacy {
						return
					}
					addRun("merge", task.PlanTaskID)
					caps[len(caps)-1].Warning = option.Warning
				}
				addBuild := func(stage string, task marshal.Task) {
					addRun(stage, task.PlanTaskID)
					modelName, effort := task.WorkerModelEffort()
					if route := p.Routes[task.PlanTaskID]; modelName == "" && marshal.WorkerProviderID(route.Provider) == marshal.WorkerProviderID(task.Worker) {
						modelName = route.Model
					}
					caps[len(caps)-1].Worker = marshal.WorkerWords(task.Worker, modelName, effort)
				}
				switch run.State {
				case marshal.Drafting:
					addRun("approve", "")
					if marshal.ManualSafeguardsOptional && p.RequiredProjectContract == nil {
						for _, task := range run.Tasks {
							if task.State == marshal.Queued && len(task.DependsOn) == 0 {
								addBuild("build", task)
							}
						}
					}
				case marshal.Approved, marshal.Dispatching, marshal.Reviewing, marshal.Merging:
					if run.Operation == nil && !w.manualBuildRunning(runID) {
						for _, task := range run.Tasks {
							legacyMerge := (task.State == marshal.Accepted || marshal.ManualSafeguardsOptional && task.State == marshal.HandedIn) &&
								task.CheckMergeRefusedLine() == "" && task.DoesNotCompile() == ""
							addMerge(task, legacyMerge)
							switch task.State {
							case marshal.Queued, marshal.Returned, marshal.Reassigned:
								addBuild("build", task)
								if task.ResultCommit != "" || task.FailedAttemptCommit != "" || task.KeptWork != "" || task.RebuildSeed != nil {
									addBuild("build.from-scratch", task)
								}
								if marshal.ManualSafeguardsOptional {
									addBuild("build.skip-tests", task)
								}
							case marshal.HandedIn:
								addRun("review", task.PlanTaskID)
								caps[len(caps)-1].AttemptID = app.TaskCommandDigest(task)
								if marshal.ManualSafeguardsOptional {
									addBuild("build", task)
									addBuild("build.from-scratch", task)
									addRun("accept-unreviewed", task.PlanTaskID)
								}
							}
						}
					}
				case marshal.AwaitingUser:
					if run.Operation == nil && run.Pause != nil {
						for _, task := range run.Tasks {
							if run.Pause.ResolvesWithOwnerMerge(task.PlanTaskID) {
								addMerge(task, false)
							}
						}
					}
					if task := app.ManualReviewPauseTask(run); task != "" {
						addRun("accept-unreviewed", task)
					}
					if run.FinalCheckOverride() != nil {
						// The final check was the owner's choice: they can run
						// it again or deliver the result as it is.
						if !run.Pause.SafetyDecision() {
							addRun("check", "")
						}
						addRun("close", "")
					}
				case marshal.Verifying:
					if run.Operation == nil {
						addRun("check", "")
						if marshal.ManualSafeguardsOptional || run.ManualVerificationCommit != "" {
							addRun("close", "")
						}
					}
				}
			}
		}
	}
	return caps
}

func (w *Workspace) webDropCapabilities(ctx context.Context) []webboard.SettingCapability {
	m := w.marshalSession()
	m.mu.Lock()
	runID := m.runID
	m.mu.Unlock()
	record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), runID)
	if err != nil || record.Value.State == marshal.Closed || record.Value.Operation != nil {
		return nil
	}
	run := record.Value
	var caps []webboard.SettingCapability
	for _, task := range run.Tasks {
		if !marshal.OwnerDropAllowed(run, task) || run.StandaloneManual() && task.State == marshal.Dispatched {
			continue
		}
		caps = append(caps, webboard.SettingCapability{Op: "manual/drop", Target: webboard.Target{Kind: "run", ID: runID},
			TaskID: task.PlanTaskID, Revision: record.Revision, RunID: runID,
			AttemptID: w.webTaskBinding(runID, task)})
	}
	return caps
}

// webTaskBinding names one task exactly as the page shows it.
func (w *Workspace) webTaskBinding(runID string, task marshal.Task) string {
	return webBindingHash(w.sessionID, runID, app.TaskCommandDigest(task))
}

// webTaskDigest is the digest of the task a press was given for, or "" when
// the press is not bound to one task: it then stands for the whole run as shown.
func (w *Workspace) webTaskDigest(ctx context.Context, i store.WebIntent, taskID string) string {
	record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), i.RunID)
	if err != nil {
		return ""
	}
	n := manualTaskIndex(record.Value, taskID)
	if n < 0 || w.webTaskBinding(i.RunID, record.Value.Tasks[n]) != i.AttemptID {
		return ""
	}
	return app.TaskCommandDigest(record.Value.Tasks[n])
}

func (w *Workspace) webManualCommand(i store.WebIntent, payload webboard.SettingPayload) (func() webboard.Result, webboard.Result) {
	ctx := w.workers.context()
	var taskID string
	eligible := func() bool {
		for _, c := range w.webManualCapabilities(ctx) {
			if c.Op == i.Op && c.Target.Kind == i.TargetKind && c.Target.ID == i.Key &&
				c.RunID == i.RunID && c.AttemptID == i.AttemptID &&
				(i.Op == "manual/review" || c.Revision == i.Revision || c.TaskID != "" && w.webTaskDigest(ctx, i, c.TaskID) != "") {
				taskID = c.TaskID
				return true
			}
		}
		return false
	}
	if !eligible() {
		return nil, refused("The goal, plan or selected run changed.")
	}
	// A press for one task stays valid while other tasks of the run move: the
	// stage checks the task itself.
	taskDigest := ""
	if i.TargetKind == "run" && i.Op != "manual/review" && taskID != "" {
		taskDigest = w.webTaskDigest(ctx, i, taskID)
	}
	var goal model.GoalContract
	if i.Op != "manual/drop" {
		var err error
		goal, err = w.manualGoal(ctx)
		if err != nil && !errors.Is(err, model.ErrGoalNotFound) {
			return nil, refusedErr(err)
		}
		if goal.ID != "" && i.TargetKind != "run" && (goal.ID != i.Key || goal.Revision != i.Revision) ||
			goal.ID == "" && i.TargetKind != "project" {
			return nil, refused("The selected goal changed.")
		}
	}

	st := w.store
	webMessagesInFlight.Store(i.RequestID, true)
	if err := st.StartWebRequest(ctx, i, i.AttemptID); err != nil {
		webMessagesInFlight.Delete(i.RequestID)
		return nil, refused("The Manual planning request could not be recorded.")
	}
	return func() webboard.Result {
		ctx := context.WithValue(ctx, commandSourceKey{}, commandSourceWeb)
		if !w.startBackground(ctx, func(ctx context.Context) {
			defer webMessagesInFlight.Delete(i.RequestID)
			var text string
			var err error
			switch {
			case i.Op != "manual/review" && taskDigest == "" && !eligible():
				err = model.ErrGoalConflict
			case i.Op == "manual/use-plan":
				p, readErr := w.store.GetActivePlan(ctx, projectid.ID(w.runtime.ProjectIdentity()))
				binding := webBindingHash(webBindingHash(w.sessionID, goal.ID, fmt.Sprint(goal.Revision)), p.ID, fmt.Sprint(p.Version))
				if readErr != nil || binding != i.AttemptID {
					err = plan.ErrPlanConflict
				} else {
					text, err = w.useManualPlan(ctx, p)
				}
			case i.Op == "manual/approve":
				text, err = w.approveManualPlan(ctx, i.RunID, i.Revision, nil)
				if err == nil {
					line := "The owner approved the plan " + commandSourceWeb + "."
					w.RecordActivity(line)
					w.recordChatEvents(line)
				}
			case i.TargetKind == "run":
				stage := strings.TrimPrefix(i.Op, "manual/")
				ctx = context.WithValue(ctx, commandSourceKey{}, commandSourceWeb)
				if stage == "review" {
					ctx = app.WithManualReviewTarget(ctx, i.AttemptID)
				} else {
					ctx = app.WithManualTaskTarget(ctx, taskDigest)
				}
				command := "/marshal " + stage + " " + taskID
				switch stage {
				case "build.skip-tests":
					command = "/marshal build " + taskID + " --skip-tests"
				case "build.from-scratch":
					command = "/marshal build " + taskID + " --from-scratch"
				}
				w.recordWebTaskStart(command)
				if text, err = w.saveBoardCommand(ctx, i.RunID, taskID, stage, false, nil); text != "" || err != nil {
					break
				}
				if marshal.ManualSafeguardsOptional && manualBuildStage(stage) {
					if saved, ok := w.saveTypedOwnerBuild(ctx, i.RunID+"/"+taskID, stage, ""); ok {
						text = saved
						break
					}
				}
				text, err = w.runManualRunStage(app.WithManualAttemptRequest(ctx, i.RequestID), i.RunID, i.Revision, stage, taskID)
				var review *app.ManualReviewWait
				if errors.As(err, &review) {
					text, err = w.saveBoardCommand(ctx, i.RunID, taskID, stage, false, err)
				}
				if _, step := app.ManualRunBusyStep(err); step != "" && manualBuildStage(stage) {
					if saved, ok := w.saveTypedOwnerBuild(context.WithoutCancel(ctx), i.RunID+"/"+taskID, stage, step); ok {
						text, err = saved, nil
					}
				}
			default:
				stage, input := strings.TrimPrefix(i.Op, "manual/"), payload.Text
				if stage == "tasks.import" {
					stage, input = "tasks", "import"
				}
				text, err = w.manualPlanningCommand(ctx, stage, input, &goal)
			}
			status := "applied"
			if err != nil {
				status, text = "refused", providerDiagnostic(err.Error(), w.GetUIState().KnownSecrets)
			}
			code := status
			if i.Op == "manual/architecture" && err == nil {
				code = "manual-architecture-ready"
			}
			text = webManualResult(i.Op, text)
			text = RedactContent(text, w.GetUIState().KnownSecrets)
			if err != nil {
				w.recordBoardCommandFailure(text)
			} else if i.TargetKind != "run" && text != "" {
				w.RecordActivity(firstLine(text))
			}
			_ = st.FinishWebRequest(context.WithoutCancel(ctx), i, store.WebReceipt{RequestID: i.RequestID, Status: status,
				Code: code, Revision: i.Revision, Result: text})
			w.requestRepaint()
		}) {
			webMessagesInFlight.Delete(i.RequestID)
			return refused("The Board is closing.")
		}
		return webboard.Result{Status: "started"}
	}, webboard.Result{Status: "started"}
}

// webStopManualAttempt uses the attempt bound in the owner's Web capability.
func (w *Workspace) webStopManualAttempt(i store.WebIntent) webboard.Result {
	ctx := context.Background()
	if err := w.store.StartWebRequest(ctx, i, i.AttemptID); err != nil {
		return refusedErr(err)
	}
	err := w.stopManualAttempt(ctx, i.RunID, i.AttemptID)
	status, text := "applied", "Stop requested for this attempt."
	if err != nil {
		status, text = "refused", providerDiagnostic(err.Error(), w.GetUIState().KnownSecrets)
	}
	if err := w.store.FinishWebRequest(ctx, i, store.WebReceipt{RequestID: i.RequestID, Status: status, Code: status, Result: text}); err != nil {
		return refusedErr(err)
	}
	w.requestRepaint()
	if err != nil {
		return refused(text)
	}
	return webboard.Result{Status: "done", Text: text}
}

var manualTerminalHint = regexp.MustCompile(` \(ask the Marshal to [^()\n]+, or type /marshal [^()\n]+ on the Board\)`)

func webManualResult(op, text string) string {
	switch op {
	case "manual/goal":
		if text == "Goal saved. Use /marshal plan to draft requirements and design." {
			return "Goal saved."
		}
	case "manual/tasks", "manual/tasks.import":
		if text == "Tasks saved for the active goal. Use /marshal approve to record approval." {
			return "Tasks saved. Choose Approve plan to record approval."
		}
	}
	return manualTerminalHint.ReplaceAllString(text, "")
}
