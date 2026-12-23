package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/router"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/verification"
)

// MarshalModel supplies proposals; the service validates them before changing state.
type MarshalModel interface {
	Draft(context.Context, string) (MarshalDraft, error)
	// Review judges a hand-in; control says whether departing from the
	// task's instructions is itself a reason to return it.
	Review(context.Context, marshal.Task, marshal.HandIn, marshal.Control) (marshal.Review, error)
	Amend(context.Context, marshal.Run, string) (MarshalDraft, error)
}

type MarshalDraft struct {
	Plan  plan.ExecutionPlan `json:"plan"`
	Tasks []marshal.Task     `json:"tasks"`
	// Pack is the Markdown plan an interactive Marshal wrote beside the task
	// list; a headless draft has none.
	Pack *marshal.PlanPack `json:"pack,omitempty"`
	// ReviewPolicy optionally proposes an updated review policy during amendment.
	ReviewPolicy *marshal.ReviewPolicy `json:"review_policy,omitempty"`
	// materializedPlan records the plan envelope generated from a task-list
	// proposal, which cannot itself supply any plan-level fields.
	materializedPlan json.RawMessage
	planChecks       map[planCheckRun]string
	workerNotes      []string // Manual draft corrections, announced after saving.
}

type MarshalService struct {
	ownerDeliveries       *sync.Map
	backgroundChecks      *backgroundChecks // used when runtime is nil
	runtime               *Runtime
	requireOwner          func() error
	ReservedMergeRequest  func(context.Context, string, string, int64, string, []string)
	ConfigureKnowledgeMCP func(context.Context, string, string, []string, []string) ([]string, []string, func(), error)
	// TurnModel names the model a Marshal turn on provider runs: the one the
	// Marshal chat runs there. nil, or "" for a provider, leaves the
	// default (marshalTurnModel).
	TurnModel func(ctx context.Context, provider string) string
	// WorkerModels lists what a provider's installed CLI offers: the models
	// and efforts an owner's choice for a task is checked against. nil
	// refuses a named model or effort and applies no provider default.
	WorkerModels func(ctx context.Context, provider string) (providers.Catalog, error)

	GovernedCheck                    func(context.Context, string, string, string, string, string) marshal.CommandRecord
	Store                            *store.Store
	ProjectID, Repository, Worktrees string
	Model                            MarshalModel
	ProjectContext                   func(context.Context, string, string) (string, error)
	RequireArchitectureAcceptance    func(context.Context) error
	Reviewer                         string
	ModelProvider                    string
	CrossReview                      func(context.Context, marshal.Task, marshal.HandIn, marshal.Control) (marshal.Review, string, error)
	VerifierProvider                 func(context.Context, marshal.Run) (string, error)
	IndependentVerify                func(context.Context, marshal.Run, string, verification.Session) (marshal.VerifierEvidence, error)
	GateState                        func(context.Context, string, string) (constitution.RuntimeState, error)
	ApprovalActor                    func(context.Context, string, string) (string, error)
	Drivers                          map[string]driver.Driver
	GovernedDrivers                  map[string]driver.Driver
	Verify                           func(context.Context, marshal.Run, string) (verification.Session, verification.Binding, error)
	ProbeWorker                      func(context.Context, string) error
	// InstalledVersion reports the installed version of a worker's CLI, for
	// the evidence-derived harness governance assessment. Nil means unknown.
	InstalledVersion func(ctx context.Context, worker string) string
	HandInGuard      func(context.Context, string, string, marshal.HandIn) (string, error)
	// AfterLifecycleEffect injects a failure after the effect but before completion.
	AfterLifecycleEffect func(kind, operationID string) error

	// lifecycleBoundary is a test seam that leaves the durable journal intact.
	lifecycleBoundary func(kind, boundary string) error
	// VerifyProcessExit optionally confirms whether an already-started worker
	// process has exited before stale-base recovery releases its capacity.
	VerifyProcessExit func(ctx context.Context, runID, taskID string) (bool, error)
	// LaunchSupervisor, when set, holds each worker behind a durable launch
	// receipt before it may start. Nil keeps the direct driver launch.
	LaunchSupervisor *driver.LaunchSupervisor
	// WorkerSlotCap fixes how many supervised workers one run may reserve at
	// once; zero uses the settings' worker limit.
	WorkerSlotCap int
	// ProveWorkerExit, when set, replaces the owner's proof that a
	// supervised worker exited (its receipt and reaped handle).
	ProveWorkerExit func(marshal.WorkerSlot, *driver.Handle) (marshal.StagedExit, error)
	// WorkerSlotReleased notifies the scheduler after a slot release is
	// committed. It may be called again for the same release.
	WorkerSlotReleased func(runID, launchKey string) error
	// workerSlotFault injects a failure at a named slot transition in tests.
	workerSlotFault func(point string) error
	RecordActivity  func(string)
	// TellPlanner tells the Marshal chat, once, of a change it did not
	// make and the person may ask about: a review or final check moved to
	// another provider. One plain line; nil tells nothing.
	TellPlanner func(string)
	// QuotaLeft reports a provider's percent quota left and whether it is
	// known, from the local limits reader. Failover ranks eligible workers
	// by it; a nil hook leaves failover at the failover order.
	QuotaLeft func(provider string) (left int, known bool)
	// ModelQuotaLeft reports the percent left of the limits that apply to
	// one model of a provider (agy reports one limit per model family) and
	// whether it is known. When set and the model a task runs on is known,
	// admission and failover decide on that model's limits instead of the
	// provider's worst window (failover_model_extreme.go).
	// Scoped reports whether an unknown figure still has its own bucket.
	ModelQuotaLeft func(provider, model string) (left int, known, scoped bool)
	// ModelRoomSince reports whether a current limits reading of provider,
	// taken after since, shows limit left in the group model runs on. It
	// decides a provider-wide cooldown on a provider with one limit per
	// model group (agy): a limit hit on one group does not keep a task off
	// a group read with limit left afterwards. Nil keeps every cooldown.
	ModelRoomSince func(provider, model string, since time.Time) bool
	// SignedOut reports a provider the Board shows as not signed in, from
	// the same evidence (the provider's own limits report included). A
	// build on it is refused before a worker starts. Nil reports none.
	SignedOut func(provider string) bool
	// ownerWorkers is the runtime's record of reassignments read from run
	// decisions; nil reads them on each load.
	ownerWorkers *ownerWorkerRecord
	// LaneCap is the global lane cap new admissions use given the
	// configured one, lower while a temporary host lane cap holds. Nil
	// keeps the configured cap.
	LaneCap func(configured int) int
	// admissionWait blocks until a held launch may be admitted. Nil waits
	// on a timer; tests advance their clock instead.
	admissionWait func(ctx context.Context, until time.Time) error
	// HeldTask reports whether the owner's change is holding this plan task:
	// a task the owner asked to pause while they decide a mid-run change.
	// dispatchReady skips a held task that has not started yet, so it does
	// not launch until the hold is released. Running tasks are never held;
	// they finish and are reviewed and verified as normal. The hold lives in
	// the TUI session only (never persisted), so after a restart it is gone
	// and the Marshal holds again if the change is still open. Nil means no
	// hold is in force. runID is the run being dispatched: a hold names its
	// run, so a service wired before a draft superseded the run still checks
	// the run it is executing, never a run ID captured at wiring time.
	HeldTask func(runID, planTaskID string) bool
	// HoldChanged returns a channel that is closed the next time the held
	// set changes. When nothing else can move and a task that has not started
	// is held, Execute waits on it instead of reporting that the run cannot
	// progress, so a released task runs. Nil means Execute does not wait.
	HoldChanged func() <-chan struct{}
	// ClaimDispatch is the last hold check before a task launches, taken
	// under the same lock the TUI uses to apply a hold: ok false means the
	// task is now held and is not launched. end is called once the dispatch
	// attempt has returned. It makes the hold and the dispatch decision
	// atomic: a hold either lands before the claim (the task is skipped) or
	// sees the claim (the task is counted as already running). Nil means no
	// claim is needed.
	ClaimDispatch                 func(runID, planTaskID string) (end func(), ok bool)
	workerRecall                  func(context.Context, authz.Principal, RecallRequest) (RecallResponse, error)
	requiredContextDispatch       func(context.Context, marshal.Run, marshal.Task) error
	requiredIntegrationSource     func(context.Context, string, marshal.Run, string) error
	requiredCanonicalVerification func(context.Context, string, marshal.Run, string) (verification.Session, verification.Binding, error)
	// requiredChecksOnlyClose retains the live one-shot capability a
	// checks-only close presents at the required-context close fence.
	requiredChecksOnlyClose    func(context.Context, string, marshal.Run, string, verification.ChecksOnlyReceipt) error
	requiredContextCloseEffect func(context.Context, string, marshal.Run, *marshal.LifecycleOperation, func() error) error
	process05WaitReceipt       func(context.Context, marshal.Run, marshal.Task, string, string) (bool, error)
	process05WaitPause         func(context.Context, string) error
	process05ClearExpiredWait  func(context.Context, string, string, time.Time) (*execution.RuntimeApproval, error)
	// process05Paused reports whether part of the run's canonical execution
	// is paused (the person paused it); process05Settle ends any part whose
	// work all finished while it was paused (Runtime.settleProcess05).
	process05Paused func(context.Context, marshal.Run) bool
	// process05RootRunning reports whether the root of the run's canonical
	// execution is found and not paused (Runtime.process05RootRunning).
	process05RootRunning func(context.Context, marshal.Run) bool
	process05Settle      func(context.Context, marshal.Run) error
	// process05CloseOrphanLane closes the task's current attempt when a
	// restart interrupted it (Runtime.closeOrphanProcess05Lane), so its next
	// attempt can open. Nil when this edition runs no task lanes.
	process05CloseOrphanLane func(context.Context, marshal.Run, marshal.Task) error
	// process05ResumePaused resumes the paused root of the run's canonical
	// execution when the person resumes a CodeExecutionPaused stop.
	process05ResumePaused func(context.Context, marshal.Run) error
	now                   func() time.Time
	// codeEvidence is the Extreme code evidence host (nil when disabled);
	// Community's field type is empty.
	codeEvidence codeEvidenceHostField
}

