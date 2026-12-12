package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// ManualOrder is one owner order in Manual work mode: a single task the
// Marshal wrote from the owner's chat message, used exactly as written.
type ManualOrder struct {
	Title        string   `json:"title,omitempty"`
	Instructions string   `json:"instructions,omitempty"`
	Acceptance   []string `json:"acceptance,omitempty"`
	Files        []string `json:"files,omitempty"`
	Check        string   `json:"check,omitempty"`
	// Provider, Model and Effort name the order's worker ("build this with
	// agy gemini-4-neon high"); a part left out takes the owner's default
	// for that provider. With none named the order goes to the Marshal's
	// provider and its own model, as before.
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	// worker is the named worker once checked (MarshalService.manualOrderChoice).
	worker *marshal.WorkerChoice
}

// ManualOrderResult names the run and the task the order added.
type ManualOrderResult struct {
	RunID, TaskID, Title string
	Revision             int64
	FollowUp             bool
	TaskDigest           string
	// SkipChecks is set for an order given without a check: its build
	// skips checks (build.skip-tests) instead of running an invented one.
	SkipChecks bool
}

func orderText(s string, max int) error {
	if len(s) > max {
		return fmt.Errorf("is %d bytes, more than its %d-byte limit; nothing was sent", len(s), max)
	}
	if strings.TrimSpace(s) == "" || !utf8.ValidString(s) {
		return errors.New("is required and must be short text")
	}
	if strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return errors.New("contains control characters")
	}
	return nil
}

// Validate checks the order's shape before any authority or state is used.
// The default edition takes a plain-language order: only what the work is
// has to be said, and WithDefaults fills the rest. The governed edition
// keeps the exact written order: title, instructions, acceptance criteria,
// files and a check command.
func (o ManualOrder) Validate() error {
	field := func(name string, err error) error {
		if err != nil {
			return fmt.Errorf("order %s %w", name, err)
		}
		return nil
	}
	plain := marshal.ManualSafeguardsOptional
	if plain && strings.TrimSpace(o.Title) == "" && strings.TrimSpace(o.Instructions) == "" {
		return errors.New("order needs a title or instructions that say what to do")
	}
	if !plain || strings.TrimSpace(o.Title) != "" {
		if err := field("title", orderText(o.Title, 200)); err != nil {
			return err
		}
		if strings.ContainsAny(o.Title, "\n\t") {
			return errors.New("order title must be one line")
		}
	}
	if !plain || strings.TrimSpace(o.Instructions) != "" {
		if err := field("instructions", orderText(o.Instructions, proposalmcp.MaxOrderTextBytes)); err != nil {
			return err
		}
	}
	if !plain || strings.TrimSpace(o.Check) != "" {
		if err := field("check", orderText(o.Check, 1000)); err != nil {
			return err
		}
	}
	if !plain && len(o.Acceptance) == 0 || len(o.Acceptance) > 8 {
		return errors.New("order acceptance needs 1 to 8 criteria")
	}
	for _, c := range o.Acceptance {
		if err := field("acceptance", orderText(c, 500)); err != nil {
			return err
		}
	}
	if !plain && len(o.Files) == 0 || len(o.Files) > 32 {
		return errors.New("order files needs 1 to 32 project-relative paths")
	}
	for _, f := range o.Files {
		if _, ok := canonicalScopePath(f); !ok {
			return fmt.Errorf("order file %q is not an exact project-relative path", f)
		}
	}
	return nil
}

// manualOrderNoCheck is the criterion of an order given without a check:
// its build skips checks, and the record says no check was given rather
// than claiming one passed.
const manualOrderNoCheck = "no check was given with the order"

// WithDefaults fills what a plain-language order left out (default edition
// only): a title from the instructions' first line, the instructions from the
// title, the title as the acceptance criterion, and no check. Files are filled
// later from the project (manualOrderScope).
func (o ManualOrder) WithDefaults() ManualOrder {
	if !marshal.ManualSafeguardsOptional {
		return o
	}
	o.Title, o.Instructions = strings.TrimSpace(o.Title), strings.TrimSpace(o.Instructions)
	if o.Title == "" {
		line, _, _ := strings.Cut(o.Instructions, "\n")
		line = strings.Join(strings.Fields(line), " ")
		if r := []rune(line); len(r) > 120 {
			line = string(r[:120]) + "…"
		}
		o.Title = line
	}
	if o.Instructions == "" {
		o.Instructions = o.Title
	}
	if len(o.Acceptance) == 0 {
		o.Acceptance = []string{"The order is carried out: " + o.Title}
	}
	return o
}

