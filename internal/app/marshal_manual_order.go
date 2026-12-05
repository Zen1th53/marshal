package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
)

// ManualOrder is one owner order in Manual work mode: a single task the
// Marshal wrote from the owner's chat message, used exactly as written.
type ManualOrder struct {
	Title        string   `json:"title,omitempty"`
	Instructions string   `json:"instructions,omitempty"`
	Acceptance   []string `json:"acceptance,omitempty"`
	Files        []string `json:"files,omitempty"`
	Check        string   `json:"check,omitempty"`
}

// ManualOrderResult names the run and the task the order added.
type ManualOrderResult struct {
	RunID, TaskID, Title string
	Revision             int64
	FollowUp             bool
}

func orderText(s string, max int) error {
	if strings.TrimSpace(s) == "" || len(s) > max || !utf8.ValidString(s) {
		return errors.New("is required and must be short text")
	}
	if strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return errors.New("contains control characters")
	}
	return nil
}

// Validate checks the order's shape before any authority or state is used.
func (o ManualOrder) Validate() error {
	field := func(name string, err error) error {
		if err != nil {
			return fmt.Errorf("order %s %w", name, err)
		}
		return nil
	}
	if err := field("title", orderText(o.Title, 200)); err != nil {
		return err
	}
	if strings.ContainsAny(o.Title, "\n\t") {
		return errors.New("order title must be one line")
	}
	if err := field("instructions", orderText(o.Instructions, 3500)); err != nil {
		return err
	}
	if err := field("check", orderText(o.Check, 1000)); err != nil {
		return err
	}
	if len(o.Acceptance) == 0 || len(o.Acceptance) > 8 {
		return errors.New("order acceptance needs 1 to 8 criteria")
	}
	for _, c := range o.Acceptance {
		if err := field("acceptance", orderText(c, 500)); err != nil {
			return err
		}
	}
	if len(o.Files) == 0 || len(o.Files) > 32 {
		return errors.New("order files needs 1 to 32 project-relative paths")
	}
	for _, f := range o.Files {
		if _, ok := canonicalScopePath(f); !ok {
			return fmt.Errorf("order file %q is not an exact project-relative path", f)
		}
	}
	return nil
}

// ManualOrder turns one owner order into an approved task in the active
// Manual goal's run, with no requirements, design or architecture gate. It
// creates the goal when none is active and adds the task to the goal's open
// run when there is one. It never builds: the caller starts the build with
// ManualRunStage, so the build has the same owner checks as /marshal build.
// Review, merge, the final check and close stay owner commands.
func (r *Runtime) ManualOrder(ctx context.Context, s *MarshalService, goalEnvelope CommandEnvelope, activeRunID, newRunID string, order ManualOrder) (ManualOrderResult, error) {
	actor, err := r.requireManualPlanningOwner(ctx)
	if err != nil {
		return ManualOrderResult{}, err
	}
	if s == nil || s.runtime != r {
		return ManualOrderResult{}, model.ErrUnauthorized
	}
	if err := order.Validate(); err != nil {
		return ManualOrderResult{}, err
	}
	goal, err := r.ManualGoal(ctx)
	if errors.Is(err, model.ErrGoalNotFound) {
		goal, err = r.CommandCreateGoal(ctx, goalEnvelope, order.Title)
	}
	if err != nil {
		return ManualOrderResult{}, err
	}
	// A follow-up order joins the goal's open run.
	var current *marshal.Run
	var currentPlan plan.ExecutionPlan
	if activeRunID != "" {
		run, err := s.Snapshot(ctx, activeRunID)
		if err != nil && !errors.Is(err, model.ErrNotFound) && !errors.Is(err, sql.ErrNoRows) {
			return ManualOrderResult{}, err
		}
		if err == nil && run.State != marshal.Closed {
			p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
			if err != nil {
				return ManualOrderResult{}, err
			}
			if p.Goal.Matches(goal) {
				current, currentPlan = &run, p
			}
		}
	}
	draft, err := r.manualOrderDraft(ctx, s, goal, order, current)
	if err != nil {
		return ManualOrderResult{}, err
	}
	result := ManualOrderResult{RunID: newRunID, TaskID: draft.Tasks[0].PlanTaskID, Title: draft.Tasks[0].Title}
	binding := manualGoalBinding(goal)
	if current == nil {
		draft.Plan.Goal = plan.BindGoal(goal)
		settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
		if err != nil {
			return ManualOrderResult{}, err
		}
		if _, err := s.startPlanningFromDraft(ctx, newRunID, goal.DesiredOutcome, draft, settings.Value.Budget, &binding); err != nil {
			return ManualOrderResult{}, err
		}
	} else {
		result.RunID, result.FollowUp = activeRunID, true
		if err := unfinishedMarshalOperation(*current); err != nil {
			return ManualOrderResult{}, err
		}
		// A plan change resets every task that is not accepted or merged, so
		// an order never lands on top of a hand-in still waiting for the owner.
		for _, task := range current.Tasks {
			switch task.State {
			case marshal.Queued, marshal.Accepted, marshal.Merged, marshal.Cancelled:
			default:
				return ManualOrderResult{}, fmt.Errorf("task %s is %s; review, accept or retry it before the next order", task.PlanTaskID, task.State)
			}
		}
		combined := MarshalDraft{Plan: currentPlan, Tasks: append(append([]marshal.Task(nil), current.Tasks...), draft.Tasks...)}
		combined.Plan.Tasks = append(append([]plan.Task(nil), currentPlan.Tasks...), draft.Plan.Tasks...)
		combined.Plan.State = plan.StateReady
		combined.Plan.Checks = map[string][]string{}
		for id, checks := range currentPlan.Checks {
			combined.Plan.Checks[id] = append([]string(nil), checks...)
		}
		for id, checks := range draft.Plan.Checks {
			combined.Plan.Checks[id] = append([]string(nil), checks...)
		}
		if combined.Plan.Graph, err = plan.BuildGraph(combined.Plan.Tasks); err != nil {
			return ManualOrderResult{}, err
		}
		if _, err := s.ApplyAmendDraftBound(ctx, activeRunID, "owner order: "+result.Title, combined, current.PlanVersion); err != nil {
			return ManualOrderResult{}, err
		}
	}
	// The owner's order is the plan approval: nothing else is in the plan.
	approved := *s
	approved.ApprovalActor = func(_ context.Context, id, purpose string) (string, error) {
		if id != result.RunID || purpose != "plan" {
			return "", model.ErrUnauthorized
		}
		return actor, nil
	}
	snapshot, err := s.PlanApprovalSnapshot(ctx, result.RunID)
	if err != nil {
		return result, err
	}
	if _, err := approved.Approve(ctx, result.RunID, snapshot); err != nil {
		return result, err
	}
	record, err := s.Store.GetMarshalRun(ctx, s.ProjectID, result.RunID)
	if err != nil {
		return result, err
	}
	result.Revision = record.Revision
	return result, nil
}

