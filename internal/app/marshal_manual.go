package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/store"
)

var ErrManualStageRequiresOwner = errors.New("Manual work mode requires an explicit owner command for each stage")

// ErrManualChatProposal refuses an Auto pipeline proposal from the Manual
// chat and names the Manual way to act on the owner's order.
// The text is per edition (manualChatProposalRefusal).
var ErrManualChatProposal = errors.New(manualChatProposalRefusal)

func (r *Runtime) ManualWorkMode(ctx context.Context) (bool, error) {
	if r == nil || r.store == nil {
		return false, nil
	}
	settings, err := r.store.GetMarshalSettings(ctx, r.ProjectID())
	return settings.Value.EffectiveWorkMode() == marshal.WorkModeManual, err
}

// ManualProposalAllowed leaves informational chat available in Manual mode.
func ManualProposalAllowed(action string) bool {
	switch action {
	case "ask", "read", "continue", "memory", "setting", "harness-verify", "intake", "permission":
		return true
	}
	return false
}

func (r *Runtime) requireManualPlanningOwner(ctx context.Context) (string, error) {
	actor, err := r.requireLocalLifecycleOwner(ctx)
	if err != nil {
		return "", err
	}
	manual, err := r.ManualWorkMode(ctx)
	if err == nil && !manual {
		err = marshal.ErrManualWorkModeUnavailable
	}
	return actor, err
}

func (r *Runtime) requireLocalLifecycleOwner(ctx context.Context) (string, error) {
	owner, ok := auth.LocalFromContext(ctx)
	if !ok || ctx.Value(localControlKey{}) != r || owner.ProjectID() != r.ProjectIdentity() || !r.IsLifecycleOwner() {
		return "", model.ErrUnauthorized
	}
	return owner.ID(), nil
}

// ManualGoal is shared by both Boards, including before any run exists.
func (r *Runtime) ManualGoal(ctx context.Context) (model.GoalContract, error) {
	return r.store.ActiveManualGoal(ctx, r.ProjectID(), r.ProjectIdentity())
}

func manualGoalBinding(goal model.GoalContract) store.ManualGoalBinding {
	return store.ManualGoalBinding{ID: goal.ID, Session: goal.SessionID, Revision: goal.Revision, ProjectID: goal.ProjectID}
}

func (r *Runtime) manualPlanningInput(ctx context.Context, goal model.GoalContract) (manualPlanningInput, error) {
	if _, err := r.requireManualPlanningOwner(ctx); err != nil {
		return manualPlanningInput{}, err
	}
	binding := manualGoalBinding(goal)
	if goal.ProjectID != r.ProjectIdentity() {
		return manualPlanningInput{}, model.ErrUnauthorized
	}
	if err := r.store.CheckManualGoal(ctx, r.ProjectID(), binding); err != nil {
		return manualPlanningInput{}, err
	}
	// Use the canonical fields even when the caller only supplied a binding.
	current, err := r.store.GetGoalContract(ctx, goal.ID, goal.Revision)
	if err != nil {
		return manualPlanningInput{}, err
	}
	notes, err := r.store.ManualPlanNotes(ctx, r.ProjectID(), binding)
	return manualPlanningInput{Goal: current, Notes: notes}, err
}

// ManualPlan performs one requirements and design turn for the exact goal revision.
func (r *Runtime) ManualPlan(ctx context.Context, s *MarshalService, goal model.GoalContract) (store.ManualPlanNotes, error) {
	input, err := r.manualPlanningInput(ctx, goal)
	if err != nil {
		return store.ManualPlanNotes{}, err
	}
	planner, ok := s.Model.(interface {
		DraftManualPlan(context.Context, manualPlanningInput) (store.ManualPlanNotes, error)
	})
	if !ok || s.runtime != r {
		return store.ManualPlanNotes{}, model.ErrUnavailable
	}
	notes, err := planner.DraftManualPlan(ctx, input)
	if err != nil {
		return store.ManualPlanNotes{}, err
	}
	if strings.TrimSpace(notes.Requirements) == "" || strings.TrimSpace(notes.Design) == "" || len(notes.Requirements)+len(notes.Design) > 64<<10 {
		return store.ManualPlanNotes{}, errors.New("Manual plan needs requirements and design notes within 64 KiB")
	}
	actor, err := r.requireManualPlanningOwner(ctx)
	if err != nil {
		return store.ManualPlanNotes{}, err
	}
	id, err := model.NewID("manual-plan-")
	if err != nil {
		return store.ManualPlanNotes{}, err
	}
	event := model.Event{ID: id, Timestamp: s.clock()}
	return notes, r.store.SaveManualPlanNotes(ctx, r.ProjectID(), manualGoalBinding(goal), event, actor, notes)
}