// ManualOrder turns one owner order into an approved task with no
// requirements, design or architecture gate. It creates the goal when none
// is active. It never builds: the caller starts the build with
// ManualRunStage, so the build has the same owner checks as /marshal build.
//
// Further orders join the open run for the goal. In the governed edition
// a hand-in still waiting for review must be resolved first.
func (r *Runtime) ManualOrder(ctx context.Context, s *MarshalService, goalEnvelope CommandEnvelope, _, newRunID string, order ManualOrder) (ManualOrderResult, error) {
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
	order = order.WithDefaults()
	// The order's named worker is checked before the run is held: asking a
	// provider what it offers can take a while.
	if order.Provider != "" {
		named := marshal.WorkerChoice{Provider: marshal.WorkerProviderID(order.Provider), Model: order.Model, Effort: order.Effort}
		order.worker, err = r.checkGoalWorker(ctx, s, named, marshal.Native)
	} else {
		order.worker, err = s.manualOrderChoice(ctx, order)
	}
	if err != nil {
		return ManualOrderResult{}, err
	}
	goal, err := r.ManualGoal(ctx)
	if errors.Is(err, model.ErrGoalNotFound) && DeferredOwnerApply(ctx) && DeferredOwnerRun(ctx) != "" {
		// A saved order never creates a goal of its own.
		return ManualOrderResult{}, fmt.Errorf("the run this order was saved for (%s) is no longer the open run of the goal, so the task was not added. Give the order again", DeferredOwnerRun(ctx))
	}
	if errors.Is(err, model.ErrGoalNotFound) {
		goal, err = r.CommandCreateGoal(ctx, goalEnvelope, order.Title)
	}
	if err != nil {
		return ManualOrderResult{}, err
	}
	binding := manualGoalBinding(goal)
	runID, err := s.Store.ManualGoalRun(ctx, s.ProjectID, binding)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ManualOrderResult{}, err
	}
	if bound := DeferredOwnerRun(ctx); DeferredOwnerApply(ctx) && bound != "" && runID != bound {
		// A saved order joins the run it was given for, or is refused: it is
		// never added to another run, nor does it start a new one.
		return ManualOrderResult{}, fmt.Errorf("the run this order was saved for (%s) is no longer the open run of the goal, so the task was not added. Give the order again", bound)
	}
	var current *marshal.Run
	var revision int64
	if runID != "" {
		writer := s.runWriter(runID)
		if marshal.ManualSafeguardsOptional && IsMarshalChatOrder(ctx) {
			err = lockManualOwnerOrder(ctx, writer)
		} else {
			err = waitManualPlanWriter(ctx, &writer.mu)
		}
		if err != nil {
			return ManualOrderResult{}, err
		}
		defer writer.mu.Unlock()
		noteDeferredOwnerStarted(ctx)
		run, rev, err := s.load(ctx, runID)
		if err != nil {
			return ManualOrderResult{}, err
		}
		if err := manualRunBranchCheck(ctx, s, runID, run); err != nil {
			return ManualOrderResult{}, err
		}
		current, revision = &run, rev
	}
	draft, skipChecks, err := r.manualOrderDraft(ctx, s, goal, order, current)
	if err != nil {
		return ManualOrderResult{}, err
	}
	result := ManualOrderResult{RunID: newRunID, TaskID: draft.Tasks[0].PlanTaskID, Title: draft.Tasks[0].Title, SkipChecks: skipChecks}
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
		result.RunID, result.FollowUp = runID, true
		if !standaloneManualRun(*current) {
			for _, task := range current.Tasks {
				switch task.State {
				case marshal.Queued, marshal.Accepted, marshal.Merged, marshal.Cancelled:
				default:
					return ManualOrderResult{}, fmt.Errorf("task %s is %s; review, accept or retry it before the next order", task.PlanTaskID, task.State)
				}
			}
		}
		if _, err := s.saveManualTaskDraft(ctx, runID, *current, revision, draft, "owner order: "+result.Title); err != nil {
			return ManualOrderResult{}, err
		}
	}
	// Record approval of the order in its goal's plan.
	if err := s.approveManualDraft(ctx, result.RunID, actor); err != nil {
		return result, err
	}
	record, err := s.Store.GetMarshalRun(ctx, s.ProjectID, result.RunID)
	if err != nil {
		return result, err
	}
	result.Revision = record.Revision
	if i := taskIndex(record.Value, result.TaskID); i >= 0 {
		result.TaskDigest = TaskCommandDigest(record.Value.Tasks[i])
	}
	return result, nil
}