// manualOrderDraft materializes the order's task as written, with no model
// turn.
func (r *Runtime) manualOrderDraft(ctx context.Context, s *MarshalService, goal model.GoalContract, order ManualOrder, current *marshal.Run) (MarshalDraft, error) {
	taken := map[string]bool{}
	if current != nil {
		for _, task := range current.Tasks {
			taken[task.PlanTaskID] = true
		}
	}
	id := "order-1"
	for n := 2; taken[id]; n++ {
		id = fmt.Sprintf("order-%d", n)
	}
	worker, workers := manualOrderWorker(s)
	if worker == "" {
		return MarshalDraft{}, errors.New("no worker is available for the order")
	}
	criteria := append([]string(nil), order.Acceptance...)
	proposal := marshalTaskProposal{Tasks: []marshalProposedTask{{
		ID: id, Title: order.Title, Criteria: criteria, Paths: append([]string(nil), order.Files...),
		Worker: worker, Mode: marshal.Native, Type: marshal.TaskChange,
		Checks:       []marshalProposedCheck{{Command: order.Check, Criteria: criteria}},
		Instructions: order.Instructions, Control: string(marshal.ControlFree), ExpectedOutput: order.Title,
	}}}
	m := &MarshalCLI{Provider: s.ModelProvider, ProjectID: string(s.CanonicalPlanProjectID()), runtime: r, service: s, Gate: s.EffectiveGate()}
	if settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID); err == nil {
		m.Settings = settings.Value
	}
	return m.materializeWithMode(proposal, "", 1, workers, m.effectiveDraftPlanMode(ctx))
}

// manualOrderWorker prefers the Marshal's own provider, then the first wired
// worker in the usual provider order.
func manualOrderWorker(s *MarshalService) (string, []string) {
	var workers []string
	for name := range s.Drivers {
		workers = append(workers, name)
	}
	sort.Strings(workers)
	for _, name := range append([]string{s.ModelProvider}, "codex", "claude", "opencode", "agy") {
		if name != "" && slices.Contains(workers, name) && draftAssignableWorker(name) {
			return name, workers
		}
	}
	for _, name := range workers {
		if draftAssignableWorker(name) {
			return name, workers
		}
	}
	return "", workers
}