func (s *MarshalService) clock() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}
func (s *MarshalService) ready() error {
	if s == nil || s.Store == nil || s.ProjectID == "" || s.Repository == "" {
		return errors.New("marshal service is unavailable")
	}
	return nil
}
func (s *MarshalService) record(ctx context.Context, runID, taskID string, kind events.EventType, data map[string]any) error {
	event, err := s.decisionEvent(runID, taskID, kind, data)
	if err != nil {
		return err
	}
	_, err = s.Store.AppendMarshalDecision(ctx, event)
	s.reassignmentRecorded(runID, kind)
	return err
}
func (s *MarshalService) decisionEvent(runID, taskID string, kind events.EventType, data map[string]any) (events.Event, error) {
	id, err := model.NewID("marshal-event-")
	if err != nil {
		return events.Event{}, err
	}
	if model, ok := s.Model.(interface{ MarshalConversationID() string }); ok && model.MarshalConversationID() != "" {
		if data == nil {
			data = map[string]any{}
		}
		data["model_session_id"] = model.MarshalConversationID()
	}
	return events.Event{ID: id, Type: kind, Subject: s.ProjectID, RunID: runID, TaskID: taskID, At: s.clock(), Data: data}, nil
}
func (s *MarshalService) save(ctx context.Context, runID string, run marshal.Run, revision int64) error {
	return s.saveWithDecision(ctx, runID, run, revision, nil)
}

func (s *MarshalService) saveWithDecision(ctx context.Context, runID string, run marshal.Run, revision int64, event *events.Event) error {
	return s.saveCommandResult(ctx, runID, run, revision, event, nil, 0)
}