// manualRunBranchCheck refuses to join a run bound to a branch from another
// branch or from a detached HEAD.
func manualRunBranchCheck(ctx context.Context, s *MarshalService, runID string, run marshal.Run) error {
	bound, ok := strings.CutPrefix(run.TargetRef, "refs/heads/")
	if !ok || bound == "" {
		return nil
	}
	ref, err := gitMarshal(ctx, s.Repository, "rev-parse", "--symbolic-full-name", "HEAD")
	if err != nil {
		return fmt.Errorf("open run %s is bound to branch %s. Verify your checkout and switch to %s to add this order: %w", runID, bound, bound, err)
	}
	if ref == "HEAD" {
		return fmt.Errorf("open run %s is bound to branch %s, but your checkout is not on any branch. Switch to %s to add this order", runID, bound, bound)
	}
	if ref != run.TargetRef {
		return fmt.Errorf("open run %s is bound to branch %s. Switch to %s to add this order", runID, bound, bound)
	}
	return nil
}

type manualPlanningSourceKey struct{}

// WithManualPlanningSource carries the request's origin for reply text.
func WithManualPlanningSource(ctx context.Context, source string) context.Context {
	return context.WithValue(ctx, manualPlanningSourceKey{}, source)
}

// saveManualTaskDraft applies additions and queued-task revisions while
// retaining tasks omitted by a later save, including their existing results.
func (s *MarshalService) saveManualTaskDraft(ctx context.Context, runID string, run marshal.Run, revision int64, draft MarshalDraft, reason string) (marshal.Run, error) {
	if run.Pause != nil || run.CommandFence != "" {
		source, _ := ctx.Value(manualPlanningSourceKey{}).(string)
		if source == "" && IsMarshalChatOrder(ctx) {
			source = control.SourceChat
		}
		switch source {
		case control.SourceWeb:
			return run, fmt.Errorf("run %s is paused. Open the paused card on Web Board Home before saving more tasks", runID)
		case control.SourceChat:
			return run, fmt.Errorf("run %s is paused. Ask the Marshal about the pause before saving more tasks", runID)
		default:
			return run, fmt.Errorf("run %s is paused. Resolve the pause on the Board before saving more tasks", runID)
		}
	}
	current, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return run, err
	}
	combined := MarshalDraft{Plan: current, Tasks: slices.Clone(run.Tasks), Pack: draft.Pack}
	if draft.Pack != nil && run.Pack != nil {
		pack := *draft.Pack
		pack.Tasks = make(map[string]string, len(run.Pack.Tasks)+len(draft.Pack.Tasks))
		maps.Copy(pack.Tasks, run.Pack.Tasks)
		maps.Copy(pack.Tasks, draft.Pack.Tasks)
		pack.Digest = planPackDigest(pack)
		combined.Pack = &pack
	}
	combined.Plan.Tasks = slices.Clone(current.Tasks)
	combined.Plan.Checks = maps.Clone(current.Checks)
	if combined.Plan.Checks == nil {
		combined.Plan.Checks = make(map[string][]string)
	}
	for _, task := range draft.Tasks {
		i := taskIndex(run, task.PlanTaskID)
		if i < 0 {
			combined.Tasks = append(combined.Tasks, task)
			continue
		}
		// A task list saved again never replaces the worker the owner gave
		// a task with a reassignment, and the worker the model names for a
		// task that has started is not a change to it.
		if ownerChoseWorker(run.Tasks[i]) {
			task.Worker, task.OwnerWorker = run.Tasks[i].Worker, run.Tasks[i].OwnerWorker
			task.WorkerChoice = run.Tasks[i].WorkerChoiceFor(task.Worker)
		}
		if run.Tasks[i].State == marshal.Queued {
			combined.Tasks[i] = task
		} else if !sameManualTask(run.Tasks[i], task) {
			return run, fmt.Errorf("task %s has already started in run %s; save changes under a new task ID", task.PlanTaskID, runID)
		}
	}
	for _, task := range draft.Plan.Tasks {
		i := slices.IndexFunc(current.Tasks, func(old plan.Task) bool { return old.ID == task.ID })
		if i < 0 {
			combined.Plan.Tasks = append(combined.Plan.Tasks, task)
		} else if j := taskIndex(run, task.ID); j >= 0 && run.Tasks[j].State == marshal.Queued {
			combined.Plan.Tasks[i] = task
		} else {
			continue
		}
		combined.Plan.Checks[task.ID] = draft.Plan.Checks[task.ID]
	}
	combined.Plan.State = plan.StateReady
	combined.Plan.Graph, err = plan.BuildGraph(combined.Plan.Tasks)
	if err != nil {
		return run, err
	}
	return s.applyAmendDraftBound(ctx, runID, reason, combined, run.PlanVersion, true, revision)
}