// ManualTasks is the sole admission for a generated or owner-imported task draft.
// Persistence rechecks the binding in the same transaction as the plan and run.
func (r *Runtime) ManualTasks(ctx context.Context, s *MarshalService, runID string, goal model.GoalContract, request string, data []byte) (string, marshal.Run, error) {
	input, err := r.manualPlanningInput(ctx, goal)
	if err != nil {
		return "", marshal.Run{}, err
	}
	if s.runtime != r {
		return "", marshal.Run{}, model.ErrUnauthorized
	}
	binding := manualGoalBinding(goal)
	outcome := input.Goal.DesiredOutcome
	if marshal.ManualSafeguardsOptional && request != "" {
		input.TaskRequest = request
		outcome = request
	}
	named, explicit := explicitGoalWorker(input.TaskRequest)
	if !explicit {
		named, _ = workerNamedInGoal(input.Goal)
	}
	if named.Provider != "" {
		input.worker, err = r.checkGoalWorker(ctx, s, named, marshal.Native)
		if err != nil {
			return "", marshal.Run{}, err
		}
	}
	var draft MarshalDraft
	if data != nil {
		draft, err = s.draftFromProposal(ctx, data, s.ModelProvider, input.worker, binding)
	} else if planner, ok := s.Model.(interface {
		DraftManualTasks(context.Context, manualPlanningInput) (MarshalDraft, error)
	}); ok {
		input.Architecture, err = r.manualAcceptedArchitecture(goal)
		if err == nil {
			draft, err = planner.DraftManualTasks(ctx, input)
		}
	} else {
		err = model.ErrUnavailable
	}
	if err != nil {
		return "", marshal.Run{}, err
	}
	if input.worker != nil {
		bindGoalWorker(draft.Tasks, input.worker)
	}
	keepOwnerOnlyModels(&draft, input.TaskRequest, goal.DesiredOutcome, goal.OriginalRequest)
	draft.Plan.Goal = plan.BindGoal(input.Goal)
	settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil {
		return "", marshal.Run{}, err
	}
	moves, err := r.moveLimitedManualWorkers(&draft, settings.Value.ProviderEnabled)
	if err != nil {
		return "", marshal.Run{}, err
	}
	if len(moves) > 0 && s.RecordActivity != nil {
		s.RecordActivity("tasks moved off a provider that cannot take them: " + strings.Join(moves, "; "))
	}
	for i := range draft.Tasks {
		if worker := draft.Tasks[i].Worker; !settings.Value.ProviderEnabled(worker) {
			return "", marshal.Run{}, &ProviderDisabledError{Provider: worker}
		}
		if draft.Tasks[i].Mode != marshal.Governed || !s.requiresCanonicalGovernedApproval() {
			continue
		}
		if !marshal.ManualSafeguardsOptional {
			return "", marshal.Run{}, errors.New("this execution path needs a canonical project contract and approved plan; bind it with /marshal use-plan")
		}
		draft.Tasks[i].Mode = marshal.Native
	}
	existing, err := s.Store.ManualGoalRun(ctx, s.ProjectID, binding)
	if err == nil {
		writer := s.runWriter(existing)
		if err := waitManualPlanWriter(ctx, &writer.mu); err != nil {
			return "", marshal.Run{}, err
		}
		defer writer.mu.Unlock()
		run, revision, err := s.load(ctx, existing)
		if err != nil {
			return "", run, err
		}
		if err := manualRunBranchCheck(ctx, s, existing, run); err != nil {
			return "", run, err
		}
		run, err = s.saveManualTaskDraft(ctx, existing, run, revision, draft, "owner saved tasks")
		if err != nil {
			return existing, run, err
		}
		// Nothing is dropped implicitly: tasks the new list leaves out stay
		// queued, and the owner is told which and how to drop one.
		if left := manualTasksLeftOut(run, draft); len(left) > 0 && s.RecordActivity != nil {
			s.RecordActivity("the new task list leaves out " + strings.Join(left, ", ") + "; they stay queued. To " + DropTaskHint)
		}
		s.recordManualWorkerNotes(draft)
		return existing, run, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", marshal.Run{}, err
	}
	run, err := s.startPlanningFromDraft(ctx, runID, outcome, draft, settings.Value.Budget, &binding)
	if err == nil {
		s.recordManualWorkerNotes(draft)
	}
	return runID, run, err
}