func (s *MarshalService) saveCommandResult(ctx context.Context, runID string, run marshal.Run, revision int64, event *events.Event, handIn *marshal.HandIn, attempt int, review ...*marshal.Review) error {
	if run.State == marshal.AwaitingUser && run.Pause == nil {
		pauseMarshal(&run, marshal.Pause{Reason: "operator intervention required", Resolutions: []string{"resolve the escalation, suspension or security issue, or amend the plan"}, Code: marshal.CodeOperatorIntervention, Action: marshal.PauseResume})
	}
	if command, ok := ctx.Value(runCommandCommitKey{}).(marshal.RunCommand); ok {
		if err := s.checkRunCommandAuthority(ctx, command); err != nil {
			return err
		}
		if run.PlanID != command.PlanID || run.PlanVersion != command.PlanVersion || run.ApprovalScopeDigest != command.ScopeDigest {
			return model.ErrConflict
		}
		task := taskIndex(run, command.TaskID)
		for i := range run.Commands {
			if task >= 0 && TaskCommandDigest(run.Tasks[task]) != command.TaskDigest && run.Commands[i].ID == command.ID && run.Commands[i].Actor == command.Actor && run.Commands[i].State == "applying" {
				ctx = store.WithMarshalCommand(ctx, store.CommandRecord{ProjectID: command.AuthorityProject, Actor: command.Actor, Key: "marshal:" + runID + ":" + command.ID, Operation: "marshal." + command.Operation, SessionID: runID, TargetID: command.TaskID, ExpectedVersion: command.Revision, Digest: command.Digest, CapabilityGrantID: command.GrantID})
				if command.Operation == "accept" && run.Tasks[task].State != marshal.Accepted {
					run.Commands[i].State = "refused"
					run.Commands[i].Detail = "acceptance refused by review gate"
				} else {
					run.Commands[i].State = "applied"
					run.Commands[i].Detail = "task state committed"
				}
			}
		}
	}
	return s.saveMarshalState(ctx, runID, run, revision, event, handIn, attempt, review...)
}

// saveMarshalState saves the run and, when it newly pauses, records the
// pause's run notice after the pause is durable.
func (s *MarshalService) saveMarshalState(ctx context.Context, runID string, run marshal.Run, revision int64, event *events.Event, handIn *marshal.HandIn, attempt int, review ...*marshal.Review) error {
	if event != nil {
		defer s.reassignmentRecorded(runID, event.Type)
	}
	announce := s.assignPauseNotice(ctx, runID, &run)
	var notices []store.NoticeWrite
	if event != nil && run.Pause != nil && run.Pause.Code == marshal.CodeLaneAdmission && run.Pause.NoticeID != "" &&
		event.Type == events.EventTypeMarshalEscalated && event.TaskID == run.Pause.TaskID {
		// The decision links to the complete audit detail without putting it
		// through the structured event size cap.
		event.Data["lane_admission_notice_id"] = run.Pause.NoticeID
		if announce {
			write, err := s.noticeWrite(RunNoticeCategory, pauseNotice(runID, *run.Pause, event.At))
			if err != nil {
				return err
			}
			notices = append(notices, write)
			announce = false
		}
	}
	if event != nil {
		if returned := reviewReturnFromEvent(*event); returned != nil {
			n := RunNotice{EventID: taskNoticeID(runID, event.TaskID, returned.Attempt, TaskNoticeReviewReturned, event.ID),
				RunID: runID, TaskID: event.TaskID, State: TaskNoticeReviewReturned, Code: TaskNoticeReviewReturned,
				Summary: returned.Summary, Detail: returned.Reason, At: event.At}
			write, err := s.noticeWrite(TaskNoticeCategory, n)
			if err != nil {
				return err
			}
			notices = append(notices, write)
		}
		state, summary := "", ""
		if event.Type == events.EventTypeMarshalTaskMerged {
			state, summary = TaskNoticeMerged, "Task "+event.TaskID+" completed: it passed review and was merged."
			if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
				summary = "Task " + event.TaskID + " was merged on the owner's command."
			}
		} else if line, _ := event.Data[mergeRefusalNoticeKey].(string); line != "" {
			state, summary = TaskNoticeMergeRefused, line
			if next, _ := event.Data[mergeRefusalRouteKey].(string); next != "" {
				// Keep the recovery route even when a long reason fills the notice.
				suffix := "; " + next
				summary = boundedRedacted(strings.TrimSuffix(line, suffix), 500-len(suffix)-len("…")) + suffix
			}
		}
		if state != "" {
			i := taskIndex(run, event.TaskID)
			if i < 0 || state == TaskNoticeMerged && run.Tasks[i].State != marshal.Merged {
				return errors.New("merge notice task is missing or in the wrong state")
			}
			attempt := slotAttempt(run.Tasks[i])
			if state == TaskNoticeMergeRefused {
				// The return has already moved the task to its next attempt.
				attempt--
			}
			n := RunNotice{EventID: fmt.Sprintf("run:%s:task:%s:attempt:%d:%s:%s", runID, event.TaskID, attempt, state, event.ID),
				RunID: runID, TaskID: event.TaskID, State: state, Code: state,
				Summary: boundedRedacted(summary, 500), At: event.At}
			if state == TaskNoticeMergeRefused {
				n.Attempt = attempt
				n.ResultCommit, _ = event.Data["result_commit"].(string)
			}
			payload, err := json.Marshal(n)
			if err != nil {
				return err
			}
			notices = append(notices, store.NoticeWrite{
				Entry: store.NoticeOutboxEntry{EventID: n.EventID, ProjectID: s.noticeProjectID(), RunID: runID, TaskID: n.TaskID, Category: TaskNoticeCategory,
					Transition: n.State, PhaseOrder: 1, Status: n.Code, Summary: n.Summary, PayloadJSON: string(payload), CreatedAt: n.At},
				Event: model.Event{ID: n.EventID, Type: "marshal.run_notice", ProjectID: s.ProjectID, Timestamp: n.At,
					Data: map[string]any{"run_id": runID, "task_id": n.TaskID, "state": n.State, "code": n.Code, "summary": n.Summary, "next": ""}},
			})
		}
	}
	var err error
	if len(review) > 0 {
		err = s.Store.SaveMarshalReviewState(ctx, s.ProjectID, runID, run, revision, event, review[0], attempt, notices...)
	} else {
		err = s.Store.SaveMarshalState(ctx, s.ProjectID, runID, run, revision, event, handIn, attempt, notices...)
	}
	if err != nil {
		return err
	}
	if announce {
		s.announcePause(ctx, runID, *run.Pause)
	}
	return nil
}