func sameManualTask(a, b marshal.Task) bool {
	return marshalTaskDefinitionUnchanged(a, b) && a.Title == b.Title && a.Worker == b.Worker &&
		a.Mode == b.Mode && a.Control == b.Control && a.OpenScope == b.OpenScope &&
		slices.Equal(a.Components, b.Components)
}

func (s *MarshalService) approveManualDraft(ctx context.Context, runID, actor string) error {
	approved := *s
	approved.ApprovalActor = func(_ context.Context, id, purpose string) (string, error) {
		if id != runID || purpose != "plan" {
			return "", model.ErrUnauthorized
		}
		return actor, nil
	}
	snapshot, err := s.PlanApprovalSnapshot(ctx, runID)
	if err != nil {
		return err
	}
	_, err = approved.Approve(ctx, runID, snapshot)
	return err
}

// manualOrderDraft materializes the order's task as written, with no model
// turn. In the default edition the task ID is unique across the project's
// runs, so a function the owner names by task finds its run, and an order
// with no files may change any project file, new ones too, outside the
// names marshal.OpenScopeExcluded keeps out.
// skipChecks is true for an order given without a check.
func (r *Runtime) manualOrderDraft(ctx context.Context, s *MarshalService, goal model.GoalContract, order ManualOrder, current *marshal.Run) (MarshalDraft, bool, error) {
	taken := map[string]bool{}
	if current != nil {
		for _, task := range current.Tasks {
			taken[task.PlanTaskID] = true
		}
	}
	if marshal.ManualSafeguardsOptional {
		runs, err := s.Store.MarshalRuns(ctx, s.ProjectID)
		if err != nil {
			return MarshalDraft{}, false, err
		}
		for _, record := range runs {
			for _, task := range record.Value.Tasks {
				taken[task.PlanTaskID] = true
			}
		}
	}
	id := "order-1"
	for n := 2; taken[id]; n++ {
		id = fmt.Sprintf("order-%d", n)
	}
	worker, workers := manualOrderWorker(s)
	if order.worker != nil {
		worker = order.worker.Provider
	}
	if worker == "" {
		return MarshalDraft{}, false, errors.New("no worker is available for the order")
	}
	files := append([]string(nil), order.Files...)
	openScope := len(files) == 0
	if openScope {
		var err error
		if files, err = manualOrderScope(ctx, s.Repository); err != nil {
			return MarshalDraft{}, false, err
		}
	}
	criteria := append([]string(nil), order.Acceptance...)
	// A check given in an order is the owner's, whether typed on the Board or
	// dictated in the chat: it is marked owner-set and never gets the hint.
	check := marshalProposedCheck{Command: order.Check, Criteria: criteria, ownerSet: true}
	skipChecks := strings.TrimSpace(order.Check) == ""
	if skipChecks {
		criteria = append(criteria, manualOrderNoCheck)
		check = marshalProposedCheck{Command: "true", Criteria: []string{manualOrderNoCheck}, ownerSet: true}
	}
	checks := []marshalProposedCheck{check}
	if !skipChecks {
		// A check never only greps: the project's build comes first when
		// the owner's check has no build step.
		checks = withBuildCheck(checks, criteria, projectBuildCheckCommand(ctx, s.Repository))
	}
	proposal := marshalTaskProposal{Tasks: []marshalProposedTask{{
		ID: id, Title: order.Title, Criteria: criteria, Paths: files,
		Worker: worker, Mode: marshal.Native, Type: marshal.TaskChange,
		Checks:       checks,
		Instructions: order.Instructions, Control: string(marshal.ControlFree), ExpectedOutput: order.Title,
	}}}
	m := &MarshalCLI{Provider: s.ModelProvider, ProjectID: string(s.CanonicalPlanProjectID()), runtime: r, service: s}
	draft, err := m.materializeWithMode(ctx, proposal, "", 1, workers, draftPlanMode())
	if err == nil && openScope {
		for i := range draft.Tasks {
			draft.Tasks[i].OpenScope = true
		}
	}
	if err == nil && order.worker != nil {
		for i := range draft.Tasks {
			draft.Tasks[i].OwnerWorker = order.worker.Provider
			if order.worker.Model != "" || order.worker.Effort != "" {
				draft.Tasks[i].WorkerChoice = order.worker
			}
		}
	}
	if err == nil {
		// An order that names no model still runs with one: the owner's
		// default for the worker, recorded so the task row shows it.
		settings := s.projectSettingsSnapshot(ctx, marshal.DefaultSettings())
		for i := range draft.Tasks {
			if draft.Tasks[i].WorkerChoice == nil {
				draft.Tasks[i].WorkerChoice = s.defaultWorkerChoice(ctx, settings, worker)
			}
		}
	}
	return draft, skipChecks, err
}