func (s *MarshalService) recordManualWorkerNotes(draft MarshalDraft) {
	if s.RecordActivity != nil {
		for _, note := range draft.workerNotes {
			s.RecordActivity(note)
		}
	}
}

// ManualArchitecture opens the goal revision's review, or a project review
// when no goal is active. An accepted review is
// reopened read-only. Browser acceptance uses the review's existing writer.
func (r *Runtime) ManualArchitecture(ctx context.Context, s *MarshalService, goal model.GoalContract, hooks ArchitectureReviewHooks) (*ArchitectureReviewSession, error) {
	var prompt string
	if goal.ID != "" {
		input, err := r.manualPlanningInput(ctx, goal)
		if err != nil {
			return nil, err
		}
		prompt = input.prompt()
	} else if _, err := r.requireManualPlanningOwner(ctx); err != nil {
		return nil, err
	}
	if s.runtime != r {
		return nil, model.ErrUnauthorized
	}
	cli, ok := s.Model.(*MarshalCLI)
	if !ok {
		return nil, model.ErrUnavailable
	}
	reviewModel := *cli
	reviewModel.manualPlanning, reviewModel.ConversationID = true, ""
	reviewModel.ProjectContext = r.MarshalArchitectureDiscoveryContext
	hooks.manualReview = true
	if goal.ID == "" {
		return r.startArchitectureReview(ctx, &reviewModel, "", hooks)
	}
	binding := manualGoalBinding(goal)
	hooks.manualGoal = &binding
	hooks.BeforeAccept = func(ctx context.Context, _ json.RawMessage) error {
		err := r.store.CheckManualGoal(ctx, r.ProjectID(), binding)
		if marshal.ManualSafeguardsOptional && errors.Is(err, model.ErrGoalConflict) {
			return &manualArchitectureGoalChanged{cause: err}
		}
		return err
	}
	return r.startArchitectureReview(ctx, &reviewModel, prompt, hooks)
}

type manualArchitectureGoalChanged struct{ cause error }

func (e *manualArchitectureGoalChanged) Error() string {
	return "this draft's goal is no longer current. Run /marshal architecture for a fresh draft."
}

func (e *manualArchitectureGoalChanged) Unwrap() error { return e.cause }

func manualArchitectureKey(goal store.ManualGoalBinding) string {
	return fmt.Sprintf("manual-%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%d", goal.ID, goal.Revision))))
}

func (r *Runtime) manualAcceptedArchitecture(goal model.GoalContract) (json.RawMessage, error) {
	dir := filepath.Join(r.layout.RuntimeDir, "architecture", "review", manualArchitectureKey(manualGoalBinding(goal)))
	raw, err := readArchitecturePrivateFile(dir, "state.json", architectureContextLimit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := architecturereview.ValidateStoredState(raw, r.ProjectIdentity())
	if err != nil {
		return nil, err
	}
	var packet struct {
		Status string `json:"status"`
	}
	if err = json.Unmarshal(data, &packet); err != nil || packet.Status != "accepted" {
		return nil, err
	}
	return data, nil
}