// load is the lifecycle read boundary. Snapshot uses readRun instead so a
// non-owner can inspect state without taking over or reconciling it.
func (s *MarshalService) load(ctx context.Context, runID string) (marshal.Run, int64, error) {
	if err := s.requireLifecycleOwner(); err != nil {
		return marshal.Run{}, 0, err
	}
	return s.readRun(ctx, runID)
}

func (s *MarshalService) requireLifecycleOwner() error {
	if s != nil && s.requireOwner != nil {
		return s.requireOwner()
	}
	return nil
}

func (s *MarshalService) readRun(ctx context.Context, runID string) (marshal.Run, int64, error) {
	if err := s.ready(); err != nil {
		return marshal.Run{}, 0, err
	}
	r, err := s.Store.GetMarshalRun(ctx, s.ProjectID, runID)
	if err == nil {
		s.ownerWorkersOf(ctx, runID, &r.Value)
	}
	return r.Value, r.Revision, err
}

// Snapshot reads a Marshal run without changing worker or plan state.
func (s *MarshalService) Snapshot(ctx context.Context, runID string) (marshal.Run, error) {
	run, _, err := s.readRun(ctx, runID)
	return run, err
}
func taskIndex(run marshal.Run, id string) int {
	for i := range run.Tasks {
		if run.Tasks[i].PlanTaskID == id {
			return i
		}
	}
	return -1
}

func validateDraft(d MarshalDraft) error {
	if d.Plan.ID == "" || d.Plan.Version < 1 || d.Plan.State != plan.StateReady || len(d.Tasks) == 0 {
		return errors.New("incomplete Marshal draft")
	}
	graph, err := plan.BuildGraph(d.Plan.Tasks)
	if err != nil {
		return err
	}
	if graph.Digest != d.Plan.Graph.Digest {
		return errors.New("Marshal graph differs from tasks")
	}
	if len(d.Tasks) != len(d.Plan.Tasks) {
		return errors.New("Marshal task count differs from plan")
	}
	if err := validateGovernedPlanNotes(d.Pack, d.Tasks); err != nil {
		return err
	}
	governedOnly := false
	allowNative := false
	for _, c := range d.Plan.HardConstraints {
		if c == "allowed-mode:governed" {
			governedOnly = true
		}
		if c == "allow-native-exception" {
			allowNative = true
		}
	}
	if governedOnly && !allowNative {
		for _, t := range d.Tasks {
			if t.Mode == marshal.Native {
				return fmt.Errorf("task %s uses native mode in governed plan without explicit exception", t.PlanTaskID)
			}
		}
	}
	for _, t := range d.Tasks {
		var p *plan.Task
		for i := range d.Plan.Tasks {
			if d.Plan.Tasks[i].ID == t.PlanTaskID {
				p = &d.Plan.Tasks[i]
				break
			}
		}
		if p == nil || t.Worker == "" || (t.Mode != marshal.Native && t.Mode != marshal.Governed) || len(t.Checks) == 0 || len(t.Criteria) == 0 {
			return fmt.Errorf("invalid Marshal task %s", t.PlanTaskID)
		}
		planType := marshal.TaskType(p.Type)
		if planType == "" {
			planType = marshal.TaskChange
		}
		if t.EffectiveType() != planType || (planType != marshal.TaskChange && planType != marshal.TaskInspection && planType != marshal.TaskVerification) {
			return fmt.Errorf("task %s type differs from plan", t.PlanTaskID)
		}
		if !sameStrings(t.Criteria, p.Criteria) || !sameStrings(t.Files, p.Paths) || !sameStrings(t.DependsOn, p.DependsOn) ||
			t.Instructions != p.Instructions || t.ExpectedOutput != p.ExpectedOutput {
			return fmt.Errorf("task %s exceeds plan", t.PlanTaskID)
		}
		commands := make([]string, 0, len(t.Checks))
		for _, c := range t.Checks {
			if strings.TrimSpace(c.Command) == "" || len(c.Criteria) == 0 {
				return errors.New("empty check")
			}
			for _, criterion := range c.Criteria {
				if strings.TrimSpace(criterion) == "" || !containsMarshal(t.Criteria, criterion) {
					return fmt.Errorf("check criterion differs for %s: %q is not one of the task's criteria", t.PlanTaskID, criterion)
				}
			}
			commands = append(commands, c.Command)
		}
		if !sameStrings(commands, d.Plan.Checks[t.PlanTaskID]) {
			return fmt.Errorf("checks differ for %s", t.PlanTaskID)
		}
	}
	return nil
}

// instructionsPresent enforces strict control: every task must carry the
// instructions its worker will be held to.
func instructionsPresent(run marshal.Run, tasks []marshal.Task) error {
	for _, t := range tasks {
		if run.TaskControl(t) != marshal.ControlStrict {
			continue
		}
		if strings.TrimSpace(t.Instructions) == "" {
			return fmt.Errorf("strict control needs instructions for task %s", t.PlanTaskID)
		}
	}
	return nil
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[string]int, len(b))
	for _, value := range b {
		counts[value]++
	}
	for _, x := range a {
		if counts[x] == 0 {
			return false
		}
		counts[x]--
	}
	return true
}