// manualOrderScope lists the project's top-level files and folders for an
// order given without files, except MARSHAL's own state and the names such
// an order never takes. The order's real scope is wider (Task.OpenScope):
// any project file, a new top-level one too, outside those names at any
// depth. The list is read NUL-separated, so a name Git would quote (one
// with non-ASCII letters) is kept as it is.
func manualOrderScope(ctx context.Context, repo string) ([]string, error) {
	out, err := gitMarshal(ctx, repo, "ls-tree", "-z", "--name-only", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("the order names no files and the project's files could not be listed: %w", err)
	}
	var files []string
	for _, name := range strings.Split(out, "\x00") {
		// MARSHAL's state, governance, CI and agent instruction files, and
		// files the owner's tools or the free chat load and run (MCP,
		// editor, hook and environment configuration) stay out unless the
		// order names them: a worker's unreviewed merge must not plant
		// what the next chat or tool session executes.
		if name == "" || name == statepath.DirName || marshal.OpenScopeExcluded(name) {
			continue
		}
		if clean, ok := canonicalScopePath(name); ok {
			files = append(files, clean)
		}
	}
	if len(files) == 0 {
		return nil, errors.New("the order names no files and the project has none yet; name the files to create")
	}
	return files, nil
}

// manualOrderWorker prefers the Marshal's own provider, then the first wired
// worker in the usual provider order.
func manualOrderWorker(s *MarshalService) (string, []string) {
	var workers []string
	for name := range s.Drivers {
		if s.Drivers[name] != nil && s.Drivers[name].Mode() == marshal.Native {
			workers = append(workers, name)
		}
	}
	sort.Strings(workers)
	for _, name := range append([]string{marshal.WorkerProviderID(s.ModelProvider)}, marshal.DefaultProviderOrder()...) {
		if slices.Contains(workers, name) {
			return name, workers
		}
	}
	if len(workers) != 0 {
		return workers[0], workers
	}
	return "", workers
}