func (s *MarshalService) Recommend(ctx context.Context, runID string, goal marshal.GoalAssessment, inventory marshal.Inventory) (marshal.Recommendation, error) {
	if err := s.requireLifecycleOwner(); err != nil {
		return marshal.Recommendation{}, err
	}
	if err := s.ready(); err != nil {
		return marshal.Recommendation{}, err
	}
	result, err := marshal.Recommend(goal, inventory, router.RouteRequest{})
	if err != nil {
		return result, err
	}
	return result, s.record(ctx, runID, "", events.EventTypeMarshalRecommended, map[string]any{"candidates": len(result.Candidates)})
}

// StartPlanning accepts a model draft only after checking its graph, scopes and checks.
func (s *MarshalService) StartPlanning(ctx context.Context, runID, goal string, budget marshal.Budget) (marshal.Run, error) {
	if err := s.requireLifecycleOwner(); err != nil {
		return marshal.Run{}, err
	}
	if err := s.ready(); err != nil {
		return marshal.Run{}, err
	}
	release, err := s.Store.BeginWorkModeActivity(ctx, s.ProjectID)
	if err != nil {
		return marshal.Run{}, err
	}
	defer release()
	return s.startPlanning(ctx, runID, goal, budget)
}

// The caller holds the planning reservation until the draft commits or fails.
func (s *MarshalService) startPlanning(ctx context.Context, runID, goal string, budget marshal.Budget) (marshal.Run, error) {
	if s.Model == nil || runID == "" || goal == "" {
		return marshal.Run{}, errors.New("missing planning input")
	}
	settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil {
		return marshal.Run{}, err
	}
	if settings.Value.EffectiveWorkMode() == marshal.WorkModeManual {
		return marshal.Run{}, ErrManualStageRequiresOwner
	}
	base, err := gitMarshal(ctx, s.Repository, "rev-parse", "HEAD")
	if err != nil {
		return marshal.Run{}, err
	}
	seen := make(map[planCheckRun]string)
	d, err := s.Model.Draft(ctx, goal)
	if err != nil {
		return marshal.Run{}, maskProviderError(err)
	}
	if err := validateDraft(d); err != nil {
		return marshal.Run{}, err
	}
	if err := s.validatePlanChecks(ctx, runID, base, d.Tasks, seen); err != nil {
		if ctx.Err() != nil {
			return marshal.Run{}, ctx.Err()
		}
		if errors.Is(err, errCheckStoppedByOwner) {
			return marshal.Run{}, err
		}
		d, err = s.Model.Draft(ctx, goal+"\nCorrect the draft checks using these base-run diagnostics: "+err.Error())
		if err != nil {
			return marshal.Run{}, maskProviderError(err)
		}
	}
	d.planChecks = seen
	if s.requireOwner != nil && s.requiresCanonicalGovernedApproval() {
		if _, ok := s.Model.(*MarshalCLI); ok {
			d, err = s.canonicalizeHeadlessDraft(ctx, goal, d, budget)
			if err != nil {
				return marshal.Run{}, err
			}
		}
	}
	return s.StartPlanningFromDraft(ctx, runID, goal, d, budget)
}

// CurrentMarshalRun reads the latest resumable run, or the last closed run.
// Its tasks are saved with the plan before execution creates canonical tasks.
func (r *Runtime) CurrentMarshalRun(ctx context.Context) (string, marshal.Run, error) {
	id, record, err := r.store.LatestMarshalRun(ctx, r.ProjectID())
	return id, record.Value, err
}

// StartPlanningFromDraft treats an interactive CLI draft as model output.
func (s *MarshalService) StartPlanningFromDraft(ctx context.Context, runID, goal string, d MarshalDraft, budget marshal.Budget) (marshal.Run, error) {
	return s.startPlanningFromDraft(ctx, runID, goal, d, budget, nil)
}

func (s *MarshalService) startPlanningFromDraft(ctx context.Context, runID, goal string, d MarshalDraft, budget marshal.Budget, manual *store.ManualGoalBinding) (marshal.Run, error) {
	if err := s.requireLifecycleOwner(); err != nil {
		return marshal.Run{}, err
	}
	if err := s.ready(); err != nil {
		return marshal.Run{}, err
	}
	if runID == "" || goal == "" {
		return marshal.Run{}, errors.New("missing planning input")
	}
	if !marshalIdentifier(runID) {
		return marshal.Run{}, errors.New("invalid run ID")
	}
	if prior, rev, err := s.load(ctx, runID); err == nil && prior.Pause != nil && prior.Pause.Code == marshal.CodePlanCheckFix {
		p, err := s.Store.GetPlan(ctx, prior.PlanID, prior.PlanVersion)
		if err != nil {
			return prior, err
		}
		return s.applyPlanCheckFix(ctx, runID, prior, rev, p, d)
	} else if err != nil && !errors.Is(err, model.ErrNotFound) {
		return prior, err
	}
	if err := validateDraft(d); err != nil {
		return marshal.Run{}, err
	}
	if (manual == nil || !marshal.ManualSafeguardsOptional) && requestsGovernedWork(goal) && !allowsNativeException(goal) {
		for _, task := range d.Tasks {
			if task.Mode == marshal.Native {
				return marshal.Run{}, fmt.Errorf("governed request refuses native task %s without explicit exception", task.PlanTaskID)
			}
		}
	}
	if d.Plan.ProjectID != s.CanonicalPlanProjectID() {
		return marshal.Run{}, errors.New("plan belongs to another project")
	}
	for _, task := range d.Tasks {
		if !marshalIdentifier(task.PlanTaskID) {
			return marshal.Run{}, errors.New("invalid task ID")
		}
	}
	settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil {
		return marshal.Run{}, err
	}
	if (settings.Value.EffectiveWorkMode() == marshal.WorkModeManual) != (manual != nil) {
		return marshal.Run{}, ErrManualStageRequiresOwner
	}
	if err := settings.Value.Validate(); err != nil {
		return marshal.Run{}, err
	}
	if err := instructionsPresent(marshal.Run{Settings: settings.Value}, d.Tasks); err != nil {
		return marshal.Run{}, err
	}
	if manual == nil {
		if prior, rev, err := s.load(ctx, runID); err == nil && CanEditPausedPlan(prior) {
			return s.savePausedPlanDraft(ctx, runID, prior, rev, d)
		} else if err == nil && takesPlanChange(prior) {
			return s.changeOpenPlan(ctx, runID, goal, d)
		} else if err != nil && !errors.Is(err, model.ErrNotFound) {
			return prior, err
		}
	}
	base, err := gitMarshal(ctx, s.Repository, "rev-parse", "HEAD")
	if err != nil {
		return marshal.Run{}, err
	}
	if err := s.preflightDraft(ctx, runID, base, d); err != nil {
		return marshal.Run{}, err
	}
	policySnap := marshal.NewReviewPolicySnapshot(settings.Value.ReviewPolicy, d.Plan.Graph.Digest, "", time.Time{})
	// Read the live test prefix at dispatch so the raw value stays in settings.
	settings.Value.WorkerTestCommand = ""
	settings.Value.WorkerReadDirs = ""
	settings.Value.WorkerAllowCommands = ""
	run := marshal.Run{Compatibility: newMarshalCompatibility(settings.Value.EffectiveWorkMode()), PlanID: d.Plan.ID, PlanVersion: d.Plan.Version, BaseCommit: strings.TrimSpace(base), Settings: settings.Value, GoalBinding: goal, Budget: budget, Tasks: d.Tasks, State: marshal.Drafting, Pack: d.Pack, ReviewPolicy: policySnap}
	for i := range run.Tasks {
		if err := marshal.SetTaskState(&run.Tasks[i], marshal.Queued); err != nil {
			return run, err
		}
		run.Tasks[i].BaseCommit = run.BaseCommit
		run.Tasks[i].Branch = marshalTaskBranch(runID, run.Tasks[i].PlanTaskID, 0)
	}
	var selectionEvent *events.Event
	selections := make([]map[string]any, 0)
	for _, task := range run.Tasks {
		if selection := task.WorkerSelection; selection != nil {
			selections = append(selections, map[string]any{"task_id": task.PlanTaskID,
				"requested_worker": selection.RequestedWorker, "requested_model": selection.RequestedModel,
				"selected_worker": task.Worker, "selected_model": selection.SelectedModel, "reason": selection.Reason})
		}
	}
	if len(selections) > 0 {
		event, eventErr := s.decisionEvent(runID, "", events.EventTypeMarshalRecommended,
			map[string]any{"role": "worker-selection", "selections": selections})
		if eventErr != nil {
			return marshal.Run{}, eventErr
		}
		selectionEvent = &event
	}
	if err = s.Store.SaveMarshalPlanState(ctx, s.ProjectID, runID, d.Plan, 0, run, 0, selectionEvent, manual); err != nil {
		if s.requireOwner != nil && s.requiresCanonicalGovernedApproval() && d.Plan.RequiredProjectContract != nil && errors.Is(err, plan.ErrPlanConflict) {
			return marshal.Run{}, fmt.Errorf("%w: a Process 04 plan already exists for this confirmed Goal; to change or add work in the existing Marshal run, propose /marshal amend <task-id> <change> with an existing task ID as the first word (added work extends that task's scope); otherwise use /goal edit, reconfirm the revised Goal, then start a new draft", err)
		}
		return marshal.Run{}, err
	}
	return run, nil
}

// DiscardDraft cancels the current plan version while retaining the draft and
// its pack for inspection. The active plan and run revision are checked
// together, so discarding a draft cannot race with approving it.
func (s *MarshalService) DiscardDraft(ctx context.Context, runID string) error {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	if run.AmendmentPendingResume {
		return errors.New("revise the amendment to keep working on this paused run")
	}
	if run.State != marshal.Drafting {
		return errors.New("run is not awaiting plan approval")
	}
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return err
	}
	return s.Store.SaveMarshalPlanState(ctx, s.ProjectID, runID, p.Cancel(s.clock()), p.Version, run, rev, nil)
}

func (s *MarshalService) Approve(ctx context.Context, runID string, reviewed ...PlanApprovalSnapshot) (marshal.Run, error) {
	return s.approve(ctx, runID, false, reviewed...)
}

// ApproveAndResumeAmendment applies the reviewed draft and releases its pause
// in the same write. It uses the same approval and admission checks as Approve.
func (s *MarshalService) ApproveAndResumeAmendment(ctx context.Context, runID string, reviewed PlanApprovalSnapshot) (marshal.Run, error) {
	return s.approve(ctx, runID, true, reviewed)
}

func (s *MarshalService) approve(ctx context.Context, runID string, resumeAmendment bool, reviewed ...PlanApprovalSnapshot) (marshal.Run, error) {
	run, rev, err := s.load(ctx, runID)
	if err == nil {
		if err := run.AutoRunLocked(); err != nil {
			return run, err
		}
	}
	if s.RequireArchitectureAcceptance != nil && (err != nil || !deferArchitectureGate(run)) {
		required := err != nil || run.Settings.EffectiveWorkMode() != marshal.WorkModeManual
		if !required {
			p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
			if err != nil {
				return run, err
			}
			required = p.RequiredProjectContract != nil
		}
		if required {
			if err := s.RequireArchitectureAcceptance(ctx); err != nil {
				return marshal.Run{}, err
			}
		}
	}
	if err != nil {
		return run, err
	}
	if err := run.ValidateReviewPolicy(); err != nil {
		return run, err
	}
	if resumeAmendment && (run.State != marshal.Drafting || !run.AmendmentPendingResume || run.PendingAmendment == nil || run.Pause == nil) {
		return run, model.ErrConflict
	}
	// A retry is a read of the existing approval, not another authorization.
	if run.State != marshal.Drafting && run.ApprovalScopeDigest != "" {
		if s.requireOwner != nil && s.requiresCanonicalGovernedApproval() && !run.Process05Bound {
			for _, task := range run.Tasks {
				if task.Mode == marshal.Governed {
					return run, errors.New("historical governed Marshal approval has no canonical Process 05 binding; create a new confirmed Goal and plan")
				}
			}
		}
		return run, nil
	}
	if run.State != marshal.Drafting || s.ApprovalActor == nil {
		return run, errors.New("run is not awaiting plan approval")
	}
	canonicalGoverned := false
	if s.requireOwner != nil && s.requiresCanonicalGovernedApproval() && !run.Process05Bound {
		for _, task := range run.PlanReviewTasks() {
			canonicalGoverned = canonicalGoverned || task.Mode == marshal.Governed
		}
	}
	// A runtime-owned governed worker must enter through the approved Process 04
	// plan. Interactive Marshal drafts have only task/check data; approving one
	// here would record consent for a plan with no provider routes, harness
	// assignments, team or verification obligations. BindApprovedPlan is the
	// supported path and checks those inputs before creating the run.
	if canonicalGoverned {
		if err := s.validateCanonicalGovernedDraft(ctx, run); err != nil {
			return run, fmt.Errorf("governed Marshal draft needs a canonical approved Process 04 plan: %w", err)
		}
	}
	snapshot, err := s.PlanApprovalSnapshot(ctx, runID)
	if err != nil {
		return run, err
	}
	if len(reviewed) > 0 && reviewed[0] != snapshot {
		return run, errors.New("plan pack or destination changed; review and approve again")
	}
	user, err := s.ApprovalActor(ctx, runID, "plan")
	if err != nil || user == "" {
		return run, errors.New("plan approval is unavailable")
	}
	current, err := s.PlanApprovalSnapshot(ctx, runID)
	if err != nil {
		return run, err
	}
	if current != snapshot {
		return run, errors.New("plan pack or destination changed; review and approve again")
	}
	pack, err := s.refreshPlanPack(runID, run)
	if err != nil {
		return run, err
	}
	if packDigest(pack) != snapshot.PackDigest {
		return run, errors.New("plan pack changed; review and approve again")
	}
	run.Repository, run.TargetRef = snapshot.Repository, snapshot.TargetRef
	run.Pack = pack
	if err := validateRunDesignReview(run); err != nil {
		return run, err
	}
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return run, err
	}
	if run.PendingAmendment != nil && run.Process05Bound && snapshot.CanonicalScopeDigest == "" {
		return run, fmt.Errorf("Process 04 amendment is not executable: %s", strings.Join(planExecutionBlockers(p), "; "))
	}
	approved, err := p.Approve(s.clock())
	if err != nil {
		return run, err
	}
	if canonicalGoverned {
		if err := s.validateCanonicalGovernedDraft(ctx, run); err != nil {
			return run, err
		}
		bound, e := s.canonicalBoundRun(ctx, runID, approved, run)
		if e != nil {
			return run, e
		}
		bound.Repository, bound.TargetRef = run.Repository, run.TargetRef
		run = bound
		if snapshot.CanonicalScopeDigest == "" || snapshot.CanonicalScopeDigest != approved.ApprovalScopeDigest {
			return run, errors.New("Process 04 approval scope changed; review again")
		}
	}
	var removed []string
	if draft := run.PendingAmendment; draft != nil {
		source := run
		source.PlanVersion = draft.SourcePlanVersion
		var tasks []marshal.Task
		tasks, removed, err = s.mapPausedPlanTasks(ctx, runID, source, draft.Tasks, rev)
		if err != nil {
			return run, err
		}
		run.Tasks = tasks
		run.TaskArtifactRevision = nextTaskArtifactRevision(source, rev)
		run.PendingAmendment = nil
	}
	run.PlanVersion = p.Version + 1
	planDigest := approved.ApprovalScopeDigest
	if planDigest == "" {
		planDigest = approved.Graph.Digest
	}
	run.ReviewPolicy = marshal.NewReviewPolicySnapshot(run.EffectiveReviewPolicy(), planDigest, user, s.clock())
	if err := run.ValidateReviewPolicy(); err != nil {
		return run, err
	}
	run.ApprovalScopeDigest = marshalApprovalDigest(approved.ApprovalScopeDigest, run)
	run.GoverningDigest, err = governingDigest(s.Repository)
	if err != nil {
		return run, err
	}
	run.State = marshal.Approved
	if resumeAmendment || run.Pause != nil && run.AmendmentPendingResume &&
		(run.Pause.Code == marshal.CodePlanCheckFix || run.Pause.Code == marshal.CodeOwnerChange) {
		run.Pause = nil
		run.AmendmentPendingResume = false
		if !slices.ContainsFunc(run.Tasks, func(task marshal.Task) bool {
			return task.State != marshal.Merged && task.State != marshal.Cancelled
		}) {
			// The approved plan asks for nothing more: back to delivery.
			run.State = marshal.Verifying
		}
	} else if run.AmendmentPendingResume {
		run.State = marshal.AwaitingUser
	}
	if !OwnerDeliveryRequired(run) && run.Settings.AcceptanceMode == marshal.AcceptMarshal {
		// Standing delivery is a separate approval question from plan approval.
		if actor, e := s.ApprovalActor(ctx, runID, "standing-close:"+run.ApprovalScopeDigest); e == nil && actor != "" {
			run.CloseAuthorization = closeAuthorization(run, actor)
		}
	}
	if ownerTaskEditEvent(ctx, run) != nil {
		// The edit already records the owner's decision. This revision binds
		// the new scope for dispatch and verification.
		return run, s.Store.SaveMarshalPlanState(ctx, s.ProjectID, runID, approved, p.Version, run, rev, nil)
	}
	eventData := map[string]any{"plan_version": run.PlanVersion}
	if len(removed) != 0 {
		eventData["removed_tasks"] = removed
	}
	event, err := s.decisionEvent(runID, "", events.EventTypeMarshalPlanApproved, eventData)
	if err != nil {
		return run, err
	}
	return run, s.Store.SaveMarshalPlanState(ctx, s.ProjectID, runID, approved, p.Version, run, rev, &event)
}

// gitMarshal runs the runtime's own git commands: worktrees, merges and the
// target fast-forward. Task branches carry worker-written content, so hooks,
// external diff drivers and pagers are disabled; otherwise merging a hand-in
// could run commands the worker chose, outside any worker sandbox.
func gitMarshal(ctx context.Context, dir string, args ...string) (string, error) {
	// Every worktree added here is detached, so adding it again is safe.
	if len(args) > 1 && args[0] == "worktree" && (args[1] == "add" || args[1] == "list") {
		var out string
		err := hostgit.AwaitRegistrations(ctx, func() (err error) {
			out, err = gitMarshalOnce(ctx, dir, args...)
			return err
		})
		return out, err
	}
	return gitMarshalOnce(ctx, dir, args...)
}

func gitMarshalOnce(ctx context.Context, dir string, args ...string) (string, error) {
	cmd, err := hostgit.Command(ctx, dir, args...)
	if err != nil {
		return "", err
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// marshalApprovalDigest binds the plan scope, check mappings, worker modes and budget,
// the control level and the plan pack the person approved. Optional fields
// without a value are omitted from the encoding.
func marshalApprovalDigest(planDigest string, run marshal.Run) string {
	control := run.Settings.EffectiveControl()
	if control == marshal.ControlFree {
		control = ""
	}
	pack := ""
	if run.Pack != nil {
		pack = run.Pack.Digest
	}
	types := map[string]marshal.TaskType{}
	modes := map[string]marshal.WorkerMode{}
	checks := map[string][]marshal.Check{}
	imported := map[string]*marshal.ImportedResult{}
	for _, task := range run.Tasks {
		if task.Type != "" {
			types[task.PlanTaskID] = task.Type
		}
		modes[task.PlanTaskID] = task.Mode
		if task.ImportedResult != nil {
			imported[task.PlanTaskID] = task.ImportedResult
		}
		checks[task.PlanTaskID] = task.Checks
	}
	var reviewPolicy *marshal.ReviewPolicy
	if rp := run.EffectiveReviewPolicy(); !rp.IsDefault() {
		reviewPolicy = &rp
	}
	data, _ := json.Marshal(struct {
		Plan                              string
		Repository, BaseCommit, TargetRef string `json:",omitempty"`
		Budget                            marshal.Budget
		Control                           marshal.Control                    `json:",omitempty"`
		ReviewPolicy                      *marshal.ReviewPolicy              `json:",omitempty"`
		Pack                              string                             `json:",omitempty"`
		Modes                             map[string]marshal.WorkerMode      `json:",omitempty"`
		Checks                            map[string][]marshal.Check         `json:",omitempty"`
		Imported                          map[string]*marshal.ImportedResult `json:",omitempty"`
		Types                             map[string]marshal.TaskType        `json:",omitempty"`
	}{planDigest, run.Repository, run.BaseCommit, run.TargetRef, run.Budget, control, reviewPolicy, pack, modes, checks, imported, types})
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func runDesignDraftDigest(run marshal.Run) string {
	type taskSummary struct {
		ID             string
		Title          string
		Type           marshal.TaskType
		Worker         string
		Mode           marshal.WorkerMode
		Control        marshal.Control
		Components     []string
		DependsOn      []string
		Files          []string
		Criteria       []string
		Checks         []marshal.Check
		Instructions   string
		ExpectedOutput string
	}
	reviewTasks := run.PlanReviewTasks()
	tasks := make([]taskSummary, 0, len(reviewTasks))
	for _, t := range reviewTasks {
		tasks = append(tasks, taskSummary{
			ID: t.PlanTaskID, Title: t.Title, Type: t.EffectiveType(),
			Worker: t.Worker, Mode: t.Mode, Control: t.Control,
			Components: t.Components, DependsOn: t.DependsOn,
			Files: t.Files, Criteria: t.Criteria, Checks: t.Checks,
			Instructions: t.Instructions, ExpectedOutput: t.ExpectedOutput,
		})
	}
	packSum := ""
	if run.Pack != nil {
		packSum = planPackDigest(*run.Pack)
	}
	raw, _ := json.Marshal(struct {
		Goal       string
		BaseCommit string
		PackDigest string `json:",omitempty"`
		Tasks      []taskSummary
	}{run.GoalBinding, run.BaseCommit, packSum, tasks})
	return marshal.DesignDraftDigest(string(raw))
}

func validateRunDesignReview(run marshal.Run) error {
	rp := run.EffectiveReviewPolicy()
	if rp.Design == marshal.DesignReviewRequired && run.DesignReview == nil {
		return errors.New("design review receipt is required before approval")
	}
	if run.DesignReview != nil {
		if err := run.DesignReview.ValidateForDraft(runDesignDraftDigest(run)); err != nil {
			return err
		}
	}
	return nil
}

// RunDesignDraftDigest returns the canonical draft digest bound to design review receipts.
func (s *MarshalService) RunDesignDraftDigest(ctx context.Context, runID string) (string, error) {
	run, _, err := s.readRun(ctx, runID)
	if err != nil {
		return "", err
	}
	return runDesignDraftDigest(run), nil
}

// RecordDesignReview attaches a fresh-session design review receipt bound to the
// run's exact current draft digest before approval.
func (s *MarshalService) RecordDesignReview(ctx context.Context, runID string, receipt marshal.DesignReviewReceipt) (marshal.Run, error) {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return run, err
	}
	if err := run.ValidateReviewPolicy(); err != nil {
		return run, err
	}
	if run.State != marshal.Drafting {
		return run, errors.New("design review receipt can only be attached to a drafting run")
	}
	if err := receipt.ValidateForDraft(runDesignDraftDigest(run)); err != nil {
		return run, err
	}
	if err := s.runtime.persistArchitectureFindings(ctx, designReviewObservations(receipt)); err != nil {
		return run, err
	}
	copyReceipt := receipt
	run.DesignReview = &copyReceipt
	return run, s.save(ctx, runID, run, rev)
}

var marshalIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func marshalIdentifier(id string) bool { return marshalIDPattern.MatchString(id) }
