package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/opencodecli"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectknowledge"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/verification"
	"github.com/Zen1th53/marshal/internal/worker"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/worktree"
)

type MarshalDispatch struct {
	Driver      driver.Driver
	Handle      *driver.Handle
	TaskID      string
	Started     time.Time
	Deadline    time.Time
	codexHomeID string
	measured    *workerMeasure
}

func (s *MarshalService) Dispatch(ctx context.Context, runID, taskID, brief string) (MarshalDispatch, error) {
	return s.dispatchWithBrief(ctx, runID, taskID, brief, nil)
}

func (s *MarshalService) dispatchWithBrief(ctx context.Context, runID, taskID, brief string, builder MarshalBrief, rebuildActor ...string) (dispatch MarshalDispatch, retErr error) {
	rebuildBy := ""
	if len(rebuildActor) > 0 {
		rebuildBy = rebuildActor[0]
	}
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return MarshalDispatch{}, err
	}
	manualWall := manualBuildWallOf(ctx)
	if s.RequireArchitectureAcceptance != nil && !standaloneManualRun(run) && !s.defersArchitecture(ctx, run) {
		if err := s.RequireArchitectureAcceptance(ctx); err != nil {
			return MarshalDispatch{}, err
		}
	}
	if err := run.ValidateReviewPolicy(); err != nil {
		return MarshalDispatch{}, err
	}
	run, rev, err = s.observeMarshalCompatibility(ctx, runID, run, rev)
	if err != nil {
		return MarshalDispatch{}, err
	}

	if run.State == marshal.AwaitingUser && run.Pause != nil && run.Pause.Code == marshal.CodeStaleBase {
		if idx := taskIndex(run, taskID); idx >= 0 {
			if _, baseErr := s.admitLaunchBase(ctx, runID, run, run.Tasks[idx], launchBasePinFromOp(run.Operation, taskID)); baseErr != nil {
				return MarshalDispatch{}, baseErr
			}
		}
	}
	if run.State == marshal.AwaitingUser && run.Pause != nil && run.Pause.Code == marshal.CodeGitIdentity &&
		run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && s.Repository != "" {
		// In Manual mode the owner's build order is the go-ahead: once Git
		// has the identity this pause asked for, the order clears the pause
		// and builds. The owner used to need a resume and then the build
		// again, and the Marshal chat could not resume at all.
		if key, idErr := missingGitIdentity(ctx, s.Repository); idErr == nil && key != "" {
			// Still missing: say so, not a bare "dispatch is paused".
			return MarshalDispatch{}, fmt.Errorf("Git still has no %s here, so MARSHAL cannot commit the work and did not start it. Set your name and email, then build again:\n%s", key, gitIdentityInstruction)
		} else if idErr == nil && key == "" {
			resume := run.Pause.ResumeState
			if resume == "" || resume == marshal.AwaitingUser || resume == marshal.Drafting || resume == marshal.Closed {
				resume = marshal.Approved
			}
			run.State, run.Pause = resume, nil
			if err := s.save(ctx, runID, run, rev); err != nil {
				return MarshalDispatch{}, err
			}
			rev++
		}
	}
	if run.State != marshal.Approved && run.State != marshal.Dispatching && run.State != marshal.Reviewing && run.State != marshal.Merging {
		return MarshalDispatch{}, errors.New("dispatch is paused")
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return MarshalDispatch{}, model.ErrNotFound
	}
	release, err := s.claimTask(runID, run.Tasks[i])
	if err != nil {
		return MarshalDispatch{}, err
	}
	defer release()
	ownerRebuild := rebuildBy != ""
	interruptedRetry := run.Tasks[i].InterruptedRetry != 0
	automaticRetry := interruptedRetry || isExtremeBuild && run.Settings.EffectiveWorkMode() != marshal.WorkModeManual &&
		(run.Tasks[i].State == marshal.Returned && run.Tasks[i].WaitForTask == "" || run.Tasks[i].State == marshal.Reassigned)
	if automaticRetry {
		if err := s.checkFreshRetry(ctx, runID, run, rev, i); err != nil {
			return MarshalDispatch{}, err
		}
	}
	// A provider is checked by MARSHAL itself the first time work is routed
	// to it, here on the path every dispatch takes (Auto rounds and Manual
	// builds) and before the admission below could refuse it as unchecked. A
	// failed check stops only this task. An owner rebuild is the owner's own
	// order on a hand-in and is not checked first.
	ctx = withFirstUseMemo(ctx)
	roleDispatch := s.roleDispatch(run, run.Tasks[i])
	if !ownerRebuild && !roleDispatch {
		if err := s.firstUseBeforeAdmission(ctx, runID, run, i); err != nil {
			return MarshalDispatch{}, err
		}
	}
	checkedWorker := run.Tasks[i].Worker
	// This first pass refuses what it must, but tells the owner nothing
	// yet: the provider that builds is known only after the provider
	// admission below (limits, sign-in, a move of an unpinned task). The
	// pass after it gives the not-checked notice for that provider.
	if err := s.executionAdmission(holdManualBuildNotes(ctx), runID, taskID, run); err != nil {
		var pending *ProviderNotCheckedError
		if !roleDispatch || !errors.As(err, &pending) {
			return MarshalDispatch{}, err
		}
	}
	handedIn := run
	if ownerRebuild {
		if run.Tasks[i].State != marshal.HandedIn {
			return MarshalDispatch{}, errors.New("task no longer has a hand-in to rebuild")
		}
		// Admit the prospective return without changing the stored hand-in.
		run.Tasks = slices.Clone(run.Tasks)
		run.Tasks[i].ReturnsByAgent = maps.Clone(run.Tasks[i].ReturnsByAgent)
		if err := applyOwnerRebuildReturn(&run.Tasks[i]); err != nil {
			return MarshalDispatch{}, err
		}
		if run.CloseAuthorization != nil {
			auth := *run.CloseAuthorization
			run.CloseAuthorization = &auth
		}
	}
	t := &run.Tasks[i]
	skipChecks := skipManualChecks(ctx, run)
	if err := validateMarshalTaskIdentity(runID, *t); err != nil {
		return MarshalDispatch{}, err
	}
	if t.State != marshal.Queued && t.State != marshal.Returned && t.State != marshal.Reassigned {
		return MarshalDispatch{}, errors.New("task is not ready")
	}
	if err := s.restoreOwnerRebuild(ctx, runID, t); err != nil {
		return MarshalDispatch{}, err
	}
	if t.KeptWork != "" && !ownerRebuildWorkspace(ctx, *t) {
		// Unfinished work of a timed-out build is carried onto the run's
		// current work (or saved aside) before admission checks the base.
		if run, rev, err = s.carryManualKeptWork(ctx, runID, run, rev, i); err != nil {
			return MarshalDispatch{}, err
		}
		handedIn = run
		t = &run.Tasks[i]
	}
	if t.OwnerWork != nil && !ownerRebuild {
		if run, rev, err = s.saveOwnerWork(ctx, runID, run, rev, i); err != nil {
			return MarshalDispatch{}, err
		}
		handedIn = run
		t = &run.Tasks[i]
	}
	// A governed worker receives its plan note inside a bounded brief; one
	// that cannot fit is refused here rather than launched without it.
	if t.Mode == marshal.Governed {
		if err := validateGovernedPlanNotes(run.Pack, []marshal.Task{*t}); err != nil {
			return MarshalDispatch{}, err
		}
	}
	if s.requiredContextDispatch != nil {
		if err := s.requiredContextDispatch(ctx, run, *t); err != nil {
			return MarshalDispatch{}, err
		}
	}
	if adm, blocked := unmergedDependencyAdmission(run, *t); blocked {
		return MarshalDispatch{}, &DispatchAdmissionError{Admission: adm}
	}
	// Validate delivery target, repository, plan/scope, authority, merged
	// dependencies, and private integration head before any failover mutation,
	// worktree preparation, or process launch.
	if _, err := s.admitLaunchBase(ctx, runID, run, *t, nil); err != nil {
		return MarshalDispatch{}, err
	}
	if err := s.admitPriorResult(ctx, runID, run, *t); err != nil {
		return MarshalDispatch{}, err
	}
	var providerAdmission providerDispatch
	if ownerRebuild {
		providerAdmission, err = s.prepareProviderDispatch(ctx, runID, &run, i, brief)
		// The stored task keeps its hand-in, and /marshal reassign does not
		// apply to a handed-in task: the refusal must not offer it.
		var chosen *OwnerWorkerError
		if errors.As(err, &chosen) {
			chosen.Fixed = marshal.HandedIn
		}
	} else if roleDispatch {
		// Stage a possible switch, then require the full gate on the checked
		// provider before persisting any reassignment or opening a lane.
		providerAdmission, err = s.prepareProviderDispatch(ctx, runID, &run, i, brief)
		if err == nil && providerAdmission.commit != nil {
			admissionCtx := context.WithValue(ctx, stagedBuilderKey{}, run.Tasks[i].Worker)
			if err = s.executionAdmission(admissionCtx, runID, taskID, run); err == nil {
				rev, err = providerAdmission.commit(rev)
			}
		}
	} else {
		rev, providerAdmission, err = s.admitProviderDispatch(ctx, runID, &run, rev, i, brief)
	}
	// The owner's rebuild of a hand-in is refused with the reason and leaves
	// the run as it is, as for a missing Git identity: the earlier hand-in
	// stays mergeable and nothing would lift a limit or model-choice pause
	// on it.
	if errors.Is(err, errSafetyProviderLimit) && !ownerRebuild {
		current, revision, loadErr := s.load(ctx, runID)
		if loadErr != nil {
			return MarshalDispatch{}, errors.Join(err, loadErr)
		}
		if current.State != marshal.AwaitingUser {
			limitPause := safetyPause(marshal.CodeSafetyProviderLimit, taskID, boundedRedacted(err.Error(), runNoticeDetailLimit), current.State)
			// When the limit should lift: the runtime recovers this pause by
			// itself at that time (limit_recovery_extreme.go).
			limitPause.Until = limitPauseUntil(err, s.clock())
			pauseMarshal(&current, limitPause)
			if saveErr := s.save(ctx, runID, current, revision); saveErr != nil {
				return MarshalDispatch{}, errors.Join(err, saveErr)
			}
		}
		return MarshalDispatch{}, marshalPauseError(current)
	}
	if err != nil {
		pause := marshal.Pause{TaskID: taskID, ResumeState: run.State, Code: marshal.CodeDispatchFailed, Action: marshal.PauseResume}
		if !ownerRebuild && modelChoicePause(&pause, err) {
			current, revision, readErr := s.load(ctx, runID)
			if readErr != nil {
				return MarshalDispatch{}, errors.Join(err, readErr)
			}
			pause.ResumeState = current.State
			pauseMarshal(&current, pause)
			err = errors.Join(err, s.save(ctx, runID, current, revision))
		}
		return MarshalDispatch{}, err
	}
	if !roleDispatch && !ownerRebuild && run.Tasks[i].Worker != checkedWorker {
		// Provider admission moved the task to another provider: that one is
		// checked by itself too, before the admission below judges it.
		if err := s.firstUseBeforeAdmission(ctx, runID, run, i); err != nil {
			return MarshalDispatch{}, err
		}
	}
	if providerAdmission.commit == nil {
		if err := s.executionAdmission(ctx, runID, taskID, run); err != nil {
			return MarshalDispatch{}, err
		}
	}
	if err := checkDispatchAdmission(run, *t, i); err != nil {
		return MarshalDispatch{}, err
	}
	undoRecovery, err := s.reserveRecoveryStart(ctx, runID, run, *t, providerAdmission.model)
	if err != nil {
		return MarshalDispatch{}, err
	}
	keepRecovery := false
	defer func() {
		if !keepRecovery {
			undoRecovery()
		}
	}()
	d := s.Drivers[t.Worker]
	if t.Mode == marshal.Governed && s.GovernedDrivers != nil {
		d = s.GovernedDrivers[t.Worker]
	}
	if governed, ok := d.(driver.Governed); ok && governed.Check == nil && s.GovernedCheck != nil {
		governed.Check = func(ctx context.Context, req driver.Request, dir, command string) marshal.CommandRecord {
			return s.GovernedCheck(ctx, runID, req.Task.PlanTaskID, req.Task.Worker, dir, command)
		}
		d = governed
	}
	if d == nil {
		return MarshalDispatch{}, fmt.Errorf("no driver for %s", t.Worker)
	}
	if d.Mode() != t.Mode {
		return MarshalDispatch{}, fmt.Errorf("worker %s has %s driver, task requires %s", t.Worker, d.Mode(), t.Mode)
	}
	if err := s.refuseDispatchWithoutGitIdentity(ctx, runID, run, rev, *t, ownerRebuild); err != nil {
		return MarshalDispatch{}, err
	}
	approvedPlan, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return MarshalDispatch{}, err
	}
	if ownerRebuild {
		// The rebuild has passed admission for the selected driver. Record
		// the return history that the worker brief will quote.
		old := handedIn.Tasks[i]
		attempt := 1 + old.EvidenceAttemptBase + taskReturns(old)
		review := marshal.Review{Reviewer: rebuildBy, Verdict: marshal.VerdictReturn, Reasons: []string{ownerRebuildReason}}
		if stored, err := s.Store.GetMarshalReview(ctx, runID, taskID, attempt); err == nil && s.isPrimaryReview(stored.Value) {
			review = stored.Value
		} else if err != nil && !errors.Is(err, model.ErrNotFound) {
			return MarshalDispatch{}, err
		}
		if _, err := s.finishMarshalReturn(ctx, runID, handedIn, rev, i, review, map[string]any{"returned_by": rebuildBy, "owner_rebuild": true}); err != nil {
			return MarshalDispatch{}, err
		}
		rev++
		if providerAdmission.commit != nil {
			rev, err = providerAdmission.commit(rev)
			if err != nil {
				return MarshalDispatch{}, err
			}
			// The gate observes the reassigned worker from the stored run.
			if err := s.executionAdmission(ctx, runID, taskID, run); err != nil {
				return MarshalDispatch{}, err
			}
		}
	}
	modelName := providerAdmission.model
	if c := providerAdmission.choice; c != nil && c.ModelArg != modelName && modelName != "" {
		// A different model may have a different effort interface.
		providerAdmission.choice = nil
	}
	if modelName == "" && (t.Mode == marshal.Governed || providerAdmission.choice == nil || providerAdmission.choice.EffortArg == "") {
		if route, ok := approvedPlan.Routes[t.PlanTaskID]; ok && marshalHarnessName(route.Provider) == marshalHarnessName(t.Worker) {
			modelName = route.Model
		}
	}
	brief = providerFailoverBrief(*t, brief)
	prevTaskBase := t.BaseCommit
	pin, err := s.admitLaunchBase(ctx, runID, run, *t, nil)
	if err != nil {
		return MarshalDispatch{}, err
	}
	buildHead := pin.IntegrationHead
	if len(pin.MergedDependencyHeads) > 0 {
		buildHead = pin.AdmittedBaseCommit
	}
	// A sibling can merge while an interrupted lane waits to restart.
	// Keep its unsubmitted worktree intact and open a new branch on the
	// admitted head. Never continue the old checkout under a new base.
	movedLane := interruptedRetry && reworkInTaskLane(run, *t) && t.BaseCommit != pin.AdmittedBaseCommit &&
		t.ResultCommit == "" && t.FailedAttemptCommit == "" && t.RebuildSeed == nil && t.QuarantinedRef == ""
	rebuildWorkspace := pin.RebuildWorkspace || movedLane
	pin.RebuildWorkspace = rebuildWorkspace
	var replay *worktree.Replay
	if rebuildWorkspace && !movedLane {
		replay, err = s.manualRebuildReplay(ctx, runID, *t, pin.AdmittedBaseCommit)
		if err != nil {
			return MarshalDispatch{}, err
		}
	}
	fresh := !rebuildWorkspace && (t.ResultCommit != "" || t.FailedAttemptCommit != "") &&
		(t.State == marshal.Reassigned || reworkInTaskLane(run, *t) || s.rebuildTaskOnHead(ctx, *t, buildHead))
	// Work that goes on from a hand-in has the owner's work in it already.
	carried, fromBase := replay, fresh || t.ResultCommit == "" && t.FailedAttemptCommit == "" || run.Process05Bound && run.Process05Parallel
	if carried == nil && fromBase && (!rebuildWorkspace || movedLane) {
		carried = ownerReplay(*t, pin.AdmittedBaseCommit)
	}
	t.BaseCommit = pin.AdmittedBaseCommit
	testSettings := run.Settings
	var commands, readDirs []string
	if marshal.ManualSafeguardsOptional {
		saved, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
		if err != nil {
			return MarshalDispatch{}, err
		}
		testSettings.WorkerTestCommand = saved.Value.WorkerTestCommand
		switch marshal.WorkerProviderID(t.Worker) {
		case "agy", "claude":
			commands, err = marshal.WorkerGrants(saved.Value.WorkerAllowCommands, false)
			if err != nil {
				return MarshalDispatch{}, err
			}
			readDirs, err = marshal.WorkerGrants(saved.Value.WorkerReadDirs, true)
			if err != nil {
				return MarshalDispatch{}, err
			}
		}
	}
	testCommand, testInstruction := manualWorkerTestInstruction(testSettings)
	displayInstruction := testInstruction
	if testCommand != "" {
		displayInstruction = workerTestInstruction(marshal.DisplayWorkerTestCommand(testCommand))
	}
	var keptBrief string
	var keptMerge bool
	var briefContext BriefContext
	taskForBrief := *t
	if carried != nil {
		keptBrief = carried.Brief()
	}
	if builder != nil {
		// Admission can reassign a cooling provider. Recall only for the final
		// admitted actor and the frozen execution base, never an earlier brief.
		briefContext, err = s.briefContextFromTask(ctx, runID, run, *t, true)
		if err != nil {
			return MarshalDispatch{}, err
		}
		if skipChecks {
			taskForBrief.Checks = nil
		}
		brief, err = fitWorkerBrief(taskForBrief, briefContext, builder, marshalWorkerBriefBytes-len(keptBrief)-len(testInstruction))
		if err != nil {
			return MarshalDispatch{}, err
		}
	}
	// A default-edition Manual build that ran out of time left its work in
	// the task's worktree: this build continues there, on the same base.
	continueInterrupted := interruptedRetry && !fresh && !rebuildWorkspace
	continueKept := !rebuildWorkspace && standaloneManualRun(run) && t.KeptWork != "" && t.ResultCommit == "" && t.FailedAttemptCommit == ""
	// A Manual build that starts from the base gets the owner's work here, a
	// stopped one in a new folder. A governed driver puts it into its own checkout.
	ownerApply := carried != nil && carried.Owner && !rebuildWorkspace && standaloneManualRun(run) && d.Mode() != marshal.Governed &&
		!continueInterrupted && !continueKept
	ownerStart := ownerApply && t.ResultCommit == "" && t.FailedAttemptCommit == ""
	if continueInterrupted && t.BaseCommit != prevTaskBase {
		return MarshalDispatch{}, fmt.Errorf("task %s: the approved base changed before its retained work could be resumed", taskID)
	}
	if continueKept {
		if t.BaseCommit != prevTaskBase {
			return MarshalDispatch{}, fmt.Errorf("task %s: the run's work changed while its build was starting; build it again and it continues from its kept work in %s", taskID, t.KeptWork)
		}
		if keptWorkMerging(ctx, t.KeptWork) {
			keptMerge = true
			keptBrief = manualKeptConflictBrief
		}
		keptBrief = manualKeptWorkBrief + keptBrief
	}
	if continueInterrupted {
		keptBrief = "Inspect Git status and the existing changes in this worktree before continuing the interrupted work. Preserve the earlier attempt's work.\n\n" + keptBrief
	}
	next := run
	next.Tasks = append([]marshal.Task(nil), run.Tasks...)
	if automaticRetry {
		recordFreshRetry(&next.Tasks[i])
	}
	next.Tasks[i].KeptWork = ""
	next.Tasks[i].InterruptedRetry = 0
	next.Tasks[i].HoneypotRequired = t.Mode == marshal.Governed && s.HandInGuard != nil
	if err := marshal.SetTaskState(&next.Tasks[i], marshal.Dispatched); err != nil {
		return dispatch, err
	}
	if s.LaunchSupervisor != nil && !s.supervisesLaunch(d) {
		// A driver that cannot hold its worker launches directly, unslotted.
		t.LaunchKey = ""
		next.Tasks[i].LaunchKey = ""
	} else if s.LaunchSupervisor != nil {
		// Reuse the key of a launch recovery proved never started. A key whose
		// worker ran and is gone belongs to that worker, as after a Stop in the
		// moment it started: a new start under it is refused every time.
		if j := run.SlotIndex(t.LaunchKey); (j < 0 || !run.Slots[j].Active()) && s.launchExited(t.LaunchKey) {
			t.LaunchKey = ""
		}
		if t.LaunchKey == "" {
			key, err := model.NewID("marshal-launch-")
			if err != nil {
				return MarshalDispatch{}, err
			}
			t.LaunchKey = key
		}
		next.Tasks[i].LaunchKey = t.LaunchKey
	}
	finishProviderFailoverDispatch(&next.Tasks[i])
	next.Tasks[i].OwnerRebuildPending = false
	next.Tasks[i].WaitForTask = ""
	if ownerStart {
		next.Tasks[i].Branch = marshalTaskBranch(runID, taskID, rev+1)
	}
	if rebuildWorkspace {
		next.Tasks[i].Branch = marshalTaskBranch(runID, taskID, rev+1)
		next.Tasks[i].RebuildSeed = nil
		if replay != nil {
			next.Tasks[i].RebuildSeed = &marshal.RebuildSeed{BaseCommit: replay.Base, ResultCommit: replay.Result}
		}
	}
	if fresh || rebuildWorkspace {
		next.Tasks[i].ResultCommit = ""
		next.Tasks[i].FailedAttemptCommit = ""
	}
	next.State = marshal.Dispatching
	dispatchBrief := keptBrief + displayInstruction + brief
	briefSum := sha256.Sum256([]byte(dispatchBrief))
	launchPin := cloneLaunchBasePin(&pin)
	launchPin.ProcessStarted = false
	opDir := filepath.Join(s.Worktrees, taskArtifactID(runID, next.Tasks[i]))
	eventData := map[string]any{
		"worker":               t.Worker,
		"brief":                dispatchBrief,
		"brief_sha256":         hex.EncodeToString(briefSum[:]),
		"delivery_ref":         launchPin.DeliveryRef,
		"delivery_commit":      launchPin.DeliveryCommit,
		"approved_base_commit": launchPin.ApprovedBaseCommit,
		"admitted_base_commit": launchPin.AdmittedBaseCommit,
	}
	if skipChecks {
		eventData["checks_omitted"] = true
	}
	if modelName != "" {
		eventData["model"] = modelName
	}
	if t.HasOwnerWorker() && (modelName == "" || s.WorkerModels == nil) && s.RecordActivity != nil {
		s.RecordActivity("Warning: using the owner's worker " + t.Worker + " without a confirmed strong model.")
	} else if modelName != "" {
		chosen := modelName
		if !t.HasOwnerWorker() {
			chosen = explicitWorkerModel(*t, s.projectSettingsSnapshot(ctx, run.Settings), providerAdmission.choice)
		}
		s.warnRoleModel("builder", marshal.WorkerProviderID(t.Worker), chosen)
	}
	if c := providerAdmission.choice; c != nil {
		if c.Model != "" {
			eventData["model"] = c.Model
		}
		if c.Effort != "" {
			eventData["effort"] = c.Effort
		}
	}
	if launchPin.IntegrationHead != "" {
		eventData["integration_head"] = launchPin.IntegrationHead
	}
	if len(launchPin.MergedDependencyHeads) > 0 {
		eventData["merged_dependency_heads"] = launchPin.MergedDependencyHeads
	}
	// The approved base and the attempt base stay separate; a returned
	// attempt names the verified prior result it carries forward.
	eventData["attempt"] = 1 + t.EvidenceAttemptBase + taskReturns(*t)
	eventData["attempt_base"] = t.BaseCommit
	eventData["plan_digest"] = run.ApprovalScopeDigest
	if replay != nil {
		eventData["prior_result"] = replay.Result
		eventData["prior_result_ref"] = priorResultRef(runID, taskID, replay.Result)
	} else if rebuildWorkspace {
		eventData["from_scratch"] = true
	} else if !fresh && t.State == marshal.Returned && t.ResultCommit != "" && t.FailedAttemptCommit == "" {
		eventData["prior_result"] = t.ResultCommit
		eventData["prior_result_ref"] = priorResultRef(runID, t.PlanTaskID, t.ResultCommit)
	}
	if carried != nil && carried.Owner {
		eventData["owner_work"] = carried.Result
	}
	op := &marshal.LifecycleOperation{
		Kind:       "launch",
		TaskID:     taskID,
		Dir:        opDir,
		Before:     launchPin.DeliveryCommit,
		After:      launchPin.AdmittedBaseCommit,
		Target:     launchPin.DeliveryRef,
		LaunchBase: launchPin,
		Next:       &next,
		Event:      events.Event{Type: events.EventTypeMarshalTaskDispatched, Data: eventData},
	}
	if err := s.slotFault("reserve"); err != nil {
		return MarshalDispatch{}, err
	}
	// The worker slot is reserved in the same write as the launch intent.
	if err := s.reserveWorkerSlot(&next, next.Tasks[i], rev); err != nil {
		return MarshalDispatch{}, err
	}
	rev, err = s.beginOperation(ctx, runID, run, rev, op)
	if err != nil {
		return MarshalDispatch{}, err
	}
	retainOperation := false
	defer func() {
		if !retainOperation {
			if abandonErr := s.abandonOperation(ctx, runID, op); abandonErr != nil {
				retErr = errors.Join(retErr, abandonErr)
			}
		}
	}()
	if err := s.slotFault("reserved"); err != nil {
		return MarshalDispatch{}, err
	}

	wt := worktree.New(s.Repository, s.Worktrees)
	request := model.WorktreeRequest{TaskID: taskArtifactID(runID, next.Tasks[i]), Branch: next.Tasks[i].Branch, BaseCommit: t.BaseCommit}
	var tree model.Worktree
	// Terminal and host transports wrap the governed driver. Its mode
	// still identifies the separate checkout that owns the replay.
	governedDriver := d.Mode() == marshal.Governed
	if rebuildWorkspace {
		tree, err = wt.Prepare(ctx, request)
		if err == nil && replay != nil {
			// The actual governed runtime owns a separate sandbox worktree.
			if !governedDriver {
				err = wt.ApplyReplay(ctx, tree.Path, *replay)
			}
		}
	} else if ownerStart {
		if tree, err = wt.Prepare(ctx, request); err == nil {
			err = wt.ApplyReplay(ctx, tree.Path, *carried)
		}
	} else if continueInterrupted {
		request.Continue = true
		request.BaseCommit = firstNonEmpty(t.FailedAttemptCommit, firstNonEmpty(t.ResultCommit, t.BaseCommit))
		tree, err = wt.Prepare(ctx, request)
	} else if t.ResultCommit != "" || t.FailedAttemptCommit != "" {
		prior := firstNonEmpty(t.FailedAttemptCommit, t.ResultCommit)
		request.BaseCommit = prior
		tree, err = wt.Resume(ctx, request)
		// A refusal after resetting a Manual rebuild can leave the earlier
		// hand-in under its returned ref with the branch already at the new base.
		if err != nil && fresh {
			ref := returnedTaskRef(runID, *t)
			if saved, refErr := gitMarshal(ctx, s.Repository, "rev-parse", "--verify", ref); refErr == nil && saved == prior {
				request.BaseCommit = t.BaseCommit
				tree, err = wt.Resume(ctx, request)
			}
		}
		if err == nil && fresh {
			err = restartTaskBranch(ctx, s.Repository, runID, t, tree.Path)
			if err == nil && ownerApply {
				err = wt.ApplyReplay(ctx, tree.Path, *carried)
			}
		}
	} else {
		dependent := len(pin.MergedDependencyHeads) > 0
		if prevTaskBase != t.BaseCommit || dependent {
			if err := advanceCleanUnusedTaskWorktree(ctx, wt, s.Repository, opDir, t.Branch, prevTaskBase, run.BaseCommit, t.BaseCommit, dependent); err != nil {
				return MarshalDispatch{}, err
			}
		}
		request.Continue = continueKept
		tree, err = wt.Prepare(ctx, request)
	}
	if err != nil {
		if manualWall != nil && ctx.Err() != nil {
			return MarshalDispatch{}, errors.Join(ctx.Err(), err)
		}
		if t.FailedAttemptCommit != "" {
			retained, retainedRev, loadErr := s.load(context.WithoutCancel(ctx), runID)
			if loadErr == nil {
				retained.Operation = nil // no worker has been launched
				pauseMarshal(&retained, marshal.Pause{Reason: "failed attempt recovery: " + err.Error(),
					Resolutions: []string{"inspect and preserve the retained worktree; restore its recorded branch and commit and resolve dirty changes, then continue"}, ResumeState: run.State, Code: marshal.CodeFailedAttemptRecovery, Action: marshal.PauseResume})
				loadErr = s.save(context.WithoutCancel(ctx), runID, retained, retainedRev)
			}
			err = errors.Join(err, loadErr)
		}
		return MarshalDispatch{}, err
	}
	var scripts []string
	var checkNote string
	if !skipChecks && marshal.WorkerProviderID(t.Worker) != "opencode" {
		scripts, checkNote = driver.WorkerChecks(ctx, tree.Path, t.Checks)
		keptBrief += checkNote
	}
	conflictBrief := ""
	if keptMerge || ownerApply || replay != nil && !governedDriver {
		conflictBrief, err = worktree.ConflictBrief(ctx, tree.Path)
		if err != nil {
			return MarshalDispatch{}, err
		}
		keptBrief += conflictBrief
	}
	briefBudget := marshalWorkerBriefBytes - len(keptBrief) - len(testInstruction)
	if (checkNote != "" || conflictBrief != "") && len(brief) > briefBudget {
		fit := builder
		if fit == nil {
			fit = func(marshal.Task, BriefContext) string { return brief }
		}
		brief, err = fitWorkerBrief(taskForBrief, briefContext, fit, briefBudget)
		if err != nil {
			return MarshalDispatch{}, err
		}
	}
	if s.ProjectContext != nil {
		knowledge, err := s.ProjectContext(ctx, tree.Path, run.GoalBinding+"\n"+t.Title+"\n"+strings.Join(t.Files, " "))
		if errors.Is(err, projectknowledge.ErrContextBudget) {
			// Docs too large for one packet never fail a dispatch.
			knowledge, err = marshalKnowledgeOversizedNote, nil
		} else if errors.Is(err, ErrKnowledgeIndexing) {
			knowledge, err = marshalKnowledgeIndexingNote(err), nil
		}
		if err != nil {
			return MarshalDispatch{}, err
		}
		brief = appendOptionalWorkerKnowledge(brief, knowledge, briefBudget)
	}
	if s.ProjectContext != nil || checkNote != "" || conflictBrief != "" {
		fullEvent, err := s.marshalEventWithBrief(op.Event, keptBrief+displayInstruction+brief)
		if err != nil {
			return MarshalDispatch{}, err
		}
		op.Event = fullEvent
		// Persist the display copy before launch, retaining the existing
		// operation identity and CAS recovery boundary.
		run.Operation = op
		if err := s.save(ctx, runID, run, rev); err != nil {
			return MarshalDispatch{}, err
		}
		rev++
	}
	dispatchCtx := ctx
	deadline := time.Time{}
	if manualWall != nil {
		deadline, _ = ctx.Deadline()
	}
	if s.RequireArchitectureAcceptance != nil && !standaloneManualRun(run) && !s.defersArchitecture(ctx, run) {
		if err := s.RequireArchitectureAcceptance(ctx); err != nil {
			return MarshalDispatch{}, err
		}
	}
	if err := s.boundMarshalEvent(&op.Event); err != nil {
		return MarshalDispatch{}, err
	}
	if _, err := s.admitLaunchBase(ctx, runID, run, *t, op.LaunchBase); err != nil {
		return MarshalDispatch{}, err
	}
	if op.LaunchBase != nil {
		op.LaunchBase.ProcessStarted = true
		pending := run
		pending.Operation = op
		if err := s.save(ctx, runID, pending, rev); err != nil {
			return MarshalDispatch{}, err
		}
		rev++
	}
	if err := dispatchCtx.Err(); err != nil {
		return MarshalDispatch{}, err
	}
	launchTask := *t
	launchTask.Branch = next.Tasks[i].Branch
	launchTask.WorkerChoice = providerAdmission.choice
	req := driver.Request{RunID: runID, Task: launchTask, Worktree: tree.Path, Replay: carried, Brief: keptBrief + testInstruction + brief, Model: modelName, SkipChecks: skipChecks,
		Repository: s.Repository, RecordActivity: s.RecordActivity, CheckScripts: scripts, WorkerAllowCommands: commands, WorkerReadDirs: readDirs,
		Manual: marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual, WorkerTestCommand: testCommand}
	var codexHomeID string
	if marshal.WorkerProviderID(t.Worker) == "codex" {
		if home, err := providerspec.Must("codex").StateDirIn(nil, s.Repository); err == nil {
			dispatchCtx = workerenv.WithCodexHome(dispatchCtx, home)
			codexHomeID = usage.CodexHomeID(home)
		}
	}
	dispatchCtx, measured := s.measureWorker(dispatchCtx, d.Mode())
	var handle *driver.Handle
	if s.LaunchSupervisor == nil || t.LaunchKey == "" {
		handle, err = d.Launch(dispatchCtx, req)
	} else {
		handle, err = s.LaunchSupervisor.Launch(dispatchCtx, t.LaunchKey, d, req, func(ctx context.Context) error {
			_, err := s.admitLaunchBase(ctx, runID, run, *t, op.LaunchBase)
			return err
		})
	}
	measured.follow(handle)
	if err != nil {
		// A canceled or timed-out acknowledgement does not prove that launch
		// was refused. Retain the intent so recovery cannot dispatch it again;
		// so does a held launch whose worker may exist.
		var held *driver.LaunchHeldError
		retainOperation = errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &held) && held.ProcessMayExist)
		keepRecovery = retainOperation
		return MarshalDispatch{}, maskProviderError(err)
	}
	keepRecovery = true
	retainOperation = true
	if s.LaunchSupervisor != nil && t.LaunchKey != "" && handle.Unheld() {
		// The worker never reached a startup barrier: it runs as a direct
		// launch, without a key or slot.
		dropWorkerSlot(op.Next, t.LaunchKey)
		op.Next.Tasks[i].LaunchKey = ""
		t.LaunchKey = ""
	}
	if s.LaunchSupervisor != nil && t.LaunchKey != "" {
		markSlotRunning(op.Next, t.LaunchKey)
	}
	if err = s.afterOperationEffect(op); err != nil {
		_ = d.Cancel(handle)
		return MarshalDispatch{}, err
	}
	if err = s.completeOperation(ctx, runID, rev, op); err != nil {
		_ = d.Cancel(handle)
		return MarshalDispatch{}, err
	}
	if s.LaunchSupervisor != nil && t.LaunchKey != "" {
		// Adopt only the worker the receipt names, with its recorded session.
		receipt, ok := handle.LaunchReceipt()
		if !ok || receipt.Key != t.LaunchKey {
			_ = d.Cancel(handle)
			return MarshalDispatch{}, &driver.LaunchHeldError{Key: t.LaunchKey, Disposition: driver.LaunchAmbiguous, Reason: "worker handle carries no receipt for its launch key", Recovery: "inspect the worker before adopting its result", ProcessMayExist: true}
		}
		if err = s.LaunchSupervisor.Attached(t.LaunchKey, receipt.SessionID); err != nil {
			_ = d.Cancel(handle)
			return MarshalDispatch{}, err
		}
	}
	if err = s.Charge(ctx, runID, taskID, "dispatch", marshal.Charge{Tokens: marshal.Amount{}, Money: marshal.Amount{}}); err != nil {
		_ = d.Cancel(handle)
		return MarshalDispatch{}, err
	}
	if !skipChecks && len(t.Checks) > 0 {
		task := *t
		s.ownedChecks().start(ctx, func(ctx context.Context) { s.checkDispatchBaseline(ctx, runID, run, task) })
	}
	return MarshalDispatch{Driver: d, Handle: handle, TaskID: taskID, Started: s.clock(), Deadline: deadline, codexHomeID: codexHomeID, measured: measured}, nil
}

// restartTaskBranch sets a task's branch and worktree back to its base for a
// new worker. The returned attempt stays reachable under
// refs/marshal/<run>/returned/<task>/attempt-<n>, because its hand-ins and
// reviews name that commit as evidence.
func restartTaskBranch(ctx context.Context, repository, runID string, t *marshal.Task, dir string) error {
	commit := t.ResultCommit
	if t.FailedAttemptCommit != "" {
		commit = t.FailedAttemptCommit
	}
	ref := returnedTaskRef(runID, *t)
	if saved, err := gitMarshal(ctx, repository, "rev-parse", "--verify", ref); err == nil {
		if saved != commit {
			return errors.New("preserved attempt identity differs; inspect retained worktree before retry")
		}
	} else if _, err := gitMarshal(ctx, repository, "update-ref", ref, commit, strings.Repeat("0", len(commit))); err != nil {
		return fmt.Errorf("preserve returned attempt: %w", err)
	}
	if _, err := gitMarshal(ctx, dir, "reset", "--hard", t.BaseCommit); err != nil {
		return fmt.Errorf("restart task branch: %w", err)
	}
	t.ResultCommit = ""
	t.FailedAttemptCommit = ""
	return nil
}

// priorResultRef pins a returned attempt's result for the attempt that
// carries it forward. It is keyed by the commit, so a retry that renumbers
// attempts never collides with an earlier pin.
func priorResultRef(runID, taskID, commit string) string {
	return "refs/" + statepath.RefName + "/" + runID + "/prior/" + taskID + "/" + commit
}

// pinPriorResult keeps a returned attempt's result reachable until the run
// is recovered or closed. An existing pin must name the same commit.
func pinPriorResult(ctx context.Context, repository, runID, taskID, commit string) error {
	if !marshalCommitPattern.MatchString(commit) {
		return fmt.Errorf("pin prior result: invalid commit %q", commit)
	}
	ref := priorResultRef(runID, taskID, commit)
	if saved, err := gitMarshal(ctx, repository, "rev-parse", "--verify", ref); err == nil {
		if saved != commit {
			return errors.New("pinned prior result identity differs; inspect it before retry")
		}
		return nil
	}
	if _, err := gitMarshal(ctx, repository, "update-ref", ref, commit, strings.Repeat("0", len(commit))); err != nil {
		return fmt.Errorf("pin prior result: %w", err)
	}
	return nil
}

// admitPriorResult checks that a returned attempt resuming at its prior
// result still starts from verified work: the result exists, is pinned, was
// not quarantined, and descends from the approved base. A failure is a
// stale_base refusal; nothing is reset and the pinned result stays.
func (s *MarshalService) admitPriorResult(ctx context.Context, runID string, run marshal.Run, t marshal.Task) error {
	if t.State != marshal.Returned || t.ResultCommit == "" || t.FailedAttemptCommit != "" || reworkInTaskLane(run, t) {
		return nil
	}
	refuse := func(reason string) error {
		return newStaleBaseRefusal(marshal.EffectsNone, LaunchBaseRefusalError{
			TaskID:         t.PlanTaskID,
			ApprovedRef:    run.TargetRef,
			ApprovedCommit: run.BaseCommit,
			Route:          "inspect the pinned prior result, then refresh the task base or replan",
			Reason:         fmt.Sprintf("stale_base: %s (attempt base %s, prior result %s)", reason, firstNonEmpty(t.BaseCommit, "unknown"), t.ResultCommit),
			NextCommands:   []string{"/marshal status", "/marshal amend", "/marshal use-plan"},
		})
	}
	if !marshalCommitPattern.MatchString(t.ResultCommit) {
		return refuse("prior result is not a commit")
	}
	if _, err := gitMarshal(ctx, s.Repository, "cat-file", "-e", t.ResultCommit+"^{commit}"); err != nil {
		return refuse("prior result is missing from the repository")
	}
	if err := pinPriorResult(ctx, s.Repository, runID, t.PlanTaskID, t.ResultCommit); err != nil {
		return refuse(err.Error())
	}
	if t.QuarantinedRef != "" {
		return refuse("prior result was quarantined")
	}
	if run.BaseCommit == "" {
		return refuse("approved base is unknown")
	}
	if _, err := gitMarshal(ctx, s.Repository, "merge-base", "--is-ancestor", run.BaseCommit, t.ResultCommit); err != nil {
		return refuse("prior result does not descend from the approved base")
	}
	return nil
}

func returnedTaskRef(runID string, t marshal.Task) string {
	return fmt.Sprintf("refs/"+statepath.RefName+"/%s/returned/%s/attempt-%d", runID, t.PlanTaskID, t.EvidenceAttemptBase+taskReturns(t))
}

func worktreeTaskID(runID, taskID string) string {
	return "TASK-" + strings.NewReplacer("/", "-", " ", "-").Replace(runID+"-"+taskID)
}

func (s *MarshalService) CollectHandIn(ctx context.Context, runID string, dispatch MarshalDispatch) (marshal.HandIn, error) {
	if dispatch.Driver == nil || dispatch.Handle == nil {
		return marshal.HandIn{}, errors.New("missing dispatch handle")
	}
	return s.collectHandIn(ctx, runID, dispatch, false)
}

func (s *MarshalService) collectHandIn(ctx context.Context, runID string, dispatch MarshalDispatch, recordingRetry bool) (result marshal.HandIn, retErr error) {
	defer func() { retErr = maskProviderError(retErr) }()
	manualWall := manualBuildWallOf(ctx)
	// A Manual build waits for its worker outside the run's writer, so the
	// owner's stop or the deadline can come before collection begins. It is
	// settled as a stop during the wait always was: the hand-in intent is
	// journaled first and the wait below then ends at once on the ended ctx.
	prep := ctx
	if manualWall != nil && ctx.Err() != nil {
		prep = context.WithoutCancel(ctx)
	}
	initial, initialRev, err := s.load(prep, runID)
	if err != nil {
		return marshal.HandIn{}, err
	}
	initial, initialRev, err = s.observeMarshalCompatibility(prep, runID, initial, initialRev)
	if err != nil {
		return marshal.HandIn{}, err
	}
	launchKey := ""
	if i := taskIndex(initial, dispatch.TaskID); i >= 0 {
		launchKey = initial.Tasks[i].LaunchKey
	}
	// A late, duplicate or foreign result is refused before anything is
	// recorded, so it neither ends the current attempt nor counts as rework.
	if recordingRetry {
		if !manualHandInRetryTask(initial, dispatch.TaskID) {
			return marshal.HandIn{}, ErrUnassignedHandIn
		}
		launchKey = "" // The original worker's slot was released when recording failed.
	} else if err := s.matchAssignedDispatch(runID, initial, dispatch); err != nil {
		return marshal.HandIn{}, err
	}
	if s.LaunchSupervisor != nil && launchKey != "" && s.LaunchSupervisor.Quarantined(launchKey) {
		return marshal.HandIn{}, &driver.LaunchHeldError{Key: launchKey, Disposition: driver.LaunchAmbiguous, Reason: "output from an ambiguous launch is quarantined", Recovery: "inspect the worker process and its worktree, then resolve the held launch", ProcessMayExist: true}
	}
	op := &marshal.LifecycleOperation{Kind: "hand-in", TaskID: dispatch.TaskID, Dir: dispatch.Handle.Worktree(), Event: events.Event{Type: events.EventTypeMarshalTaskHandedIn}}
	if recordingRetry {
		op.Event.Data = map[string]any{"recording_retry": true}
	}
	if _, err = s.beginOperation(prep, runID, initial, initialRev, op); err != nil {
		return marshal.HandIn{}, err
	}
	var handin marshal.HandIn
	if recordingRetry {
		handin, err = driver.RecordKeptNativeWork(ctx, dispatch.Handle.Request())
		if err != nil {
			if ctx.Err() != nil {
				err = ctx.Err()
			} else {
				err = fmt.Errorf("Marshal could not record the kept work. %s", handInRecordingDiagnostic(err.Error()))
			}
			return handin, errors.Join(err, s.abandonOperationBecause(ctx, runID, op, "Could not record the kept hand-in"))
		}
	} else {
		handin, err = dispatch.Driver.Wait(s.timeChecks(ctx, "hand-in"), dispatch.Handle)
		s.recordWorkerMeasured(ctx, dispatch, handin)
	}
	if err == nil {
		// The hand-in exists: the attempt's deadline no longer applies to
		// recording it.
		ctx = driver.DetachDeadline(ctx)
	}
	if !recordingRetry && dispatch.Driver.Mode() == marshal.Native {
		select {
		case <-dispatch.Handle.Done():
			s.runtime.workerQuotaFinished(dispatch.Handle.Request().Task.Worker)
		default:
		}
	}
	manualInterrupted := false
	if manualWall != nil {
		manualWall.ended = time.Now()
		waitErr := ctx.Err()
		if waitErr != nil {
			err = errors.Join(waitErr, err)
		}
		manualInterrupted = waitErr != nil || errors.Is(err, context.DeadlineExceeded)
	}
	var partialFailure error
	var streamErr *opencodecli.StreamError
	if handin.Mode == marshal.Native && handin.ResultCommit != "" && errors.As(err, &streamErr) &&
		!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) &&
		(dispatch.Deadline.IsZero() || time.Now().Before(dispatch.Deadline)) {
		failureText := workerDetectionText(err, handin, dispatch.Handle)
		limited, _, _ := classifyProviderLimitAt(err, handin, dispatch.Handle, s.clock())
		if !isProviderAuthFailure(failureText) && !limited {
			partialFailure, err = maskProviderError(err), nil
		}
	}
	if err != nil {
		pending, pendingRev, loadErr := s.load(context.WithoutCancel(ctx), runID)
		if loadErr != nil {
			return handin, errors.Join(err, loadErr)
		}
		pending.Operation = nil
		// A worker that exited without a result frees its slot in the same
		// write; one whose exit is unproven keeps it.
		released := ""
		if j := pending.SlotIndex(launchKey); j >= 0 && s.LaunchSupervisor != nil {
			if k := taskIndex(pending, dispatch.TaskID); k >= 0 {
				if _, slot, stageErr := s.stageWorkerResult(pending, pending.Slots[j], pending.Tasks[k], dispatch.Handle, nil, false, op.ID); stageErr == nil {
					pending.Slots[j] = slot
					released = launchKey
				}
			}
		}
		if saveErr := s.save(context.WithoutCancel(ctx), runID, pending, pendingRev); saveErr != nil {
			return handin, errors.Join(err, saveErr)
		}
		if released != "" {
			// Recovery repeats an acknowledgement that fails here.
			_ = s.ackWorkerSlot(context.WithoutCancel(ctx), runID, released)
		}
		if manualInterrupted {
			// Manual attempt settlement charges elapsed time before requeuing.
			return handin, err
		}
	}
	if errors.Is(err, worker.ErrHoneypot) {
		err = maskProviderError(err)
		run, rev, loadErr := s.load(context.WithoutCancel(ctx), runID)
		if loadErr != nil {
			return handin, errors.Join(err, loadErr)
		}
		i := taskIndex(run, dispatch.TaskID)
		if i < 0 {
			return handin, errors.Join(err, model.ErrNotFound)
		}
		if err := marshal.SetTaskState(&run.Tasks[i], marshal.Escalated); err != nil {
			return marshal.HandIn{}, err
		}
		run.Tasks[i].EscalationReason = "security: " + err.Error()
		run.Tasks[i].EscalationCode = escalationCode(marshal.CodeSecurity, run.Tasks[i].EscalationReason)
		pauseMarshal(&run, marshal.Pause{Reason: "security: " + err.Error(), Resolutions: []string{"resolve the security alert and amend the plan before retrying"}, Code: marshal.CodeSecurity, Action: marshal.PauseResume})
		if saveErr := s.save(context.WithoutCancel(ctx), runID, run, rev); saveErr != nil {
			return handin, errors.Join(err, saveErr)
		}
		alertErr := s.record(context.WithoutCancel(ctx), runID, dispatch.TaskID, events.EventTypeMarshalEscalated, map[string]any{"reason": err.Error()})
		return handin, errors.Join(err, alertErr)
	}
	if handled, waitErr := s.pausePrivateProcess05Approval(ctx, runID, dispatch, err); handled {
		return handin, waitErr
	}
	if handled, parkErr := s.parkPausedTask(ctx, runID, dispatch, err); handled {
		return handin, parkErr
	}
	exitAttempt := slotAttempt(dispatch.Handle.Request().Task)
	laneRefused := isTaskLaneAdmissionRefusal(err)
	if !recordingRetry && !laneRefused {
		if partialFailure != nil {
			s.announceTask(ctx, runID, dispatch.TaskID, exitAttempt, TaskNoticeWorkerExited, op.ID, "The worker for task "+dispatch.TaskID+" exited with a partial hand-in: "+partialFailure.Error(), "")
		} else if err == nil {
			s.announceTask(ctx, runID, dispatch.TaskID, exitAttempt, TaskNoticeWorkerExited, op.ID, "The worker for task "+dispatch.TaskID+" exited; its hand-in is being checked.", "")
		} else if !errors.Is(err, context.Canceled) {
			s.announceTask(ctx, runID, dispatch.TaskID, exitAttempt, TaskNoticeWorkerExited, op.ID, "The worker for task "+dispatch.TaskID+" exited without a hand-in.", "")
		}
	}
	if errors.Is(err, ErrStaleBase) {
		return handin, err
	}
	if isGovernedHarnessMismatch(err) {
		return marshal.HandIn{}, errors.Join(s.escalateGovernedHarnessMismatch(context.WithoutCancel(ctx), runID, dispatch.TaskID))
	}
	if errors.Is(err, execution.ErrHandInNotRecorded) && !errors.Is(err, context.Canceled) {
		// This diagnostic describes local recording, even when a file name
		// in it resembles a provider sign-in or limit error.
		pauseErr := s.pauseHandInNotRecorded(context.WithoutCancel(ctx), runID, dispatch.TaskID, err.Error(), dispatch.Handle.Request().SkipChecks)
		if standaloneManualRun(initial) {
			// The reply names the cause (masked, one line), as the pause
			// card does, so the owner can fix it without opening the card.
			notRecorded := execution.ErrHandInNotRecorded
			if cause := strings.Join(strings.Fields(handInRecordingDiagnostic(err.Error())), " "); cause != "" {
				notRecorded = fmt.Errorf("%w: %s", execution.ErrHandInNotRecorded, cause)
			}
			return marshal.HandIn{}, errors.Join(notRecorded, pauseErr)
		}
		return marshal.HandIn{}, pauseErr
	}
	failureText, failed := workerFailureText(err, handin, dispatch.Handle)
	if standaloneManualRun(initial) && err == nil && !failed && partialFailure == nil && handin.Provider != "" {
		// A launch that ended with a hand-in proves the provider answers.
		s.runtime.noteProviderSessionSucceeded(handin.Provider)
	}
	// Detectors read the raw worker text; failureText (masked) is what is
	// stored and shown.
	authText := workerDetectionText(err, handin, dispatch.Handle)
	cause := failureText
	// In every mode a provider is marked signed out only from its CLI's own
	// failure (claude: the stream's final error result, carried in err; codex:
	// confirmed by the provider check's `codex login status`), never from the
	// worker's words.
	markProvider := err != nil && isProviderAuthFailure(err.Error())
	if standaloneManualRun(initial) {
		// A Manual worker's own words (its reply, its hand-in records, its
		// pane) never say its provider is signed out: only the CLI's own
		// failed launch does.
		authText = workerLaunchFailureText(dispatch.Handle, handin)
		// The stored cause is the masked text, never the raw one.
		cause = failureText
	}
	if partialFailure == nil && failed && !errors.Is(err, context.Canceled) && isProviderAuthFailure(authText) {
		return marshal.HandIn{}, s.pauseWorkerAuth(context.WithoutCancel(ctx), runID, dispatch.TaskID, cause, markProvider)
	}
	if partialFailure == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) && (dispatch.Deadline.IsZero() || time.Now().Before(dispatch.Deadline)) {
		if isLimit, reason, cooldown := classifyProviderLimitAt(err, handin, dispatch.Handle, s.clock()); isLimit {
			s.measureLimitHit(dispatch, handin, reason)
			return s.handleWorkerLimit(ctx, runID, dispatch, handin, reason, cooldown)
		}
	}
	if err == nil && !failed && partialFailure == nil && !recordingRetry {
		s.measureLimitOver(ctx, dispatch, handin)
	}
	var interruption model.WorkerInterruption
	if errors.As(err, &interruption) {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
			(!dispatch.Deadline.IsZero() && !time.Now().Before(dispatch.Deadline)) {
			return handin, err
		}
		run, rev, loadErr := s.load(ctx, runID)
		if loadErr != nil {
			return handin, errors.Join(err, loadErr)
		}
		if i := taskIndex(run, dispatch.TaskID); i >= 0 {
			if _, _, done := dispatch.Handle.Outcome(); done {
				if retried, retryErr := s.retryInterruptedTask(ctx, runID, run, rev, i, exitAttempt, interruption); retried || retryErr != nil {
					return handin, retryErr
				}
				if pauseErr := s.pauseInterruptedAtLimit(ctx, runID, run, rev, i, exitAttempt, interruption); pauseErr != nil {
					return handin, pauseErr
				}
			}
		}
		return handin, err
	}
	if err != nil {
		// In an Extreme parallel plan one failed worker returns its task for
		// rework in a fresh lane (bounded by the rework limit) instead of
		// stopping every other lane of the run.
		if run, rev, loadErr := s.load(ctx, runID); loadErr == nil {
			if i := taskIndex(run, dispatch.TaskID); i >= 0 && run.Tasks[i].State == marshal.Dispatched && infraRetryApplies(run, run.Tasks[i]) {
				if errors.Is(err, context.Canceled) && s.ownerStopped(ctx, run, run.Tasks[i]) {
					// The owner stopped the run, and its worker with it. That
					// is no failure: Continue starts the task again
					// (restartStoppedTask).
					return handin, err
				}
				if laneRefused {
					return marshal.HandIn{}, s.escalateTaskLaneAdmission(context.WithoutCancel(ctx), runID, run, rev, i, err)
				}
				// The worker delivered no hand-in: a provider, quota,
				// transport, harness or tool failure is retried (with
				// failover) under its own bound, never as rework (bug #23).
				reviewUnlessPaused(&run)
				if returnErr := s.returnInfraFailure(ctx, runID, run, rev, i, "worker failed: "+failureText); returnErr != nil {
					return handin, errors.Join(err, returnErr)
				}
				return marshal.HandIn{}, nil
			}
		}
		return handin, err
	}
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return handin, err
	}
	if err := run.ValidateReviewPolicy(); err != nil {
		return handin, err
	}
	i := taskIndex(run, dispatch.TaskID)
	if i < 0 || !recordingRetry && run.Tasks[i].State != marshal.Dispatched || recordingRetry && !manualHandInRetryTask(run, dispatch.TaskID) {
		return handin, errors.New("task is not dispatched")
	}
	t := &run.Tasks[i]
	if t.StaleProcessExitUnverified {
		// The process was flagged as running on a stale base and has now
		// exited. Quarantine its output, release capacity, and refuse promotion.
		if handin.ResultCommit != "" {
			t.ResultCommit = handin.ResultCommit
		}
		staleErr := newStaleBaseRefusal(marshal.EffectsPartial, LaunchBaseRefusalError{
			TaskID:         t.PlanTaskID,
			ApprovedRef:    run.TargetRef,
			ApprovedCommit: run.BaseCommit,
			Route:          "review and approve a plan on the current delivery base",
			Reason:         "stale_base: started process exited after approved base became stale; output quarantined",
			NextCommands:   []string{"/marshal amend", "/marshal use-plan"},
		})
		s.clearDispatchLive(runID, dispatch.TaskID)
		_, _, recErr := s.reconcileStartedStaleLaunch(context.WithoutCancel(ctx), runID, run, rev, i, dispatch.Handle.Worktree(), staleErr)
		return marshal.HandIn{}, recErr
	}
	if handin.Worker != t.Worker || handin.BaseCommit != t.BaseCommit || handin.Mode != t.Mode {
		return handin, errors.New("hand-in identity differs from dispatch")
	}
	validateHandIn := marshal.ValidateHandIn
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && dispatch.Handle.Request().SkipChecks {
		validateHandIn = marshal.ValidateHandInWithoutChecks
	}
	validationErr := validateHandIn(*t, handin)
	var unchangedReason string
	denialReason := s.denialReason(ctx, t.PlanTaskID, handin, run.Settings)
	if denialReason != "" {
		unchangedReason = denialReason
		validationErr = errors.New(denialReason)
	} else if errors.Is(validationErr, marshal.ErrUnchangedChangeTask) {
		unchangedReason = unchangedBuildFailureReason(handin)
		validationErr = errors.New(unchangedReason)
	}
	if claimErr := handin.RefuseOversizedClaims(); claimErr != nil {
		validationErr = errors.Join(claimErr, validationErr)
		if partialFailure != nil {
			partialFailure = errors.Join(claimErr, partialFailure)
		}
	}
	if err := validateManualWorkerCompletion(dispatch.Handle.Request().Manual, handin); err != nil {
		validationErr = errors.Join(validationErr, err)
	}
	if t.HoneypotRequired && s.HandInGuard == nil {
		validationErr = errors.Join(validationErr, errors.New("honeypot: required scan guard unavailable after recovery"))
	}
	if t.Mode == marshal.Governed && s.HandInGuard != nil {
		scanID, scanErr := s.HandInGuard(ctx, dispatch.TaskID, dispatch.Handle.Worktree(), handin)
		t.HoneypotScanID = scanID
		validationErr = errors.Join(validationErr, scanErr)
	}
	if t.Mode == marshal.Governed {
		// Advisory unless code_evidence.on_invalidated is "return".
		validationErr = errors.Join(validationErr, s.codeEvidenceHandIn(ctx, runID, run, *t, handin))
	}
	// Code that disagrees with the accepted architecture is returned with
	// the exact places, so the worker fixes it or the Marshal revises the
	// architecture for the owner.
	conformance, confErr := s.architectureHandInForRun(ctx, run, *t, handin)
	validationErr = errors.Join(validationErr, confErr)
	handin.ConformancePolicy = conformance.Policy
	if !conformance.RecordOnly {
		// Manual drift stays on the Web Board and in the run's record: the
		// hand-in feeds review turns, and Manual drift never reaches a model.
		handin.ConformanceFindings = append([]string(nil), conformance.Findings...)
	}
	handin.ConformanceOmitted = conformance.Omitted
	if t.OwnerWork != nil {
		work := *t.OwnerWork
		work.LeftOut = s.ownerFilesLeftOut(ctx, *t, handin.FilesTouched)
		t.OwnerWork, handin.OwnerFilesLeftOut = &work, work.LeftOut
		if work.LeftOut != "" && s.RecordActivity != nil {
			s.RecordActivity(t.PlanTaskID + ": " + work.LeftOut)
		}
	}
	attempt := 1 + t.EvidenceAttemptBase
	attempt += taskReturns(*t)
	// Stage the proved exit with the result; the completion below commits
	// the result and frees the slot in one write.
	var stagedSlots []marshal.WorkerSlot
	if j := run.SlotIndex(launchKey); j >= 0 && s.LaunchSupervisor != nil {
		staged, released, stageErr := s.stageWorkerResult(run, run.Slots[j], *t, dispatch.Handle, &handin, validationErr == nil && partialFailure == nil, op.ID)
		if stageErr != nil {
			return handin, s.holdWorkerSlot(ctx, runID, launchKey, op.ID, stageErr)
		}
		if err = s.slotFault("stage"); err != nil {
			return handin, err
		}
		stagedSlots = append([]marshal.WorkerSlot(nil), run.Slots...)
		stagedSlots[j] = staged
		run.Slots = append([]marshal.WorkerSlot(nil), run.Slots...)
		run.Slots[j] = released
	}
	t.ResultCommit = handin.ResultCommit
	if validationErr == nil && handin.ResultCommit != "" {
		t.RebuildSeed = nil
	}
	t.LaunchKey = ""
	// Marshal's own compile gate, recorded with the hand-in in the same
	// write: no check wording reaches it, and a hand-in that does not
	// compile is never offered for merge.
	recordBuildGate(t, buildGateVerdict{}, "")
	if validationErr == nil && partialFailure == nil && handin.ResultCommit != "" {
		verdict := s.goBuildGate(ctx, dispatch.Handle.Worktree(), handin.ResultCommit, t.BaseCommit)
		recordBuildGate(t, verdict, handin.ResultCommit)
		if s.RecordActivity != nil {
			if verdict.Refuse != "" {
				s.RecordActivity(t.PlanTaskID + " does not compile: " + verdict.Refuse)
			} else if verdict.Note != "" {
				s.RecordActivity(t.PlanTaskID + ": " + verdict.Note)
			}
		}
	}
	// How the task's check ended on the result, recorded with the hand-in from
	// the run the driver already made (never a second run), so the card, the
	// built line and the chat all say whether it ran and how it ended.
	if validationErr == nil && partialFailure == nil && handin.ResultCommit != "" && len(t.Checks) > 0 {
		command, state, line := handInCheckOutcome(*t, handin, dispatch.Handle.Request().SkipChecks)
		t.OwnerCheckCommand, t.OwnerCheckCommit, t.OwnerCheckState, t.OwnerCheckLine = command, handin.ResultCommit, state, strings.TrimSpace(line)
		if s.RecordActivity != nil && state != marshal.OwnerCheckPassed {
			word := "check failed: "
			if state == marshal.OwnerCheckNotRun {
				word = "check not run: "
			}
			s.RecordActivity(t.PlanTaskID + ": " + word + strings.TrimSpace(line))
		}
	}
	if recordingRetry {
		if err := marshal.SetTaskState(t, marshal.Returned); err != nil {
			return handin, err
		}
		if validationErr == nil {
			if err := marshal.SetTaskState(t, marshal.Dispatched); err != nil {
				return handin, err
			}
		}
		t.EscalationCode, t.EscalationReason = "", ""
		t.HandInChecksOmitted = false
		clearHandInRecordingPause(&run, dispatch.TaskID)
	}
	t.HandInNote = marshal.HandInNoteWithScripts(*t, handin, dispatch.Handle.Request().CheckScripts)
	if denialReason != "" {
		t.HandInNote = t.PlanTaskID + " build failed: " + denialReason
		if len(handin.PermissionDenials) > 3 {
			t.HandInNote += "\n" + redaction.Private(strings.Join(handin.PermissionDenials[3:], "\n"))
		}
	} else if s.RecordActivity != nil {
		for _, check := range t.Checks {
			if marshal.DeniedCheck(handin.PermissionDenials, check.Command) != "" && handin.RanCheck(check.Command) {
				s.RecordActivity(t.PlanTaskID + ": the worker was not allowed to run its check (" + redaction.Private(check.Command) + "); Marshal ran it at hand-in.")
			}
		}
	}
	handInNote := t.HandInNote
	if partialFailure != nil {
		if err := pinPriorResult(ctx, s.Repository, runID, t.PlanTaskID, handin.ResultCommit); err != nil {
			return handin, errors.Join(partialFailure, err)
		}
		if err := marshal.SetTaskState(t, marshal.Returned); err != nil {
			return handin, errors.Join(partialFailure, err)
		}
		t.EvidenceAttemptBase++
		reviewUnlessPaused(&run)
		op.Event.Type = events.EventTypeMarshalTaskReturned
		setReviewReturn(op.Event.Data, dispatch.TaskID, attempt, "Marshal", []string{partialFailure.Error()}, false)
		op.Event.Data["counted"] = false
		if denialReason != "" {
			op.Event.Data[ManualBuildFailureKey] = denialReason
		} else if standaloneManualRun(run) {
			op.Event.Data[ManualBuildFailureKey] = manualBuildFailureReason(handin, partialFailure.Error())
		}
	} else if validationErr == nil {
		if err := marshal.SetTaskState(t, marshal.HandedIn); err != nil {
			return marshal.HandIn{}, err
		}
		reviewUnlessPaused(&run)
	}
	run.Operation = nil
	op.HandIn = &handin
	op.Attempt = attempt
	op.Next = &run
	op.Event.Data["result_commit"] = handin.ResultCommit
	if op.Event.Type == events.EventTypeMarshalTaskHandedIn && validationErr != nil && standaloneManualRun(run) {
		op.Event.Data[ManualRejectedHandInKey] = true
	}
	if dispatch.Handle.Request().SkipChecks {
		op.Event.Data["checks_omitted"] = true
	}
	if conformance.Policy != "" {
		op.Event.Data["conformance_policy"] = string(conformance.Policy)
	}
	if len(conformance.Findings) > 0 {
		op.Event.Data["conformance_findings"] = conformance.Findings
	}
	if conformance.Omitted {
		op.Event.Data["conformance_omitted"] = true
	}
	if conformance.RecordOnly {
		// Manual drift is recorded and flagged on the Web Board only.
		op.Event.Data["conformance_record_only"] = true
	}
	if conformance.NoArchitecture {
		op.Event.Data["conformance_state"] = "no_architecture"
	}
	// The hand-in happened now, when the worker delivered it, not when the
	// wait for it began at dispatch.
	op.Event.At = s.clock()
	// Persist the observed hand-in as the receipt before recording completion.
	pending := initial
	pending.Operation = op
	if stagedSlots != nil {
		pending.Slots = stagedSlots
	}
	if err = s.save(ctx, runID, pending, rev); err != nil {
		return handin, err
	}
	rev++
	if err = s.afterOperationEffect(op); err != nil {
		return handin, err
	}
	if err = s.slotFault("apply"); err != nil {
		return handin, err
	}
	if err = s.completeOperation(ctx, runID, rev, op); err != nil {
		return handin, err
	}
	if validationErr == nil && partialFailure == nil {
		s.announceTask(ctx, runID, dispatch.TaskID, attempt, TaskNoticeHandedIn, op.ID, "Task "+dispatch.TaskID+" was handed in and waits for review; it is not complete yet.", "")
	}
	if s.LaunchSupervisor != nil && launchKey != "" {
		if stagedSlots != nil {
			// The release is committed; recovery repeats a failed notice.
			_ = s.ackWorkerSlot(context.WithoutCancel(ctx), runID, launchKey)
		} else {
			// The result is adopted; a leftover record only costs disk.
			_ = s.LaunchSupervisor.Finish(launchKey)
		}
	}
	elapsed := s.clock().Sub(dispatch.Started)
	if manualWall != nil {
		elapsed = manualWall.elapsed()
	}
	if err = s.chargeMarshal(ctx, runID, dispatch.TaskID, "dispatch_wall", marshal.Charge{Tokens: marshal.Amount{Known: true}, Money: marshal.Amount{Known: true}, WallTime: max(0, elapsed)}, manualWall); err != nil {
		return handin, err
	}
	if partialFailure != nil {
		// The recorded return lets the collector refill the slot and retry the task.
		return handin, nil
	}
	if validationErr != nil {
		run, rev, err = s.load(ctx, runID)
		if err != nil {
			return handin, err
		}
		run.Tasks[i].ResultCommit = handin.ResultCommit
		run.Tasks[i].HandInNote = handInNote
		if run.State != marshal.AwaitingUser {
			reviewUnlessPaused(&run)
		}
		if rebuilt, err := s.rebuildFinalFixScope(ctx, runID, run, rev, i, handin); err != nil || rebuilt {
			return handin, err
		}
		reasons := []string{validationErr.Error()}
		var data map[string]any
		if standaloneManualRun(run) || denialReason != "" {
			reason := unchangedReason
			if reason == "" {
				fallback, _, _ := strings.Cut(reasons[0], "; ")
				reason = manualBuildFailureReason(handin, fallback)
			}
			data = map[string]any{
				ManualBuildFailureKey: reason,
				"manual_request_id":   op.Event.Data["manual_request_id"],
			}
		}
		_, err = s.finishMarshalReturn(ctx, runID, run, rev, i, marshal.Review{Reviewer: "marshal-runtime", Reasons: reasons}, data)
		return handin, err
	}
	return handin, nil
}

// ErrUnassignedHandIn refuses a result that is not from the task's current
// dispatch: another run, task, worker or attempt, or a launch the runtime
// did not record for it.
var ErrUnassignedHandIn = errors.New("hand-in does not match the assigned dispatch")

// matchAssignedDispatch binds a collection to the task's current dispatch
// by what the runtime observed at launch: the handle's own request and, for
// a supervised launch, its receipt. Nothing the worker reports is trusted.
func (s *MarshalService) matchAssignedDispatch(runID string, run marshal.Run, dispatch MarshalDispatch) error {
	i := taskIndex(run, dispatch.TaskID)
	if i < 0 {
		return fmt.Errorf("%w: task %s is not in run %s", ErrUnassignedHandIn, dispatch.TaskID, runID)
	}
	t := run.Tasks[i]
	if t.State != marshal.Dispatched {
		return fmt.Errorf("%w: task %s is %s, not dispatched", ErrUnassignedHandIn, t.PlanTaskID, t.State)
	}
	req := dispatch.Handle.Request()
	if req.RunID != runID || req.Task.PlanTaskID != t.PlanTaskID || req.Task.Worker != t.Worker || req.Task.BaseCommit != t.BaseCommit || slotAttempt(req.Task) != slotAttempt(t) {
		return fmt.Errorf("%w: task %s attempt %d", ErrUnassignedHandIn, t.PlanTaskID, slotAttempt(t))
	}
	if s.LaunchSupervisor != nil && t.LaunchKey != "" {
		if receipt, ok := dispatch.Handle.LaunchReceipt(); !ok || receipt.Key != t.LaunchKey {
			return fmt.Errorf("%w: task %s launch %s", ErrUnassignedHandIn, t.PlanTaskID, t.LaunchKey)
		}
	}
	return nil
}

func (s *MarshalService) Review(ctx context.Context, runID, taskID string, charge marshal.Charge) (marshal.Verdict, error) {
	for {
		verdict, err := s.reviewAtCurrentHead(ctx, runID, taskID, charge)
		if !errors.Is(err, errReviewHeadMoved) {
			return verdict, maskProviderError(err)
		}
		if again, ok := ctx.Value(reviewAgainKey{}).(func() (context.Context, error)); ok {
			if ctx, err = again(); err != nil {
				return "", err
			}
		}
	}
}

// reviewAgainKey holds what gives a review that repeats, because another task was
// merged meanwhile, a time limit of its own.
type reviewAgainKey struct{}

func (s *MarshalService) reviewAtCurrentHead(ctx context.Context, runID, taskID string, charge marshal.Charge) (marshal.Verdict, error) {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return "", err
	}
	if err := run.ValidateReviewPolicy(); err != nil {
		return "", err
	}
	if err = unfinishedMarshalOperation(run); err != nil {
		return "", err
	}
	if run.Pause != nil && run.Pause.Code == marshal.CodePlanCheckFix {
		return "", errors.New("approve and resume the plan check fix before reviewing")
	}
	i := taskIndex(run, taskID)
	if i < 0 || run.Tasks[i].State != marshal.HandedIn {
		return "", errors.New("task has no hand-in")
	}
	t := &run.Tasks[i]
	attempt := 1 + t.EvidenceAttemptBase
	attempt += taskReturns(*t)
	stored, err := s.Store.GetMarshalHandIn(ctx, runID, taskID, attempt)
	if err != nil {
		return "", err
	}
	h := stored.Value
	if h.ResultCommit == "" || h.ResultCommit != t.ResultCommit {
		return "", errors.New("hand-in result does not match task")
	}
	if t.PlanCheckRecheck {
		if run.State == marshal.AwaitingUser || run.State == marshal.Drafting {
			return "", errors.New("resume with the approved check fix before reviewing")
		}
		if _, err := s.recheckPlanFix(ctx, runID, run, rev, i, attempt, h); err != nil {
			return "", err
		}
		run, rev, err = s.load(ctx, runID)
		if err != nil {
			return "", err
		}
		t = &run.Tasks[i]
		attempt++
		stored, err = s.Store.GetMarshalHandIn(ctx, runID, taskID, attempt)
		if err != nil {
			return "", err
		}
		h = stored.Value
	}
	validate := marshal.ValidateHandIn
	if marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		// The owner can build without checks. The reviewer is told that none
		// ran (marshalReviewPacket); that never keeps the work from a review.
		validate = marshal.ValidateHandInWithoutChecks
	}
	if err := validate(*t, h); err != nil {
		return "", err
	}
	if s.Model == nil {
		return "", errors.New("Marshal model is unavailable")
	}
	reviewTask := *t
	if err := s.loadOwnerReworkRequirements(ctx, runID, run, &reviewTask); err != nil {
		return "", err
	}
	architecture, architectureRequired := s.reviewArchitecture(ctx, run, *t)
	reviewTask.ArchitectureContext = architecture
	ctx = s.architectureReviewContext(ctx, run)
	source, err := s.prepareReviewSource(ctx, runID, run, *t, h)
	if err != nil {
		return "", err
	}
	source.Requirements, err = s.reviewRequirements(ctx, run, reviewTask)
	if err != nil {
		return "", err
	}
	ctx = context.WithValue(ctx, reviewSourceKey{}, source)
	reviewer := s.Reviewer
	reviewPolicy := run.EffectiveReviewPolicy()
	crossReviewRequired := reviewPolicy.CrossReview != marshal.CrossReviewOff
	var proposal, crossReview marshal.Review
	var crossReviewerProvider string
	var crossErr error
	expectedTask := TaskCommandDigest(*t)
	err = s.runReviewTurns(ctx, run, taskID, func(ctx context.Context) error {
		primaryProvider := ""
		control := run.TaskControl(*t)
		var err error
		if _, wired := s.Model.(*MarshalCLI); wired && s.runtime != nil {
			proposal, primaryProvider, err = s.reviewWithProvider(ctx, "", "marshal", reviewTask, h, control)
			reviewer = proposal.Reviewer
		} else {
			reviewModel := s.Model
			if cli, ok := reviewModel.(*MarshalCLI); ok && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
				if !s.projectSettingsSnapshot(ctx, run.Settings).ProviderEnabled(cli.Provider) {
					return reviewUnavailable(cli.Provider, "switched off in project settings", time.Time{}, model.ErrUnavailable)
				}
				reviewModel = cli.manualReviewSession()
			}
			proposal, err = reviewModel.Review(ctx, reviewTask, h, control)
		}
		if err != nil {
			return err
		}
		proposal.Reviewer = reviewer
		if err := checkArchitectureReview(&proposal, architectureRequired); err != nil {
			return err
		}
		if proposal.Verdict != marshal.VerdictAccept && proposal.Verdict != marshal.VerdictReturn && proposal.Verdict != marshal.VerdictReassign && proposal.Verdict != marshal.VerdictEscalate {
			return errors.New("invalid model review verdict")
		}
		if reviewer == "" || reviewer == h.Worker {
			return errors.New("reviewer must differ from executor")
		}
		if crossReviewRequired {
			if s.CrossReview == nil {
				crossErr = errors.New("independent cross-review is unavailable")
			} else {
				crossCtx := context.WithValue(ctx, primaryReviewProviderKey{}, primaryProvider)
				crossReview, crossReviewerProvider, crossErr = s.CrossReview(crossCtx, reviewTask, h, control)
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errReviewStoppedByOwner) && run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
			return "", nil // the stopped run waits; its hand-in is still to be reviewed
		}
		current, _, readErr := s.readRun(context.WithoutCancel(ctx), runID)
		if i := taskIndex(current, taskID); readErr == nil && i >= 0 && current.Tasks[i].OwnerDropped {
			return "", nil
		}
		return "", err
	}
	if writer, _ := ctx.Value(reviewWriterContextKey{}).(*runWriter); writer != nil {
		current, revision, err := s.load(ctx, runID)
		if err != nil {
			return "", err
		}
		manual := run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
		i = taskIndex(current, taskID)
		if i < 0 || current.PlanID != run.PlanID || current.PlanVersion != run.PlanVersion || current.ApprovalScopeDigest != run.ApprovalScopeDigest ||
			current.Tasks[i].State != marshal.HandedIn || TaskCommandDigest(current.Tasks[i]) != expectedTask {
			if !manual {
				return "", nil
			}
			return "", fmt.Errorf("%w: the plan or hand-in changed during review", model.ErrConflict)
		}
		if current.CommandFence != run.CommandFence || current.State == marshal.Closed ||
			(current.Pause != nil || current.State == marshal.AwaitingUser) &&
				(!manual || current.State != run.State || !reflect.DeepEqual(current.Pause, run.Pause)) {
			if !manual {
				return "", nil
			}
			return "", fmt.Errorf("%w: the run was stopped or paused during review", model.ErrConflict)
		}
		if err := unfinishedMarshalOperation(current); err != nil {
			return "", err
		}
		if err := current.ValidateReviewPolicy(); err != nil {
			return "", err
		}
		if current.EffectiveReviewPolicy() != reviewPolicy || current.Settings.AcceptanceMode != run.Settings.AcceptanceMode ||
			current.TaskControl(current.Tasks[i]) != run.TaskControl(*t) {
			return "", fmt.Errorf("%w: the review policy or task control changed during review", model.ErrConflict)
		}
		run, rev = current, revision
		t = &run.Tasks[i]
	}
	currentHead, err := s.currentReviewHead(ctx, runID, run)
	if err != nil {
		return "", err
	}
	if currentHead != source.Head {
		// The old verdict has no authority on the new head. Account for the
		// review before taking another turn under the normal review limits.
		if err := s.chargeHandInReview(ctx, runID, taskID, run, reviewer, charge); err != nil {
			return "", err
		}
		return "", errReviewHeadMoved
	}
	proposal.IntegrationHead, proposal.ReviewedCommit = source.Head, source.Commit
	scopeRunReview(run, &proposal, reviewTask, h, source)
	if crossReviewRequired && crossErr == nil {
		if crossReview.Verdict != marshal.VerdictAccept && crossReview.Verdict != marshal.VerdictReturn && crossReview.Verdict != marshal.VerdictReassign && crossReview.Verdict != marshal.VerdictEscalate {
			return "", errors.New("invalid independent model review verdict")
		}
		scopeRunReview(run, &crossReview, reviewTask, h, source)
	}
	dependency, dependencyPath := s.reviewDependency(ctx, run, *t, h, source, proposal, crossReview, crossReviewRequired)
	marshalReasons := append([]string(nil), proposal.Reasons...)
	if err := s.observeArchitectureReview(ctx, run, *t, h, proposal); err != nil {
		return "", err
	}
	// Only the runtime may attach an independent review. Model output is a claim.
	proposal.Independent = nil
	if note := s.codeEvidenceReviewNote(ctx, runID, taskID); note != "" {
		proposal.Reasons = append(proposal.Reasons, note)
	}
	crossReviewFailure := func(cause error) error {
		if requestedReview(ctx) {
			return cause
		}
		return s.pauseUnavailableCrossReviewer(ctx, runID, run, rev, cause)
	}
	crossReviewAccepted := false
	crossReviewData := map[string]any{
		"review_provider":      strings.TrimPrefix(reviewer, "marshal:"),
		"cross_review_policy":  string(reviewPolicy.CrossReview),
		"cross_review_omitted": !crossReviewRequired,
	}
	proposal.CrossReviewPolicy = reviewPolicy.CrossReview
	proposal.CrossReviewOmitted = !crossReviewRequired
	proposal.ConformancePolicy = h.ConformancePolicy
	proposal.ConformanceFindings = append([]string(nil), h.ConformanceFindings...)
	proposal.ConformanceOmitted = h.ConformanceOmitted
	if h.ConformancePolicy != "" {
		crossReviewData["conformance_policy"] = string(h.ConformancePolicy)
	}
	if len(h.ConformanceFindings) > 0 {
		crossReviewData["conformance_findings"] = h.ConformanceFindings
	}
	if h.ConformanceOmitted {
		crossReviewData["conformance_omitted"] = true
	}
	if crossReviewRequired {
		if crossErr != nil {
			return "", crossReviewFailure(crossErr)
		}
		if err := checkArchitectureReview(&crossReview, architectureRequired); err != nil {
			return "", err
		}
		if err := s.observeArchitectureReview(ctx, run, *t, h, crossReview); err != nil {
			return "", err
		}
		if crossReview.Reviewer == "" || crossReview.Reviewer == h.Worker || crossReview.Reviewer == reviewer || len(crossReview.EvidenceRefs) == 0 {
			return "", errors.New("independent cross-review is incomplete")
		}
		refs, notes, err := resolveReviewReferencesWithNotes(crossReview, h)
		if err != nil {
			return "", err
		}
		crossReview.EvidenceRefs = refs
		crossReview.Notes = append(crossReview.Notes, notes...)
		if len(notes) > 0 {
			crossReviewData["cross_review_reference_notes"] = notes
		}
		if note := sameReviewModelNote(proposal, crossReview); note != "" {
			crossReview.Notes = append(crossReview.Notes, note)
		}
		if err = marshal.CheckCrossReviewProvider(crossReviewRequired, crossReviewerProvider); err != nil {
			return "", crossReviewFailure(err)
		}
		crossReviewAccepted = crossReview.Verdict == marshal.VerdictAccept
		crossReviewData["cross_review_verdict"] = string(crossReview.Verdict)
		crossReviewData["cross_review_reviewer"] = crossReview.Reviewer
		crossReviewData["cross_review_provider"] = crossReviewerProvider
		crossReviewData["worker_provider"] = h.Provider
		if err = checkCrossReviewFreshSession(crossReview, crossReviewerProvider, h, crossReviewData); err != nil {
			return "", err
		}
		proposal.Independent = &marshal.IndependentReview{ArchitectureVerdict: crossReview.ArchitectureVerdict, ArchitectureMismatches: crossReview.ArchitectureMismatches, Verdict: crossReview.Verdict, Blockers: crossReview.Blockers, Notes: crossReview.Notes, BrokenCheck: crossReview.BrokenCheck, Reviewer: crossReview.Reviewer, Provider: crossReviewerProvider, Model: crossReview.Model, Reasons: crossReview.Reasons, EvidenceRefs: crossReview.EvidenceRefs, SessionID: crossReview.SessionID, FreshSession: crossReview.FreshSession}
	}
	ctx = context.WithValue(ctx, reviewChargeProviderKey{}, reviewer)
	result := proposal.Verdict
	eventData := crossReviewData
	if commands, reasons := reviewPlanCheckFindings(*t, h, proposal); len(commands) > 0 {
		chargeReview := s.Charge
		if marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
			chargeReview = s.recordMarshalCharge
		}
		if err := chargeReview(ctx, runID, taskID, "review", charge); err != nil {
			return "", err
		}
		return s.pauseForPlanCheck(ctx, runID, run, rev, *t, attempt, proposal, eventData, commands, reasons)
	}
	if dependency != "" {
		if err := s.chargeHandInReview(ctx, runID, taskID, run, reviewer, charge); err != nil {
			return "", err
		}
		return s.returnForDependency(ctx, runID, run, rev, t, attempt, proposal, dependency, dependencyPath, crossReviewData)
	}
	if failure := runtimeReviewFailure(*t, h); failure != "" {
		proposal.Verdict, result = marshal.VerdictReturn, marshal.VerdictReturn
		proposal.Reasons = append([]string{failure}, proposal.Reasons...)
	}
	if lines := handInChecksNotRun(h); len(lines) > 0 && !marshal.NotRunCheckBlocks {
		// Said with the verdict, never held against it.
		proposal.Reasons = append(proposal.Reasons, checksNotRunText(lines))
	}
	if marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		// Manual advice reflects the reviewers' judgment. Harness governance,
		// approval, evidence and budget gates govern execution, not this advice.
		if result == marshal.VerdictAccept && crossReviewRequired && !crossReviewAccepted {
			result = marshal.VerdictReturn
		}
		decider, reasons := decidingReviewReasons(proposal)
		proposal.Verdict = result
		if out := advisoryReview(ctx); out != nil {
			*out = proposal
		}
		if err := s.recordMarshalCharge(ctx, runID, taskID, "review", charge); err != nil {
			return "", err
		}
		if result != marshal.VerdictAccept {
			setReviewReturn(eventData, taskID, attempt, decider, reviewReturnReasons(reasons), true)
			return result, s.saveManualReviewReturn(ctx, runID, run, rev, taskID, attempt, proposal, eventData)
		}
	} else {
		met, total, failing := marshal.CriteriaMet(*t, h)
		if h.Unchanged() && len(t.Checks) == 0 && proposal.Verdict == marshal.VerdictAccept &&
			slices.Contains(proposal.EvidenceRefs, "result:"+h.ResultCommit) {
			// For an older task without an executable check, the reviewer
			// can prove its criteria by inspecting the exact existing result.
			met, failing = total, nil
		}
		envelope, state, err := s.gateInputs(ctx, runID, taskID, run, constitution.DomainCompletion)
		if err != nil {
			return "", err
		}
		userApproval := ""
		if run.Settings.AcceptanceMode == marshal.AcceptUser {
			if s.ApprovalActor == nil {
				return "", errors.New("user approval source is unavailable")
			}
			userApproval, err = s.ApprovalActor(ctx, runID, taskAcceptancePurpose(run, *t, attempt, h))
			if err != nil {
				return "", awaitingApproval{err}
			}
		}
		verdict := constitution.EvaluateTaskAcceptance(constitution.Default(), envelope, state, constitution.TaskAcceptance{Mode: run.Settings.AcceptanceMode, MarshalVerdictAccept: proposal.Verdict == marshal.VerdictAccept, UserApprovalActor: userApproval, Executor: h.Worker, Reviewer: reviewer, ResultCommit: h.ResultCommit, EvidenceCommit: h.ResultCommit, CriteriaMet: met, CriteriaTotal: total, IndependentReviewDone: !crossReviewRequired || crossReviewAccepted})
		if err := s.recordConstitutionalVerdict(ctx, envelope, verdict); err != nil {
			return "", err
		}
		if err := s.Charge(ctx, runID, taskID, "review", charge); err != nil {
			return "", err
		}
		eventData["gate"], eventData["reason"] = string(verdict.Outcome), string(verdict.Reason)
		if !verdict.Outcome.Permits() {
			result = marshal.VerdictReturn
			if proposal.Verdict == marshal.VerdictAccept {
				reason := acceptanceRefusal(verdict, proposal.Independent)
				eventData["review_return_reason"] = reason
				proposal.Reasons = append(proposal.Reasons, reason)
			}
			if len(failing) > 0 {
				missing := "criteria without passing evidence: " + strings.Join(failing, "; ")
				proposal.Reasons = append(proposal.Reasons, missing)
				if reason, ok := eventData["review_return_reason"].(string); ok {
					eventData["review_return_reason"] = reason + " " + missing
				}
			}
		}
		if result != marshal.VerdictAccept {
			if proposal.Independent != nil && (proposal.Verdict == marshal.VerdictAccept) != (proposal.Independent.Verdict == marshal.VerdictAccept) {
				t.ReviewDisagreement = noteReviewDisagreement(t.ReviewDisagreement, *t, attempt, proposal, marshalReasons, failing)
			}
			return s.finishMarshalReturn(ctx, runID, run, rev, i, proposal, eventData)
		}
	}

	if err := marshal.SetTaskState(t, marshal.Accepted); err != nil {
		return "", err
	}
	if notes := acceptedReviewNotes(proposal); len(notes) > 0 {
		eventData[acceptedReviewNotesKey] = notes
	}
	recordAcceptedChecks(eventData, run, *t, h)
	event, err := s.decisionEvent(runID, taskID, events.EventTypeMarshalTaskAccepted, eventData)
	if err != nil {
		return "", err
	}
	if err := s.saveCommandResult(ctx, runID, run, rev, &event, nil, attempt, &proposal); err != nil {
		return "", err
	}
	s.announceTask(ctx, runID, taskID, attempt, TaskNoticeReviewAccepted, fmt.Sprint(rev), "Task "+taskID+" passed review and waits for merge; it is not complete yet.", "")
	return result, nil
}

// acceptanceRefusal names why the gate refused a hand-in the Marshal
// accepted. When the required independent review did not accept it, that is
// the cause, and the line says so: the Marshal's own reasons read as an
// acceptance, and the reviewer's reasons follow them in the return reasons.
func acceptanceRefusal(verdict constitution.Verdict, independent *marshal.IndependentReview) string {
	if independent != nil && independent.Verdict != marshal.VerdictAccept {
		who := independent.Provider
		if who == "" {
			who = independent.Reviewer
		}
		return "acceptance refused: the independent review by " + who + " did not accept it (" + string(independent.Verdict) + "); its reasons follow (" + string(verdict.Reason) + ")"
	}
	for _, finding := range verdict.Findings {
		if finding.Reason == verdict.Reason && finding.Outcome == verdict.Outcome && finding.Explanation != "" {
			return fmt.Sprintf("acceptance refused by the completion gate (%s). %s", verdict.Reason, finding.Explanation)
		}
	}
	return fmt.Sprintf("acceptance refused by the completion gate (%s). %s", verdict.Reason, constitution.Describe(verdict.Reason).Recovery)
}

// noteReviewDisagreement records a hand-in on which exactly one of the
// Marshal and the independent reviewer accepted. The key groups materially
// equivalent conflicts by task, reviewer roles, verdict direction and failing
// criteria and normalized findings from the rejecting reviewer.
func noteReviewDisagreement(prev *marshal.ReviewDisagreement, t marshal.Task, attempt int, review marshal.Review, marshalReasons, failing []string) *marshal.ReviewDisagreement {
	direction := "marshal-accepts"
	if review.Verdict != marshal.VerdictAccept {
		direction = "independent-accepts"
	}
	criteria := append([]string(nil), failing...)
	sort.Strings(criteria)
	reasons := marshalReasons
	mismatches := review.ArchitectureMismatches
	if review.Verdict == marshal.VerdictAccept {
		reasons = review.Independent.Reasons
		mismatches = review.Independent.ArchitectureMismatches
	}
	findings := make(map[string]bool)
	for _, reason := range append(append([]string(nil), reasons...), mismatches...) {
		if finding := strings.ToLower(strings.Join(strings.Fields(reason), " ")); finding != "" {
			findings[finding] = true
		}
	}
	identities := make([]string, 0, len(findings))
	for finding := range findings {
		identities = append(identities, finding)
	}
	sort.Strings(identities)
	identity, _ := json.Marshal([]any{t.PlanTaskID, "marshal", "independent", direction, criteria, identities})
	sum := sha256.Sum256(identity)
	d := &marshal.ReviewDisagreement{
		Key:                 hex.EncodeToString(sum[:]),
		Count:               1,
		Attempt:             attempt,
		MarshalReviewer:     review.Reviewer,
		MarshalVerdict:      review.Verdict,
		MarshalReasons:      marshalReasons,
		IndependentReviewer: firstNonEmpty(review.Independent.Provider, review.Independent.Reviewer),
		IndependentVerdict:  review.Independent.Verdict,
		IndependentReasons:  append([]string(nil), review.Independent.Reasons...),
		FailingCriteria:     criteria,
	}
	if prev != nil && prev.Key == d.Key {
		d.Count = prev.Count
		if prev.Attempt < attempt {
			d.Count++
		}
	}
	return d
}

func reviewDisagreementSummary(d marshal.ReviewDisagreement) string {
	return fmt.Sprintf("the reviewers disagree. Marshal (%s): %s %s. Independent reviewer (%s): %s %s",
		d.MarshalReviewer, d.MarshalVerdict, strings.Join(d.MarshalReasons, "; "),
		d.IndependentReviewer, d.IndependentVerdict, strings.Join(d.IndependentReasons, "; "))
}

func reviewDisagreementData(t marshal.Task, d marshal.ReviewDisagreement) map[string]any {
	next := "rework " + t.PlanTaskID + " against both reviewers' reasons; to decide yourself, /marshal cancel " + t.PlanTaskID + " or /marshal amend"
	if d.Count >= 2 {
		next = reviewDisagreementResolution(t)
	}
	return map[string]any{
		"key":                  d.Key,
		"count":                d.Count,
		"attempt":              d.Attempt,
		"marshal_reviewer":     d.MarshalReviewer,
		"marshal_verdict":      string(d.MarshalVerdict),
		"marshal_reasons":      d.MarshalReasons,
		"independent_reviewer": d.IndependentReviewer,
		"independent_verdict":  string(d.IndependentVerdict),
		"independent_reasons":  d.IndependentReasons,
		"failing_criteria":     d.FailingCriteria,
		"next_action":          next,
	}
}

func reviewDisagreementResolution(t marshal.Task) string {
	return "Read both verdicts, then decide: give " + t.PlanTaskID + " a targeted attempt (/marshal retry " + t.PlanTaskID + ", then continue), amend the plan (/marshal amend), or cancel the task (/marshal cancel " + t.PlanTaskID + "). Neither verdict replaces a failing one; the Marshal does not retry it on its own."
}

// reviewDisagreementPause is the one durable escalation for a repeated
// reviewer conflict. It carries both verdicts and the owner's next action.
func reviewDisagreementPause(t marshal.Task, d marshal.ReviewDisagreement) marshal.Pause {
	return marshal.Pause{
		Reason:      "reviewers disagreed again on " + t.PlanTaskID + ": " + reviewDisagreementSummary(d),
		Resolutions: []string{reviewDisagreementResolution(t)},
		Code:        marshal.CodeReviewDisagreement,
		Action:      marshal.PauseRetryTask,
		TaskID:      t.PlanTaskID,
	}
}

// finishMarshalReturn records the attempt's reasons and applies the rework
// policy for validation, review, budget and merge failures. Private governed
// Process05 bindings pause for a fresh approved plan instead of replaying the
// previous canonical execution domain and its spent authority.
func (s *MarshalService) finishMarshalReturn(ctx context.Context, runID string, run marshal.Run, revision int64, index int, review marshal.Review, data map[string]any) (marshal.Verdict, error) {
	t := &run.Tasks[index]
	attempt := 1 + t.EvidenceAttemptBase
	attempt += taskReturns(*t)
	if t.ResultCommit != "" {
		// The returned result stays pinned for the attempt that carries it
		// forward, and for recovery if that attempt is refused.
		if err := pinPriorResult(ctx, s.Repository, runID, t.PlanTaskID, t.ResultCommit); err != nil {
			return "", err
		}
	}
	if data == nil {
		data = map[string]any{}
	}
	var (
		result marshal.Verdict
		err    error
	)
	ownerRebuild := data["owner_rebuild"] == true
	returnedBy, _ := data["returned_by"].(string)
	refusal, _ := data["merge_refused"].(string)
	reviewer, reasons := decidingReviewReasons(review)
	switch {
	case ownerRebuild:
		reviewer, reasons = returnedBy, []string{ownerRebuildReason}
	case returnedBy != "":
		reviewer, reasons = returnedBy, review.Reasons
	case refusal != "":
		reviewer, reasons = "Marshal", []string{plainMergeRefusal(refusal)}
	case review.Verdict == marshal.VerdictAccept && reviewer == review.Reviewer:
		if reason, _ := data["review_return_reason"].(string); reason != "" {
			reviewer, reasons = "the completion gate", []string{reason}
		}
	}
	reasons = reviewReturnReasons(reasons)
	setReviewReturn(data, t.PlanTaskID, attempt, reviewer, reasons, false)
	if ownerRebuild && review.Reviewer != returnedBy && (review.Verdict != marshal.VerdictAccept || review.Independent != nil && review.Independent.Verdict != marshal.VerdictAccept) {
		// The next worker still gets any review advice from the prior hand-in.
		data["return_reasons"] = append(slices.Clone(reasons), manualAdviceReasons(review)...)
	}
	if returnedBy != "" {
		t.OwnerRebuildPending = true
	}
	if ownerRebuild {
		if err := applyOwnerRebuildReturn(t); err != nil {
			return "", err
		}
		result = marshal.VerdictReturn
	} else {
		if result, err = applyMarshalReturn(&run, t); err != nil {
			return "", err
		}
	}
	if d := t.ReviewDisagreement; d != nil && d.Attempt == attempt {
		data["review_disagreement"] = reviewDisagreementData(*t, *d)
		if !ownerRebuild && d.Count >= 2 && t.State != marshal.Escalated {
			// The same conflict again: stop automatic rework. The pause names
			// the owner's next action; neither verdict is replaced.
			if err := marshal.SetTaskState(t, marshal.Escalated); err != nil {
				return "", err
			}
			t.EscalationReason = "the reviewers disagreed again on the same finding"
			t.EscalationCode = marshal.CodeReviewDisagreement
			pauseMarshal(&run, reviewDisagreementPause(*t, *d))
			result = marshal.VerdictEscalate
		}
	}
	if !ownerRebuild {
		if t.PlanTaskID == run.FinalFixTask && run.FinalFixStopped() && run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto {
			pauseMarshal(&run, marshal.Pause{Reason: "Final check fix reached its rework limit. Still open: " + strings.Join(t.Criteria, " "), RefusedPoints: slices.Clone(t.Criteria), RefusedHead: run.FinalFixHead, Code: marshal.CodeVerificationFailed, ResumeState: marshal.Verifying, Action: marshal.PauseResume})
		} else {
			pauseReturnedProcess05Task(&run, *t)
		}
		// A stop after returns by the architecture check names that cause.
		explainArchitectureReturnPause(&run, *t, reasons)
	}
	if review.Verdict == "" {
		review.Verdict = marshal.VerdictReturn
	}
	if len(review.Reasons) == 0 {
		review.Reasons = reasons
	}
	firstReview, err := s.unrecordedReview(ctx, runID, t.PlanTaskID, attempt, review)
	if err != nil {
		return "", err
	}
	kind := events.EventTypeMarshalTaskReturned
	if result == marshal.VerdictReassign {
		kind = events.EventTypeMarshalTaskReassigned
	} else if result == marshal.VerdictEscalate {
		kind = events.EventTypeMarshalEscalated
	}
	if refusal != "" {
		next := mergeRebuildRoute(run, *t)
		data[mergeRefusalNoticeKey] = mergeRefusalNotice(t.PlanTaskID, refusal, next)
		data[mergeRefusalRouteKey] = next
	}
	event, err := s.decisionEvent(runID, t.PlanTaskID, kind, data)
	if err != nil {
		return "", err
	}
	if err := s.saveCommandResult(ctx, runID, run, revision, &event, nil, attempt, firstReview); err != nil {
		return "", err
	}
	if ownerRebuild {
		return result, s.recordMarshalCharge(ctx, runID, t.PlanTaskID, "return", zeroMarshalCharge())
	}
	err = s.Charge(ctx, runID, t.PlanTaskID, "return", zeroMarshalCharge())
	return result, err
}

// applyOwnerRebuildReturn counts the attempt without reassigning or escalating.
func applyOwnerRebuildReturn(t *marshal.Task) error {
	if err := marshal.SetTaskState(t, marshal.Returned); err != nil {
		return err
	}
	if t.ReturnsByAgent == nil {
		t.ReturnsByAgent = map[string]int{}
	}
	t.ReturnsByAgent[t.Worker]++
	return nil
}

// applyMarshalReturn counts a return against the task's worker and moves the
// task on: back to the same worker, to another worker once the rework limit
// is reached, or to the user when another worker has failed it too.
func applyMarshalReturn(run *marshal.Run, t *marshal.Task) (marshal.Verdict, error) {
	if t.ReturnsByAgent == nil {
		t.ReturnsByAgent = map[string]int{}
	}
	t.ReturnsByAgent[t.Worker]++
	result := marshal.NextAfterReturn(*t, run.Settings.ReworkLimit)
	if len(t.ReturnsByAgent) == 1 && t.ReturnsByAgent[t.Worker] >= run.Settings.ReworkLimit {
		result = marshal.VerdictReassign
	}
	switch result {
	case marshal.VerdictReturn:
		if err := marshal.SetTaskState(t, marshal.Returned); err != nil {
			return "", err
		}
	case marshal.VerdictReassign:
		if err := marshal.SetTaskState(t, marshal.Reassigned); err != nil {
			return "", err
		}
	case marshal.VerdictEscalate:
		if err := marshal.SetTaskState(t, marshal.Escalated); err != nil {
			return "", err
		}
		t.EscalationReason = "worker rework limit reached"
		t.EscalationCode = escalationCode(marshal.CodeReworkLimit, t.EscalationReason)
		pauseMarshal(run, reworkLimitEscalationPause(*t))
	}
	return result, nil
}

// ReturnByUser sends a handed-in task back on the person's decision, with
// their reason. It takes the same rework path as a returned review, so the
// rework limit, reassignment and escalation apply unchanged. The reason is
// stored as the attempt's review, where the task's next brief can read it.
func (s *MarshalService) ReturnByUser(ctx context.Context, runID, taskID, reason string) (marshal.Verdict, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "", errors.New("a reason is required to return a task")
	}
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return "", err
	}
	if err = unfinishedMarshalOperation(run); err != nil {
		return "", err
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return "", fmt.Errorf("run %s has no task %s", runID, taskID)
	}
	manual := run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
	state := run.Tasks[i].State
	if state != marshal.HandedIn && !(manual && state == marshal.Accepted) {
		if manual && (state == marshal.Queued || state == marshal.Returned || state == marshal.Reassigned) {
			return "", fmt.Errorf("task %s is %s. Use /marshal build %s to build it", taskID, state, taskID)
		}
		return "", fmt.Errorf("task %s is %s. Only a hand-in awaiting a decision or accepted Manual work awaiting merge can be returned", taskID, state)
	}
	if s.ApprovalActor == nil {
		return "", errors.New("user approval source is unavailable")
	}
	user, err := s.ApprovalActor(ctx, runID, "return:"+taskID)
	if err != nil || user == "" {
		return "", errors.New("the return was not given by the person")
	}
	if manual {
		task := &run.Tasks[i]
		if err := s.loadOwnerReworkRequirements(ctx, runID, run, task); err != nil {
			return "", err
		}
		task.OwnerReworkRequirements = append(slices.Clone(task.OwnerReworkRequirements), reason)
		// Files the owner's reason allows join the task's scope, so the
		// rework he asked for is not refused by the scope gate. Only a
		// standalone default-edition Manual run: where Manual safeguards are
		// required a scope change goes through /marshal amend and its approval.
		if widened := manualReasonFiles(s.Repository, *task, reason); len(widened) > 0 && standaloneManualRun(run) {
			verdict, err := s.finishMarshalReturn(ctx, runID, run, rev, i, marshal.Review{Reviewer: user, Reasons: []string{reason}}, map[string]any{"returned_by": user, "scope_added": widened})
			if err != nil {
				return verdict, err
			}
			if _, err := s.applyOwnerTaskEdit(ctx, runID, taskID, ManualTaskEdit{AddFiles: widened}, user); err != nil {
				return verdict, fmt.Errorf("%s was returned, but its file list could not take %s: %w", taskID, strings.Join(widened, ", "), err)
			}
			return verdict, nil
		}
		if standaloneManualRun(run) {
			return s.finishMarshalReturn(ctx, runID, run, rev, i, marshal.Review{Reviewer: user, Reasons: []string{reason}}, map[string]any{"returned_by": user})
		}
	}
	return s.finishMarshalReturn(ctx, runID, run, rev, i, marshal.Review{Reviewer: user, Reasons: []string{reason}}, map[string]any{"returned_by": user})
}

func (s *MarshalService) gateInputs(ctx context.Context, runID, taskID string, run marshal.Run, domain constitution.Domain) (constitution.Envelope, constitution.RuntimeState, error) {
	now := s.clock()
	env := constitution.Envelope{DecisionID: runID + "-" + taskID + "-" + fmt.Sprint(now.UnixNano()), ConstitutionVersion: constitution.Current, Process: 6, ProjectID: s.ProjectID, SessionID: runID, Actor: "marshal-runtime", ActorRole: "orchestrator", Surface: constitution.SurfaceCore, Mode: constitution.ModeStandard, Domain: domain, Action: "marshal " + string(domain), Reversibility: constitution.ReversibleInternal, StateDigest: run.ApprovalScopeDigest, RequestedAt: now}
	if s.GateState == nil {
		return env, constitution.RuntimeState{}, errors.New("constitutional runtime state is unavailable")
	}
	state, err := s.GateState(ctx, runID, taskID)
	bound, found, bindingErr := s.constitutionService().SessionVersion(ctx, runID)
	if bindingErr != nil {
		return env, state, bindingErr
	}
	if found {
		env.ConstitutionVersion = bound
	}
	state.RuntimeConstitution = constitution.Current
	state.Now = now
	return env, state, err
}

// Charge records known and unknown usage in the durable decision stream.
func (s *MarshalService) Charge(ctx context.Context, runID, taskID, phase string, charge marshal.Charge) error {
	return s.chargeMarshal(ctx, runID, taskID, phase, charge, nil)
}

func (s *MarshalService) chargeMarshal(ctx context.Context, runID, taskID, phase string, charge marshal.Charge, wall *manualBuildWall) error {
	run, _, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	if err = unfinishedMarshalOperation(run); err != nil {
		return err
	}
	if phase == "" {
		return errors.New("charge phase is required")
	}
	recordCtx := ctx
	if wall != nil {
		recordCtx = context.WithoutCancel(ctx)
	}
	if err = s.recordMarshalCharge(recordCtx, runID, taskID, phase, charge); err != nil {
		return err
	}
	if wall != nil {
		wall.recorded = true
	}
	return nil
}

func (s *MarshalService) recordMarshalCharge(ctx context.Context, runID, taskID, phase string, charge marshal.Charge) error {
	data := map[string]any{"charge_phase": phase, "usage_units": charge.Tokens.Value, "usage_known": charge.Tokens.Known, "wall_ns": charge.WallTime.Nanoseconds(), "money": charge.Money.Value, "money_known": charge.Money.Known}
	if isExtremeBuild && !charge.Money.Known {
		if run, _, err := s.readRun(ctx, runID); err == nil {
			switch phase {
			case "verification":
				data["cost_provider"] = s.checkProviderOf(ctx, run)
			case "review":
				data["cost_provider"] = s.Reviewer
				if reviewer, _ := ctx.Value(reviewChargeProviderKey{}).(string); reviewer != "" {
					data["cost_provider"] = reviewer
				}
			default:
				if i := taskIndex(run, taskID); i >= 0 {
					data["cost_provider"] = run.Tasks[i].Worker
				}
			}
		}
	}
	return s.record(ctx, runID, taskID, events.EventTypeMarshalUsageCharged, data)
}

func (s *MarshalService) marshalUsage(ctx context.Context, runID, taskID string) (marshal.Charge, marshal.Charge, error) {
	history, err := s.Store.MarshalDecisions(ctx, runID)
	if err != nil {
		return marshal.Charge{}, marshal.Charge{}, err
	}
	task, planTotal := marshal.Charge{Tokens: marshal.Amount{Known: true}, Money: marshal.Amount{Known: true}}, marshal.Charge{Tokens: marshal.Amount{Known: true}, Money: marshal.Amount{Known: true}}
	add := func(to *marshal.Charge, e events.Event) {
		data := e.Data
		if data["charge_phase"] == nil {
			return
		}
		if known, _ := data["usage_known"].(bool); known {
			to.Tokens.Value += int64Number(data["usage_units"])
		} else {
			to.Tokens.Known = false
		}
		if known, _ := data["money_known"].(bool); known {
			to.Money.Value += int64Number(data["money"])
		} else {
			to.Money.Known = false
		}
		to.WallTime += time.Duration(int64Number(data["wall_ns"]))
	}
	for _, event := range history {
		add(&planTotal, event)
		if event.TaskID == taskID {
			add(&task, event)
		}
	}
	return task, planTotal, nil
}

// reviewUnlessPaused moves the run to Reviewing for a hand-in, unless the
// run is paused: another task (an auth pause, a hand-in that was not
// recorded) or the owner (pause, stop) paused it while this worker worked,
// and a hand-in must neither clear nor override that pause.
func reviewUnlessPaused(run *marshal.Run) {
	if run.Pause != nil || run.State == marshal.AwaitingUser {
		return
	}
	run.State = marshal.Reviewing
}

// manualKeptWorkBrief opens the brief of a build that continues the
// unfinished work an earlier build of the task left when its time ran out.
const manualKeptWorkBrief = "CONTINUE UNFINISHED WORK: the previous build of this task ran out of time. Its unfinished work (uncommitted edits, new files and any commits) is present in this worktree. Read it first (git status, git diff, git log) and continue from it; do not restart the task or discard that work.\n\n"

func containsMarshal(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}
func int64Number(v any) int64 {
	if f, ok := v.(float64); ok {
		return int64(f)
	}
	return 0
}

func isPermanentEscalationReason(reason string) bool {
	// An exhausted infrastructure retry names the provider's own failure,
	// which may mention a budget; the operator may still retry it.
	if strings.HasPrefix(reason, infraRetryEscalation) {
		return false
	}
	r := strings.ToLower(reason)
	for _, s := range []string{"budget", "quarantine", "suspension", "honeypot", "security", "governing files changed"} {
		if strings.Contains(r, s) {
			return true
		}
	}
	return false
}

// escalationCode is the code an escalation is stored with. It applies the
// old text rule once, to the machine text, so a permanent cause keeps its
// permanent code whatever its human text later says.
func escalationCode(base, machineText string) string {
	if strings.HasPrefix(machineText, infraRetryEscalation) {
		return marshal.CodeInfraRetry
	}
	r := strings.ToLower(machineText)
	for _, p := range []struct{ word, code string }{
		{"budget", marshal.CodeBudget}, {"quarantine", marshal.CodeQuarantine},
		{"suspension", marshal.CodeSuspension}, {"honeypot", marshal.CodeHoneypot},
		{"security", marshal.CodeSecurity}, {"governing files changed", marshal.CodeGoverningFilesChanged},
	} {
		if strings.Contains(r, p.word) {
			return p.code
		}
	}
	return base
}

var permanentEscalationCodes = map[string]bool{
	marshal.CodeBudget: true, marshal.CodeQuarantine: true, marshal.CodeSuspension: true,
	marshal.CodeHoneypot: true, marshal.CodeSecurity: true, marshal.CodeGoverningFilesChanged: true,
}

// isPermanentEscalation decides by code; a task escalated by an older build
// has no code and is judged by its text, as before.
func isPermanentEscalation(t marshal.Task) bool {
	if t.EscalationCode != "" {
		return permanentEscalationCodes[t.EscalationCode]
	}
	return isPermanentEscalationReason(t.EscalationReason)
}

func unpauseIfNoEscalated(run *marshal.Run) {
	if run.Pause.SafetyDecision() {
		return
	}
	for _, t := range run.Tasks {
		if t.State == marshal.Escalated || t.State == marshal.Cancelled {
			return
		}
	}
	if run.State == marshal.AwaitingUser {
		run.State = marshal.Dispatching
		run.Pause = nil
	}
}

// Reassign moves an escalated task to another worker on the runtime's own
// decision. A governed Process 05 task stays on its approved plan's worker.
func (s *MarshalService) Reassign(ctx context.Context, runID, taskID, worker string) error {
	return s.reassign(ctx, runID, taskID, worker, "")
}

// ReassignByOperator is the operator's reassignment. In the private edition
// it may also switch a governed Process 05 task to another provider within
// its approved plan version; the switch is recorded with its reason.
func (s *MarshalService) ReassignByOperator(ctx context.Context, runID, taskID, worker, reason string) error {
	if strings.TrimSpace(reason) == "" {
		reason = "operator reassignment"
	}
	return s.reassign(ctx, runID, taskID, worker, reason)
}

func (s *MarshalService) reassign(ctx context.Context, runID, taskID, worker, operatorReason string) error {
	// worker is "provider [model] [effort]"; a named model and effort are
	// checked against what the provider's installed CLI offers.
	command, _ := ctx.Value(runCommandCommitKey{}).(marshal.RunCommand)
	byOwner := operatorReason != "" && !command.SelfApproved
	worker, choice, err := s.reassignTarget(ctx, worker, byOwner)
	if err != nil {
		return err
	}
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	if err = unfinishedMarshalOperation(run); err != nil {
		return err
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return errors.New("task not found")
	}
	t := &run.Tasks[i]
	// The owner may move the task its own escalation stop names to another
	// worker ("Move to …"), as RetryTask lets the owner retry it.
	ownerMovesStoppedTask := byOwner && t.State == marshal.Escalated && run.Pause.SafetyDecision() &&
		run.Pause.TaskID == taskID && run.Pause.Action == marshal.PauseRetryTask
	if isExtremeBuild && run.Pause.SafetyDecision() && !ownerMovesStoppedTask {
		return marshalPauseError(run)
	}
	if isExtremeBuild && !byOwner && t.State == marshal.Escalated {
		return errors.New(marshal.SafetyPauseReason(marshal.CodeEscalated))
	}
	sameWorker := marshalHarnessName(worker) == marshalHarnessName(t.Worker)
	if !byOwner && !sameWorker && t.HasOwnerWorker() {
		return errors.New("only the owner can change a task's pinned provider")
	}
	if command.SelfApproved {
		modelName, effort := t.WorkerModelEffort()
		if choice != nil || !sameWorker && (modelName != "" || effort != "") {
			return errors.New("only the owner can change a task's model or effort")
		}
	}
	// An owner can move a queued native task before its first build.
	// Queued governed switches retain the edition's plan-binding rule.
	queued := t.State == marshal.Queued && (byOwner && t.Mode == marshal.Native ||
		operatorReason != "" && governedProviderSwitchAllowed)
	if t.State == marshal.Escalated {
		if isPermanentEscalation(*t) {
			return fmt.Errorf("cannot reassign task with escalation reason: %s", t.EscalationReason)
		}
	} else if t.State != marshal.Reassigned && !queued {
		return errors.New("only escalated tasks can be reassigned")
	}
	if worker == "" {
		return errors.New("worker is required")
	}
	if choice != nil && t.Mode != marshal.Native {
		// A governed task's model is its approved plan's binding.
		if !choice.ByDefault {
			return fmt.Errorf("task %s is governed by its approved plan, which sets its model; name the worker alone", t.PlanTaskID)
		}
		choice = nil
	}
	// The same worker with another model or effort the owner named is a
	// change too.
	if current := t.WorkerChoiceFor(t.Worker); sameWorker &&
		(choice == nil || choice.ByDefault || current != nil && current.ModelArg == choice.ModelArg && current.EffortArg == choice.EffortArg) {
		return errors.New("cannot reassign to the same harness")
	}
	policy := s.projectSettingsSnapshot(ctx, run.Settings)
	if !policy.ProviderEnabled(worker) {
		return fmt.Errorf("provider %s is turned off in project settings. Run /marshal settings %s-enabled on, then reassign again", worker, worker)
	}
	previous := t.Worker
	providerSwitch, err := s.governedProviderSwitch(ctx, run, *t, worker, operatorReason != "")
	if err != nil {
		return err
	}
	drivers := s.Drivers
	if t.Mode == marshal.Governed && s.GovernedDrivers != nil {
		drivers = s.GovernedDrivers
	}
	if d := drivers[worker]; d == nil || d.Mode() != t.Mode {
		return fmt.Errorf("worker %s does not support task mode %s", worker, t.Mode)
	}
	t.Worker = worker
	// The owner's choice is kept on the task; the runtime's own move ends it.
	t.OwnerWorker = ""
	if byOwner {
		t.OwnerWorker = worker
		t.OwnerRebuildPending = !queued
	}
	// nil when neither a named choice nor the owner's default applies: the
	// provider's own model runs.
	t.WorkerChoice = choice
	if !queued {
		if err := marshal.SetTaskState(t, marshal.Reassigned); err != nil {
			return err
		}
	}
	t.EscalationReason = ""
	t.EscalationCode = ""
	if t.ReturnsByAgent == nil {
		t.ReturnsByAgent = map[string]int{}
	}
	if !command.SelfApproved {
		retireWorkerReturns(t, worker)
	}
	if run.CloseAuthorization != nil {
		run.CloseAuthorization.Voided = true
	}
	if run.State == marshal.Drafting {
		run.DesignReview = nil
	}
	if isExtremeBuild && ownerMovesStoppedTask {
		t.OwnerRetryCredit = true
		continueSafetyRun(&run)
	}
	unpauseIfNoEscalated(&run)
	if err = s.save(ctx, runID, run, rev); err != nil {
		return err
	}
	data := map[string]any{"worker": worker}
	if choice != nil {
		data["model"], data["effort"] = choice.Model, choice.Effort
	}
	if operatorReason != "" {
		data["actor"] = "operator"
		data["previous_worker"] = previous
		data["reason"] = operatorReason
		if command.Source != "" {
			data["source"] = command.Source
		}
		if command.SelfApproved {
			data["self_approved"] = true
		}
	}
	if providerSwitch != "" {
		data["provider_switch"] = true
		data["planned_worker"] = providerSwitch
	}
	if err = s.record(ctx, runID, taskID, events.EventTypeMarshalTaskReassigned, data); err != nil {
		return err
	}
	err = s.Charge(ctx, runID, taskID, "reassign", marshal.Charge{Tokens: marshal.Amount{Known: true}, Money: marshal.Amount{Known: true}})
	return err
}

func (s *MarshalService) RetryTask(ctx context.Context, runID, taskID string, freshSession bool) error {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	if i := taskIndex(run, taskID); i >= 0 {
		if err = s.OwnerConversationOn(runID, run.Tasks[i]); err != nil {
			return err
		}
	}
	if err = unfinishedMarshalOperation(run); err != nil {
		return err
	}
	if manualHandInRetryTask(run, taskID) {
		_, err := s.retryManualHandIn(ctx, runID, run, taskID)
		return err
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return errors.New("task not found")
	}
	t := &run.Tasks[i]
	command, _ := ctx.Value(runCommandCommitKey{}).(marshal.RunCommand)
	if !command.SelfApproved && t.State == marshal.Returned && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return fmt.Errorf("Task %s was returned. Run /marshal build %s to build it again.", taskID, taskID)
	}
	if isExtremeBuild && run.Pause.SafetyDecision() &&
		(command.SelfApproved || run.Pause.Action != marshal.PauseRetryTask || run.Pause.TaskID != taskID) {
		return marshalPauseError(run)
	}
	if command.SelfApproved && t.State == marshal.Escalated {
		return errors.New(marshal.SafetyPauseReason(marshal.CodeEscalated))
	}
	if isExtremeBuild && command.SelfApproved && t.State == marshal.Returned {
		if err := s.checkFreshRetry(ctx, runID, run, rev, i); err != nil {
			return err
		}
	}
	if handled, retryErr := s.retryExpiredApprovalWait(ctx, runID, run, rev, i); handled {
		return retryErr
	}
	if t.State != marshal.Escalated && t.State != marshal.Returned {
		if t.State == marshal.HandedIn {
			return fmt.Errorf("task is %s; use /marshal return %s <reason> to request rework", t.State, taskID)
		}
		return fmt.Errorf("task is %s; /marshal retry applies to returned or escalated tasks. Choose Ctrl+K Continue or use the Web Continue button", t.State)
	}
	// Check retained work before changing counters or the retry state.
	if t.ResultCommit != "" && t.FailedAttemptCommit == "" && !reworkInTaskLane(run, *t) {
		if t.QuarantinedRef != "" || !marshalCommitPattern.MatchString(t.ResultCommit) {
			return ErrStaleBase
		}
		if _, err := gitMarshal(ctx, s.Repository, "cat-file", "-e", t.ResultCommit+"^{commit}"); err != nil {
			return ErrStaleBase
		}
		if _, err := gitMarshal(ctx, s.Repository, "merge-base", "--is-ancestor", run.BaseCommit, t.ResultCommit); err != nil {
			return ErrStaleBase
		}
	}
	wasEscalated := t.State == marshal.Escalated
	if isPermanentEscalation(*t) {
		return fmt.Errorf("cannot retry task with escalation reason: %s", t.EscalationReason)
	}
	hasOtherWorker := s.otherWorkerFor(ctx, run.Settings, t.Worker, t.Mode) != ""
	// Zero means no bound (Extreme); Community bounds fresh-session retries.
	maxFresh := buildMaxFreshSessionRetries()
	if !hasOtherWorker {
		if !freshSession {
			return errors.New("single provider retry requires a fresh session")
		}
		if maxFresh > 0 && t.FreshSessionRetries >= maxFresh {
			return errors.New("maximum fresh session retries exceeded")
		}
		t.FreshSessionRetries++
	} else if freshSession {
		if maxFresh > 0 && t.FreshSessionRetries >= maxFresh {
			return errors.New("maximum fresh session retries exceeded")
		}
		t.FreshSessionRetries++
	}
	if wasEscalated {
		if err := marshal.TransitionTask(t.State, marshal.Returned); err != nil {
			return err
		}
	} else {
		prepareReturnedTaskRetry(run, t)
	}
	if err := marshal.SetTaskState(t, marshal.Returned); err != nil {
		return err
	}
	if !command.SelfApproved {
		t.OwnerRebuildPending = true
	}
	t.EscalationReason = ""
	t.EscalationCode = ""
	if isExtremeBuild && !command.SelfApproved && !run.Pause.SafetyDecision() {
		t.OwnerRetryCredit = true
	}
	if isExtremeBuild && !command.SelfApproved && run.Pause.SafetyDecision() && run.Pause.TaskID == taskID && run.Pause.Action == marshal.PauseRetryTask {
		t.OwnerRetryCredit = true
		continueSafetyRun(&run)
	}
	if !command.SelfApproved && t.ReturnsByAgent != nil && (wasEscalated || isExtremeBuild) {
		retireWorkerReturns(t, t.Worker)
	}
	resetInfraRetries(t)
	if run.CloseAuthorization != nil {
		run.CloseAuthorization.Voided = true
	}
	if run.State == marshal.Drafting {
		run.DesignReview = nil
	}
	unpauseIfNoEscalated(&run)
	if err = s.save(ctx, runID, run, rev); err != nil {
		return err
	}
	s.forgetLaneAdmissionRetry(runID, taskID)
	return s.record(ctx, runID, taskID, events.EventTypeMarshalTaskReturned, map[string]any{"retry": true, "fresh_session": freshSession})
}

func (s *MarshalService) CancelTask(ctx context.Context, runID, taskID string) error {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	if err = unfinishedMarshalOperation(run); err != nil {
		return err
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return errors.New("task not found")
	}
	t := &run.Tasks[i]
	if t.State != marshal.Escalated && run.ReworkDropTask() != taskID {
		return errors.New("only escalated tasks and tasks paused at their rework limit can be cancelled")
	}
	if isPermanentEscalation(*t) {
		return fmt.Errorf("cannot cancel task with escalation reason: %s", t.EscalationReason)
	}
	if s.dispatchLive(runID, taskID) {
		return errors.New("the task still has a live worker")
	}
	if err := marshal.SetTaskState(t, marshal.Cancelled); err != nil {
		return err
	}
	if run.CloseAuthorization != nil {
		run.CloseAuthorization.Voided = true
	}
	if run.Pause != nil && run.Pause.TaskID == taskID && run.Pause.SafetyDecision() {
		run.Pause = nil
	}
	// Cancellation does not satisfy the approved task's criteria or remove
	// its dependency obligations. Only a reviewed scope amendment can do so.
	pauseMarshal(&run, marshal.Pause{Reason: "task " + taskID + " cancelled; approved plan scope requires review",
		Resolutions: []string{"create and approve an amended plan that removes or replaces the cancelled task and updates its dependencies, then /marshal use-plan"}, Code: marshal.CodeTaskCancelled, Action: marshal.PauseUsePlan, TaskID: taskID})
	if err = s.save(ctx, runID, run, rev); err != nil {
		return err
	}
	return s.record(ctx, runID, taskID, events.EventTypeMarshalTaskCancelled, map[string]any{"reason": "cancelled by operator"})
}

func (s *MarshalService) Merge(ctx context.Context, runID, taskID string) error {
	return s.merge(ctx, runID, taskID, ManualCheckedMerge{}, "", nil)
}

// merge integrates an accepted result. acceptance is the decision event of an
// owner's merge order that also accepts the hand-in: it is recorded only once
// the staged result may be merged, so a refused merge changes no review state.
func (s *MarshalService) merge(ctx context.Context, runID, taskID string, checked ManualCheckedMerge, actor string, acceptance *events.Event) (retErr error) {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	if err := s.requireUncancelledScope(ctx, runID, run, rev); err != nil {
		return err
	}
	ownerChecked := checked.Attempt != 0 && actor != "" && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
	mergeable := func(t marshal.Task) bool {
		return t.State == marshal.Accepted || acceptance != nil && t.State == marshal.HandedIn || ownerChecked && t.OwnerCheckedMergeEligible()
	}
	i := taskIndex(run, taskID)
	if i < 0 || !mergeable(run.Tasks[i]) {
		return errors.New("task is not accepted")
	}
	if line := run.Tasks[i].DoesNotCompile(); line != "" {
		return errors.New(line + "; " + marshal.DoesNotCompileAction(taskID))
	}
	if reason := mergeBlocked(run, i); reason != "" {
		return errors.New(reason)
	}
	accepted := run.Tasks[i].ResultCommit
	sourceState := run.Tasks[i].State
	accepting := acceptance != nil && sourceState == marshal.HandedIn
	if err := s.checkHoneypotAdmission(ctx, run.Tasks[i], accepted); err != nil {
		return err
	}
	if !marshalCommitPattern.MatchString(accepted) {
		return errors.New("accepted result commit is missing or invalid")
	}
	if _, err = gitMarshal(ctx, s.Repository, "cat-file", "-e", accepted+"^{commit}"); err != nil {
		return err
	}
	if !run.Tasks[i].BuildGateRecorded() {
		// No gate result is recorded for this exact commit (an edit or an
		// older record): run Marshal's own build gate here, so nothing can
		// switch it off.
		verdict := s.gateCommitVerdict(ctx, accepted, run.Tasks[i].BaseCommit)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		run, rev, err = s.load(ctx, runID)
		if err != nil {
			return err
		}
		if err := s.requireUncancelledScope(ctx, runID, run, rev); err != nil {
			return err
		}
		i = taskIndex(run, taskID)
		if i < 0 || run.Tasks[i].State != sourceState || !mergeable(run.Tasks[i]) || run.Tasks[i].ResultCommit != accepted {
			return errors.New("the task changed while its build was checked; check it again")
		}
		if reason := mergeBlocked(run, i); reason != "" {
			return errors.New(reason)
		}
		recordBuildGate(&run.Tasks[i], verdict, accepted)
		if verdict.Conclusive || verdict.Note != "" {
			if err = s.save(ctx, runID, run, rev); err != nil {
				return err
			}
			run, rev, err = s.load(ctx, runID)
			if err != nil {
				return err
			}
			if i = taskIndex(run, taskID); i < 0 || run.Tasks[i].State != sourceState || !mergeable(run.Tasks[i]) || run.Tasks[i].ResultCommit != accepted {
				return errors.New("the task changed while its build was checked; check it again")
			}
		}
		if line := run.Tasks[i].DoesNotCompile(); line != "" {
			return errors.New(line + "; " + marshal.DoesNotCompileAction(taskID))
		}
		if verdict.Note != "" && s.RecordActivity != nil {
			s.RecordActivity(taskID + ": " + verdict.Note)
		}
	}
	if err := s.checkGoverningIntegrity(ctx, runID, run); err != nil {
		return err
	}
	if err := s.approveReservedMerge(ctx, runID, taskID, run, rev); err != nil {
		return err
	}
	branch := integrationBranch(runID, run)
	dir := filepath.Join(s.Worktrees, integrationTaskID(runID, run))
	anyMerged := false
	for _, t := range run.Tasks {
		if t.State == marshal.Merged {
			anyMerged = true
		}
	}
	before := run.BaseCommit
	existingIntegration := false
	if head, exists, obsErr := s.observeIntegrationHead(ctx, runID, run); obsErr != nil {
		return obsErr
	} else if exists && head != "" {
		if _, ancErr := gitMarshal(ctx, s.Repository, "merge-base", "--is-ancestor", run.BaseCommit, head); ancErr != nil {
			return errors.New("private integration head is not a descendant of approved base")
		}
		before = head
		existingIntegration = true
	} else if anyMerged {
		return errors.New("private integration head is missing")
	}
	// A merge driver named in .gitattributes runs a configured command during
	// the merge. A hand-in that adds one is returned instead of merged, so a
	// worker cannot choose code for the runtime to run.
	if sets, derr := marshalSetsMergeDriverFrom(ctx, s.Repository, before, accepted); derr != nil {
		return derr
	} else if sets {
		const reason = "merge refused: the hand-in declares a merge driver in .gitattributes"
		if ownerChecked && sourceState != marshal.Accepted && !accepting {
			return &MergeRefusedError{TaskID: taskID, Reason: reason, Kind: MergeRefusedOther}
		}
		return s.returnUnmergeable(ctx, runID, run, rev, i, before, reason, nil)
	}
	if ownerChecked {
		ctx = context.WithValue(ctx, ownerCheckedMergeKey{}, checked)
	}
	intent, refusal, err := s.stageMergeCandidate(ctx, runID, run, rev, i, before, dir)
	if err != nil {
		return err
	}
	if refusal != "" {
		if ownerChecked && (sourceState != marshal.Accepted && !accepting || strings.HasPrefix(refusal, mergeCheckRefused)) ||
			standaloneManualRun(run) && strings.HasPrefix(refusal, mergeCheckRefused) {
			// A check that failed at the merge does not send a finished
			// hand-in back for rework by itself: nothing changes, and the
			// owner is told the whole reason.
			return &MergeRefusedError{TaskID: taskID, Reason: refusal, Kind: mergeRefusalKind(refusal)}
		}
		if standaloneManualRun(run) && strings.HasPrefix(refusal, mergeBuildNotRun) {
			// A build that could not run says nothing about the hand-in: it is
			// not sent back for rework, and the owner is told why it did not
			// merge.
			return &MergeRefusedError{TaskID: taskID, Reason: refusal, Kind: MergeRefusedOther}
		}
		data := map[string]any{}
		if strings.HasPrefix(refusal, ErrStaleBase.Error()) {
			data["merge_refusal"] = ErrStaleBase.Error()
		}
		return s.returnUnmergeable(ctx, runID, run, rev, i, before, refusal, data)
	}
	if accepting {
		// Saved together with the merge's journal below, so no stop in between
		// leaves a task accepted that nobody merges.
		if err := marshal.SetTaskState(&run.Tasks[i], marshal.Accepted); err != nil {
			return err
		}
		intent.OwnerAccepted = true
	} else {
		acceptance = nil
	}
	next := run
	next.Tasks = append([]marshal.Task(nil), run.Tasks...)
	if intent.MatchesOwnerCheckedResult(run, run.Tasks[i]) {
		// The journal records the direct transition. Until publication the
		// hand-in keeps its original state and review.
		if err := intent.ApplyCheckedMerge(run, &next.Tasks[i]); err != nil {
			return err
		}
	} else if err := marshal.SetTaskState(&next.Tasks[i], marshal.Merged); err != nil {
		return err
	}
	next.Tasks[i].MergeCheckSkipped = intent.CheckSkipped
	next.Tasks[i].MergeChecksNotRun = intent.ChecksNotRun
	if intent.ChecksRun && !intent.CheckSkipped && next.Tasks[i].CheckCouldNotRun() {
		// It could not run on the hand-in, but did at the merge, and passed.
		next.Tasks[i].OwnerCheckState, next.Tasks[i].OwnerCheckLine = marshal.OwnerCheckPassed, ""
	}
	next.State = marshal.Merging
	all := true
	for _, t := range next.Tasks {
		// A task the owner dropped is outside the remaining integration scope.
		if t.State != marshal.Merged && !marshal.TaskDropped(next, t) {
			all = false
		}
	}
	if all {
		next.State = marshal.Verifying
	}
	if ownerChecked && run.Pause != nil {
		if run.Pause.ResolvesWithOwnerMerge(taskID) {
			next.Pause = nil
		} else {
			pause := *run.Pause
			pause.ResumeState = next.State
			next.State, next.Pause = run.State, &pause
		}
	}
	op := &marshal.LifecycleOperation{Kind: "merge", TaskID: taskID, Dir: dir, Target: "refs/heads/" + branch, Before: before, After: accepted, Next: &next, Event: events.Event{Type: events.EventTypeMarshalTaskMerged, Data: map[string]any{"candidate": intent.Candidate, "candidate_tree": intent.CandidateTree, "expected_head": intent.ExpectedHead, "revalidated": intent.Revalidated}}, Merge: intent}
	if len(intent.ReviewNotes) > 0 {
		op.Event.Data[acceptedReviewNotesKey] = intent.ReviewNotes
	}
	if ownerChecked {
		op.Event.Data["actor"] = actor
		op.Event.Data["accepted_by"] = ManualMergeAcceptance
		if checked.Warning != "" {
			op.Event.Data["merge_warning"] = checked.Warning
		}
	}
	if intent.ArchitectureReceipt != "" {
		// Journaled with the intent, so a merge finished by recovery keeps it.
		op.Event.Data["architecture_contract"] = intent.ArchitectureContract
		op.Event.Data["architecture_receipt"] = intent.ArchitectureReceipt
	}
	rev, err = s.beginOperationWith(ctx, runID, run, rev, op, acceptance)
	if err != nil {
		return err
	}
	if err = s.atLifecycleBoundary("merge", "intent"); err != nil {
		return err
	}
	effectCompleted := false
	defer func() {
		if !effectCompleted {
			if abandonErr := s.abandonOperation(ctx, runID, op); abandonErr != nil {
				retErr = errors.Join(retErr, abandonErr)
			}
		}
	}()

	if !anyMerged {
		wm := worktree.New(s.Repository, s.Worktrees)
		if existingIntegration {
			if _, err = wm.Resume(ctx, model.WorktreeRequest{TaskID: integrationTaskID(runID, run), Branch: branch, BaseCommit: before}); err != nil {
				return err
			}
		} else if _, err = wm.Prepare(ctx, model.WorktreeRequest{TaskID: integrationTaskID(runID, run), Branch: branch, BaseCommit: run.BaseCommit}); err != nil {
			return err
		}
	}
	if err = s.atLifecycleBoundary("merge", "worktree"); err != nil {
		effectCompleted = true // Simulated crash must retain the journal.
		return err
	}
	// The checkout must be the clean, run-owned integration source at the
	// expected head before it moves; otherwise nothing was published.
	if err = s.checkIntegrationCheckout(ctx, intent, op.Target, before, ""); err != nil {
		return err
	}
	// The candidate publishes only under the architecture it was checked
	// against. An architecture accepted since staging abandons the merge with
	// nothing published; merging again stages and checks it afresh.
	if reason := s.architectureIntentCurrentEdition(ctx, run, intent); reason != "" {
		return fmt.Errorf("merge of %s was not published: %s since the candidate was checked; merge it again to check it against the current architecture", taskID, reason)
	}
	// From here the checkout may have moved: the journal is held for
	// recovery rather than abandoned.
	effectCompleted = true
	if err = s.publishMergeCandidate(ctx, intent, op.Target); err != nil {
		return err
	}
	// The merge commit is made under the accepted architecture. A binding
	// that could not be recorded is named in the merge's own record.
	if bindErr := s.recordArchitectureCommit(ctx, dir, "", "merged", taskID); bindErr != nil {
		op.Event.Data["architecture_binding_error"] = bindErr.Error()
	}
	if err = s.afterOperationEffect(op); err != nil {
		return err
	}
	if err = s.completeOperation(ctx, runID, rev, op); err != nil {
		return err
	}
	if intent.ThreeWay && s.RecordActivity != nil {
		// One line: the head had moved, Git merged the two changes without a
		// conflict, and the merged result was built in both editions.
		line := taskID + " merged onto the newer integration head without a conflict"
		if intent.ThreeWayBuilt {
			line += "; go build ./... and go build -tags governed ./... pass"
		} else if len(intent.ChecksNotRun) > 0 {
			line += "; not run: " + strings.Join(intent.ChecksNotRun, "; ")
		} else {
			line += "; the project has no go.mod, so there was no edition build to run"
		}
		s.RecordActivity(line)
	}
	return nil
}

func (s *MarshalService) VerifyMerged(ctx context.Context, runID string, charge marshal.Charge) (decision verification.Decision, retErr error) {
	// Proof construction, source admission and provider failures all stop the
	// same durable lifecycle. Retain the cause even when the caller disconnects.
	defer func() {
		if retErr != nil {
			retErr = s.pauseVerificationFailure(ctx, runID, retErr)
		}
	}()
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return verification.Blocked, err
	}
	if err := run.ValidateReviewPolicy(); err != nil {
		return verification.Blocked, err
	}
	run, rev, err = s.observeMarshalCompatibility(ctx, runID, run, rev)
	if err != nil {
		return verification.Blocked, err
	}
	if err := s.requireUncancelledScope(ctx, runID, run, rev); err != nil {
		return verification.Blocked, err
	}

	if err = unfinishedMarshalOperation(run); err != nil {
		return verification.Blocked, err
	}
	if run.State == marshal.AwaitingUser && run.Pause != nil && run.Pause.ResumeState == marshal.Verifying {
		if run.Pause.SafetyDecision() {
			return verification.Blocked, marshalPauseError(run)
		}
		run.State = marshal.Verifying
		run.Pause = nil
	}
	if run.State != marshal.Verifying {
		return verification.Blocked, errors.New("run is not ready for verification")
	}
	manual := run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
	if manual && run.ManualVerificationCommit != "" {
		run.ManualVerificationCommit = ""
		setFinalChecks(&run, false, nil)
		if err := s.save(ctx, runID, run, rev); err != nil {
			return verification.Blocked, err
		}
		rev++
	}
	// An approved opt-out of the final model check is proven by the approved
	// checks alone; the verifier's availability is never consulted.
	if checksOnlyDelivery(run) {
		return s.verifyChecksOnly(ctx, runID, run, rev, charge)
	}
	if s.Verify == nil {
		return verification.Blocked, s.pauseUnavailableVerifier(ctx, runID, run, rev, errors.New("verifier is unavailable"))
	}
	if err = s.requireIndependentVerifier(ctx, run); err != nil {
		return verification.Blocked, s.pauseUnavailableVerifier(ctx, runID, run, rev, err)
	}
	head, err := gitMarshal(ctx, filepath.Join(s.Worktrees, integrationTaskID(runID, run)), "rev-parse", "HEAD")
	if err != nil {
		return verification.Blocked, err
	}
	s.codeEvidenceVerify(ctx, runID, run, head)
	if err := s.settleFinishedExecution(ctx, run); err != nil {
		return verification.Blocked, err
	}
	if s.requiredIntegrationSource != nil && !standaloneManualRun(run) {
		if err := s.requiredIntegrationSource(ctx, runID, run, head); err != nil {
			return verification.Blocked, err
		}
	}
	session, binding, captureStage, err := s.verifyWithCheckerFailover(ctx, runID, run, head, s.requiredCanonicalVerification == nil || standaloneManualRun(run))
	if errors.Is(err, errRepositoryVerificationTimeout) {
		return verification.Blocked, s.pauseVerificationFailure(ctx, runID, err)
	}
	var exhausted *checkerExhaustedError
	if err != nil && (!captureStage || errors.As(err, &exhausted)) {
		return verification.Blocked, s.pauseUnavailableVerifier(ctx, runID, run, rev, err)
	}
	if err != nil {
		return verification.Blocked, err
	}
	result := verification.Evaluate(session, binding, s.clock())
	setFinalChecks(&run, session.HasSkippedChecks(), sessionChecksNotRun(session))
	if err := s.Charge(ctx, runID, "", "verification", charge); err != nil {
		return result, err
	}
	if result == verification.VerifiedComplete && manual {
		run.ManualVerificationCommit = head
	}
	if result == verification.VerifiedComplete && run.Compatibility != nil {
		run.Compatibility.Disposition = "reviewed-current-runtime"
	}
	if result != verification.VerifiedComplete {
		pause := refusedIntegration(run, head, session, result)
		pauseMarshal(&run, pause)
	}
	if err = s.save(ctx, runID, run, rev); err != nil {
		return result, err
	}
	return result, nil
}

func (s *MarshalService) Close(ctx context.Context, runID string) error {
	err := s.closeRun(ctx, runID, nil, false)
	var stage *closeVerificationError
	if errors.As(err, &stage) {
		return stage.err
	}
	return err
}

// closeVerificationError marks a close that stopped while verifying the
// integrated result, so a run closing on its own can stop for the person the
// way a separate verification does. A result means the verification ran and
// did not pass.
type closeVerificationError struct {
	err     error
	result  verification.Decision
	session verification.Session
}

func (e *closeVerificationError) Error() string { return e.err.Error() }
func (e *closeVerificationError) Unwrap() error { return e.err }

func closeVerificationStage(err error) error {
	if err == nil {
		return nil
	}
	return &closeVerificationError{err: err}
}

func (s *MarshalService) closeRun(ctx context.Context, runID string, observe MarshalObserver, ownerDelivery bool) (retErr error) {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return closeVerificationStage(err)
	}
	if OwnerDeliveryRequired(run) && !ownerDelivery {
		return ErrOwnerDeliveryRequired
	}
	if err := run.ValidateReviewPolicy(); err != nil {
		return closeVerificationStage(err)
	}
	run, rev, err = s.observeMarshalCompatibility(ctx, runID, run, rev)
	if err != nil {
		return closeVerificationStage(err)
	}
	if err := s.requireUncancelledScope(ctx, runID, run, rev); err != nil {
		return closeVerificationStage(err)
	}

	if err = unfinishedMarshalOperation(run); err != nil {
		return closeVerificationStage(err)
	}
	// The final check of a standalone Manual run is the owner's choice: when it
	// did not pass, their close still delivers and the record says how it ended.
	// The pause stays on the run until the delivery is done.
	override := run.FinalCheckOverride()
	if run.State != marshal.Verifying && override == nil {
		return errors.New("run is not verified")
	}
	if err := s.checkGoverningIntegrity(ctx, runID, run); err != nil {
		return err
	}
	manual := run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
	exception := ownerDelivery && run.OwnerDeliveryException != ""
	checksOnly := checksOnlyDelivery(run) || exception
	if !manual && !checksOnly {
		if s.Verify == nil {
			return closeVerificationStage(s.pauseUnavailableVerifier(ctx, runID, run, rev, errors.New("verifier is unavailable")))
		}
		if err = s.requireIndependentVerifier(ctx, run); err != nil {
			return closeVerificationStage(s.pauseUnavailableVerifier(ctx, runID, run, rev, err))
		}
	}
	project, err := s.Store.Project(ctx)
	if err != nil {
		return err
	}
	if project.DefaultBranch == "" {
		return errors.New("project target branch is missing")
	}
	if err = s.validateDelivery(ctx, run); err != nil {
		return err
	}
	// A checkout that would refuse the delivery says so before verification
	// runs again, so each retry costs nothing until it can succeed.
	// A default-edition Manual run delivers like the owner's own git merge:
	// onto the branch as it is now, beside uncommitted changes Git can keep.
	standalone := standaloneManualRun(run)
	// A default-edition Manual order delivers to the branch it was given on
	// (deliveryBranch); every other run to the project's branch.
	branch := deliveryBranch(run, project)
	if standalone {
		if _, err := gitMarshal(ctx, s.Repository, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}"); err != nil {
			return &DeliveryStopError{Reason: fmt.Sprintf("The branch %s, where this order was given, is no longer there.", branch), Next: "Ask the Marshal to redo the order on your branch as it is now."}
		}
	}
	if err = s.deliveryPrecheck(ctx, branch, standalone); err != nil {
		return err
	}
	dir := filepath.Join(s.Worktrees, integrationTaskID(runID, run))
	if standalone {
		if err := s.catchUpManualIntegration(ctx, runID, run, dir, branch); err != nil {
			return err
		}
	}
	head, err := gitMarshal(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return closeVerificationStage(err)
	}
	if err := s.settleFinishedExecution(ctx, run); err != nil {
		return closeVerificationStage(err)
	}
	// The delivered head is checked against the accepted architecture
	// before any verification turn and before the target moves; checks-only
	// delivery takes the same check. A Manual run only records drift.
	if ctx, err = s.architectureDeliveryGateEdition(ctx, run, head); err != nil {
		return err
	}
	if s.requiredIntegrationSource != nil && !standaloneManualRun(run) {
		if err := s.requiredIntegrationSource(ctx, runID, run, head); err != nil {
			return closeVerificationStage(err)
		}
	}
	var receipt *verification.ChecksOnlyReceipt
	if manual {
		if run.ManualVerificationCommit != head && !marshal.ManualSafeguardsOptional {
			return errors.New("run /marshal check before closing this integration commit")
		}
	} else if checksOnly {
		if exception && !ownerExceptionForHead(run, head) {
			return model.ErrConflict
		}
		authority := "owner-close"
		if !ownerDelivery && run.ValidCloseAuthorization() {
			authority = "standing-close-authorization"
		}
		observed, err := s.runChecksOnlyReceipt(ctx, runID, run, head, authority)
		if err != nil {
			if errors.Is(err, errRepositoryVerificationTimeout) {
				return closeVerificationStage(s.pauseVerificationFailure(ctx, runID, err))
			}
			return closeVerificationStage(fmt.Errorf("integrated result is not verified: %w", err))
		}
		if !observed.DeliveryEligible() {
			return &closeVerificationError{err: errors.New("integrated result is not verified"), result: verification.VerificationFailed, session: checksOnlySession(observed)}
		}
		receipt = &observed
		setFinalChecks(&run, observed.HasSkippedChecks(), receiptChecksNotRun(observed))
	} else {
		// A checker that cannot produce a verdict for a provider-side reason
		// is set aside for this run and the check moves to the next one.
		session, binding, _, err := s.verifyWithCheckerFailover(ctx, runID, run, head, s.requiredCanonicalVerification == nil)
		if err != nil {
			if errors.Is(err, errRepositoryVerificationTimeout) {
				return closeVerificationStage(s.pauseVerificationFailure(ctx, runID, err))
			}
			// Say why: a bare "not verified" hid a context or budget refusal
			// behind a session that had in fact verified.
			return closeVerificationStage(fmt.Errorf("integrated result is not verified: %w", s.pauseUnavailableVerifier(ctx, runID, run, rev, err)))
		}
		setFinalChecks(&run, session.HasSkippedChecks(), sessionChecksNotRun(session))
		if result := verification.Evaluate(session, binding, s.clock()); result != verification.VerifiedComplete {
			return &closeVerificationError{err: errors.New("integrated result is not verified"), result: result, session: session}
		}
	}
	// What moves the target must be exactly the commit that was verified.
	if after, err := gitMarshal(ctx, dir, "rev-parse", "HEAD"); err != nil || after != head {
		return errors.New("the integration branch moved during verification")
	}
	// The checkpoint is real: the target's current commit is recorded as a ref
	// before the target moves, so the close is undone by moving the target
	// back to it. A checkpoint ID with nothing behind it would satisfy the
	// mutating-domain rule on paper only.
	target := "refs/heads/" + branch
	old, err := gitMarshal(ctx, s.Repository, "rev-parse", target)
	if err != nil {
		return err
	}
	if old != run.BaseCommit && !(standalone && gitIsAncestor(ctx, s.Repository, old, head)) {
		return &DeliveryStopError{Reason: fmt.Sprintf("%s has new commits since this run was approved, so its work cannot be delivered as approved.", branch), Next: "Ask the Marshal to redo the work on top of them.", Cause: errors.New("approved delivery base changed; review and approve again")}
	}
	if err = s.validateDelivery(ctx, run); err != nil {
		return err
	}
	userApproval := ""
	if ownerDelivery {
		pending, err := s.beginOwnerDelivery(ctx, runID, run, rev, branch, old, head)
		if err != nil {
			return err
		}
		defer s.deliveryQueue().CompareAndDelete(runID, pending)
		if observe != nil {
			observe(run)
		}
		userApproval, err = s.waitOwnerDelivery(ctx, pending, rev)
		if err != nil {
			return err
		}
		if after, readErr := gitMarshal(ctx, dir, "rev-parse", "HEAD"); readErr != nil || after != head {
			return errors.New("the integration branch moved while delivery was waiting")
		}
		if tip, readErr := gitMarshal(ctx, s.Repository, "rev-parse", target); readErr != nil || tip != old {
			return errors.New("the target branch moved while delivery was waiting")
		}
		if err = s.checkGoverningIntegrity(ctx, runID, run); err != nil {
			return err
		}
		if receipt != nil {
			receipt.Actor = userApproval
			receipt.Digest = receipt.ComputeDigest()
		}
	}
	if receipt != nil && s.requiredChecksOnlyClose != nil {
		if err = s.requiredChecksOnlyClose(ctx, runID, run, head, *receipt); err != nil {
			return closeVerificationStage(fmt.Errorf("integrated result is not verified: %w", err))
		}
	}
	env, state, err := s.gateInputs(ctx, runID, "close", run, constitution.DomainProjectMutation)
	if err != nil {
		return err
	}
	checkpoint := "refs/" + statepath.RefName + "/" + runID + "/pre-close"
	if run.ArtifactRevision > 0 {
		checkpoint = fmt.Sprintf("refs/"+statepath.RefName+"/%s/r%d/pre-close", runID, run.ArtifactRevision)
	}
	next := run
	next.State = marshal.Closed
	op := &marshal.LifecycleOperation{Kind: "close", Before: old, After: head, Target: target, Next: &next, Event: events.Event{Type: events.EventTypeMarshalRunClosed, Data: map[string]any{"target": branch, "commit": head, "checkpoint": checkpoint, "previous_commit": old}}}
	if ownerDelivery {
		op.Event.Data["owner_delivery"] = true
	}
	// This close verified head above; the delivery carries that fact.
	if next.FinalCheckCommit = deliveredFinalCheck(run, checksOnly, head); next.FinalCheckCommit != "" {
		op.Event.Data["final_check"] = "passed"
	}
	if manual && (run.ManualVerificationCommit != head || override != nil) {
		next.DeliveryKind = "manual_unverified"
		op.Event.Data["delivery_kind"] = next.DeliveryKind
	}
	if override != nil {
		// A pass from before the check was run again no longer counts.
		next.Pause, next.DeliveredOverCheck, next.ManualVerificationCommit = nil, override, ""
		op.Event.Data["final_check"] = "not finished"
		if override.Refused {
			op.Event.Data["final_check"] = "not accepted"
		}
		op.Event.Data["final_check_reason"] = boundedRedacted(override.Reason, runNoticeDetailLimit)
		if override.Commit != "" {
			op.Event.Data["final_check_commit"] = override.Commit
		}
	}
	if receipt != nil {
		// The close, its checkpoint, event and next state all name the exact
		// receipt it was authorized on.
		next.ChecksOnly = receipt
		next.DeliveryKind = verification.DeliveredChecksOnly
		op.DeliveryKind, op.ReceiptID, op.ReceiptDigest = verification.DeliveredChecksOnly, receipt.ID, receipt.Digest
		op.Event.Data["delivery_kind"] = verification.DeliveredChecksOnly
		op.Event.Data["checks_only_receipt_id"] = receipt.ID
		op.Event.Data["checks_only_receipt_digest"] = receipt.Digest
		op.Event.Data["omitted_roles"] = strings.Join(receipt.OmittedRoles, ",")
	}
	rev, err = s.beginOperation(ctx, runID, run, rev, op)
	if err != nil {
		return err
	}
	if err = s.atLifecycleBoundary("close", "intent"); err != nil {
		return err
	}
	effectCompleted := false
	defer func() {
		if !effectCompleted {
			// A known stop is the escalation's reason, so the Board's activity
			// says what is in the way instead of a generic refusal.
			reason := ""
			var stop *DeliveryStopError
			if errors.As(retErr, &stop) {
				reason = stop.Reason
			}
			if abandonErr := s.abandonOperationBecause(ctx, runID, op, reason); abandonErr != nil {
				retErr = errors.Join(retErr, abandonErr)
			}
		}
	}()

	if _, err = gitMarshal(ctx, s.Repository, "update-ref", checkpoint, old); err != nil {
		return err
	}
	if err = s.atLifecycleBoundary("close", "checkpoint"); err != nil {
		effectCompleted = true
		return err
	}
	env.Reversibility = constitution.ReversibleInternal
	env.CheckpointID = checkpoint + "@" + old
	if !ownerDelivery && (manual || !run.ValidCloseAuthorization()) {
		if s.ApprovalActor == nil {
			return errors.New("user approval source is unavailable")
		}
		userApproval, err = s.ApprovalActor(ctx, runID, "close")
		if err != nil {
			return err
		}
	}
	gateRun := run
	if userApproval != "" {
		gateRun.Settings.AcceptanceMode = marshal.AcceptUser
	}
	if manual {
		state.EvidencePresent = run.ManualVerificationCommit != ""
		state.EvidenceFresh = run.ManualVerificationCommit == head
	}
	gate := constitution.EvaluateMarshalClose(constitution.Default(), env, state, gateRun, userApproval)
	if err := s.recordConstitutionalVerdict(ctx, env, gate); err != nil {
		return err
	}
	if !gate.Outcome.Permits() {
		return fmt.Errorf("close gate: %s", gate.Reason)
	}
	if err = s.validateDelivery(ctx, run); err != nil {
		return err
	}
	// Recovery may finish a close only after this exact intent passed the gate.
	op.Authorized = true
	pending := run
	pending.Operation = op
	if err = s.save(ctx, runID, pending, rev); err != nil {
		return err
	}
	rev++
	if err = s.atLifecycleBoundary("close", "authorized"); err != nil {
		effectCompleted = true
		return err
	}
	releaseSettlement := func() {}
	defer func() { releaseSettlement() }()
	published := func() {
		effectCompleted = true
		if manual {
			ctx, releaseSettlement = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		}
	}
	effect := func() error {
		if _, err = gitMarshal(ctx, s.Repository, "merge-base", "--is-ancestor", old, head); err != nil {
			return errors.New("target cannot fast-forward")
		}
		// A checkout of the target moves with it only when Git can do so
		// without touching uncommitted work; otherwise the stop says what is
		// in the way and nothing changes.
		checkedOut, err := s.deliveryCheckout(ctx, branch, target, old, standalone)
		if err != nil {
			return err
		}
		if err = s.ensureChecksOnlyCloseFence(ctx, runID, op); err != nil {
			return err
		}
		if err = s.atLifecycleBoundary("close", "fence"); err != nil {
			effectCompleted = true
			return err
		}
		if checkedOut != "" {
			// Git's fast-forward merge updates the branch, index and files
			// together and refuses divergence and worktree conflicts; hooks
			// stay disabled by gitMarshal.
			if _, err = gitMarshal(ctx, checkedOut, "merge", "--ff-only", "--no-edit", "--no-overwrite-ignore", head); err != nil {
				return &DeliveryStopError{Reason: fmt.Sprintf("Git could not move your checkout of %s forward.", branch), Next: "Press Enter to try again.", Cause: fmt.Errorf("target fast-forward failed: %w", err)}
			}
			if manual {
				published()
			}
			if after, err := gitMarshal(ctx, checkedOut, "rev-parse", "HEAD"); err != nil || after != head {
				return errors.New("the target branch moved during close")
			}
		} else {
			// An unchecked target moves with compare-and-swap so a concurrent
			// advance since the checkpoint cannot be overwritten.
			if _, err = gitMarshal(ctx, s.Repository, "update-ref", target, head, old); err != nil {
				return fmt.Errorf("the target branch moved since the checkpoint was taken: %w", err)
			}
			if manual {
				published()
			}
		}
		return nil
	}
	if s.requiredContextCloseEffect != nil && !standaloneManualRun(run) && (!manual || run.ManualVerificationCommit == head) {
		err = s.requiredContextCloseEffect(ctx, runID, run, op, effect)
	} else {
		err = effect()
	}
	if err != nil {
		return err
	}
	effectCompleted = true
	// The delivered commit is now the target branch's head. A binding that
	// could not be recorded is named in the close's own record.
	if bindErr := s.recordArchitectureCommit(ctx, s.Repository, head, "delivered", ""); bindErr != nil {
		op.Event.Data["architecture_binding_error"] = bindErr.Error()
	}
	if err = s.afterOperationEffect(op); err != nil {
		return err
	}
	if err = s.completeOperation(ctx, runID, rev, op); err != nil {
		return err
	}
	if ownerDelivery && observe != nil {
		observe(next)
	}
	// The run's own merged worktrees and branches are done with; a failure
	// keeps them and never undoes the close.
	_ = s.cleanupDeliveredRun(ctx, runID, next, target)
	if s.runtime != nil {
		_, _ = s.runtime.CloseRunApprovals(ctx, runID, next, "marshal run closed", s.clock())
	}
	return nil
}

// errAmendClosedRun refuses a change to a run that already closed. Its work
// is merged and delivered, and a closed run never moves again: a major
// amendment would put its merged tasks back in the queue and redo delivered
// work. More work is a new goal.
var errAmendClosedRun = errors.New("this run is finished and its work is delivered; start a new goal for more changes")

func (s *MarshalService) Amend(ctx context.Context, runID, reason string) (marshal.Run, error) {
	d, _, err := s.ProposeAmend(ctx, runID, reason)
	if err != nil {
		return marshal.Run{}, err
	}
	return s.ApplyAmendDraft(ctx, runID, reason, d)
}

// ProposeAmend computes and validates an amendment without changing the run.
// The UI can show a major proposal and discard it when the user denies it.
func (s *MarshalService) ProposeAmend(ctx context.Context, runID, reason string) (MarshalDraft, bool, error) {
	run, _, err := s.load(ctx, runID)
	if err != nil {
		return MarshalDraft{}, false, err
	}
	if err := run.ValidateReviewPolicy(); err != nil {
		return MarshalDraft{}, false, err
	}
	if run.State == marshal.Closed {
		return MarshalDraft{}, false, errAmendClosedRun
	}
	if s.Model == nil || strings.TrimSpace(reason) == "" {
		return MarshalDraft{}, false, errors.New("missing amendment input")
	}
	if run.Pause != nil && run.Pause.Code == marshal.CodePlanCheckFix {
		d, err := s.proposePlanCheckFix(ctx, runID, run, run.Pause.Reason+" "+reason)
		return d, true, err
	}
	draftRun := run
	draftRun.Tasks = run.PlanReviewTasks()
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return MarshalDraft{}, false, err
	}
	seen := make(map[planCheckRun]string)
	prompt := reason
	var d MarshalDraft
	for turn := 0; ; turn++ {
		d, err = s.Model.Amend(ctx, draftRun, prompt)
		if err != nil {
			return MarshalDraft{}, false, maskProviderError(err)
		}
		if err = validateDraft(d); err != nil {
			return MarshalDraft{}, false, err
		}
		if err = instructionsPresent(run, d.Tasks); err != nil {
			return MarshalDraft{}, false, err
		}
		if err = validateAmendModes(run, p, d); err != nil {
			return MarshalDraft{}, false, err
		}
		if err = validateAmendRoutes(run, p, d); err != nil {
			return MarshalDraft{}, false, err
		}
		d.planChecks = seen
		if err = s.preflightDraft(ctx, runID, run.BaseCommit, d); err == nil {
			break
		}
		if turn != 0 || ctx.Err() != nil || errors.Is(err, errCheckStoppedByOwner) {
			return MarshalDraft{}, false, err
		}
		prompt += "\nCorrect the proposed checks using these base-run diagnostics: " + err.Error()
	}
	_, err = p.AmendScoped(p.Version, reason, d.Plan)
	policyChanged := d.ReviewPolicy != nil && d.ReviewPolicy.Effective() != run.EffectiveReviewPolicy()
	if d.ReviewPolicy != nil {
		if policyErr := d.ReviewPolicy.Validate(); policyErr != nil {
			return MarshalDraft{}, false, policyErr
		}
	}
	return d, err != nil || policyChanged || CanEditPausedPlan(run) || changesMergedWork(run, d.Tasks), nil
}

func (s *MarshalService) ApplyAmendDraft(ctx context.Context, runID, reason string, d MarshalDraft) (marshal.Run, error) {
	return s.ApplyAmendDraftBound(ctx, runID, reason, d, 0)
}

// ApplyAmendDraftBound optionally binds the run revision as well as the plan
// version, so host proposals cannot overwrite changes made during model work.
func (s *MarshalService) ApplyAmendDraftBound(ctx context.Context, runID, reason string, d MarshalDraft, expectedPlanVersion int64, expectedRevision ...int64) (marshal.Run, error) {
	return s.applyAmendDraftBound(ctx, runID, reason, d, expectedPlanVersion, false, expectedRevision...)
}

func (s *MarshalService) applyAmendDraftBound(ctx context.Context, runID, reason string, d MarshalDraft, expectedPlanVersion int64, manualSave bool, expectedRevision ...int64) (marshal.Run, error) {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return run, err
	}
	if len(expectedRevision) > 1 {
		return run, model.ErrInvalid
	}
	if len(expectedRevision) == 1 && rev != expectedRevision[0] {
		return run, model.ErrConflict
	}
	if err := run.ValidateReviewPolicy(); err != nil {
		return run, err
	}
	checkFix := run.Pause != nil && run.Pause.Code == marshal.CodePlanCheckFix
	if !checkFix && d.ReviewPolicy != nil {
		if err := d.ReviewPolicy.Validate(); err != nil {
			return run, err
		}
	}
	if err = unfinishedMarshalOperation(run); err != nil {
		return run, err
	}
	if run.State == marshal.Closed {
		return run, errAmendClosedRun
	}
	if expectedPlanVersion != 0 && run.PlanVersion != expectedPlanVersion {
		return run, errors.New("amendment proposal is stale")
	}
	if strings.TrimSpace(reason) == "" {
		return run, errors.New("missing amendment input")
	}
	if !checkFix {
		if err = validateDraft(d); err != nil {
			return run, err
		}
		if err = instructionsPresent(run, d.Tasks); err != nil {
			return run, err
		}
	}
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return run, err
	}
	if checkFix {
		return s.applyPlanCheckFix(ctx, runID, run, rev, p, d)
	}
	// An amendment never ends the owner's choice of worker: the amended
	// tasks come from the model, which does not know of a reassignment.
	// Both amendment paths below (a new plan revision and a scoped
	// amendment) then compare and store tasks that carry it.
	keepOwnerWorkers(run.Tasks, d.Tasks)
	if err = validateAmendModes(run, p, d); err != nil {
		return run, err
	}
	if err = validateAmendRoutes(run, p, d); err != nil {
		return run, err
	}
	beforeDraftDigest := runDesignDraftDigest(run)
	amended, err := p.AmendScoped(p.Version, reason, d.Plan)
	policyChanged := d.ReviewPolicy != nil && d.ReviewPolicy.Effective() != run.EffectiveReviewPolicy()
	requirementsChanged := d.Pack != nil && packDigest(d.Pack) != packDigest(run.Pack)
	checksChanged := amendmentChangesChecks(run.Tasks, d.Tasks)
	headChanged := false
	if currentHead, headErr := gitMarshal(ctx, s.Repository, "rev-parse", "HEAD"); headErr == nil && run.BaseCommit != "" && strings.TrimSpace(currentHead) != run.BaseCommit {
		headChanged = true
	}
	ownerEdit := ownerTaskEditEvent(ctx, run)
	changesMerged := !manualSave && ownerEdit == nil && changesMergedWork(run, d.Tasks)
	if changesMerged {
		if err := s.planChangeBlocked(runID, run); err != nil {
			return run, err
		}
	}
	pausedAmendment := CanEditPausedPlan(run) && !manualSave || changesMerged
	if !pausedAmendment {
		if err := s.preflightDraft(ctx, runID, run.BaseCommit, d); err != nil {
			return run, err
		}
	}
	major := err != nil || policyChanged || pausedAmendment
	if policyChanged {
		run.Settings.ReviewPolicy = d.ReviewPolicy.Effective()
		run.ReviewPolicy = marshal.NewReviewPolicySnapshot(run.Settings.ReviewPolicy, d.Plan.Graph.Digest, "", time.Time{})
	}
	if d.Pack != nil {
		run.Pack = d.Pack
	}
	// Any amendment invalidates a checks-only receipt; a close takes a fresh one.
	run.ChecksOnly = nil
	run.ManualVerificationCommit = ""
	setFinalChecks(&run, false, nil)
	if major || policyChanged || requirementsChanged || checksChanged || headChanged {
		run.DesignReview = nil
		if run.CloseAuthorization != nil {
			run.CloseAuthorization.Voided = true
		}
	}
	if pausedAmendment {
		next, reviseErr := p.Revise(p.Version, reason, s.clock())
		if reviseErr != nil {
			return run, reviseErr
		}
		next.Tasks, next.Graph, next.Checks = d.Plan.Tasks, d.Plan.Graph, d.Plan.Checks
		if run.Process05Bound {
			next = withAmendedRoutes(next, d.Plan)
			next.Budget = amendedPlanBudget(p.Budget, d.Plan.Budget, len(d.Plan.Tasks))
		}
		next.State, next.ApprovedScope, next.ApprovalScopeDigest = plan.StateReady, nil, ""
		d.Plan = next
		if d.Pack == nil {
			d.Pack = run.Pack
		}
		return s.savePausedPlanDraft(ctx, runID, run, rev, d)
	}
	if major {
		amended, err = p.Revise(p.Version, reason, s.clock())
		if err != nil {
			return run, err
		}
		amended.Tasks = d.Plan.Tasks
		amended.Graph = d.Plan.Graph
		amended.Checks = d.Plan.Checks
		if run.Process05Bound {
			amended = withAmendedRoutes(amended, d.Plan)
		}
		amended.Budget = amendedPlanBudget(p.Budget, d.Plan.Budget, len(d.Plan.Tasks))
		amended.State = plan.StateReady
		amended.ApprovedScope = nil
		amended.ApprovalScopeDigest = ""
		// Delivered work the amendment does not change stays delivered:
		// re-queueing it would redo merged or accepted tasks. The run keeps its
		// integration branch, which already holds that merged work. Only when
		// the amendment changes or removes a merged task does the integration
		// start over on a new artifact revision. Unchanged terminal tasks remain final.
		keep, merged := keepsMergedWork(run.Tasks, d.Tasks)
		if !keep || !merged && !manualSave {
			run.ArtifactRevision = amended.Version
		}
		run.Pause = nil
		previous := run.Tasks
		run.Tasks = d.Tasks
		for i := range run.Tasks {
			old := taskIndex(marshal.Run{Tasks: previous}, run.Tasks[i].PlanTaskID)
			same := old >= 0 && marshalTaskDefinitionUnchanged(previous[old], run.Tasks[i])
			if same && manualSave {
				same = sameManualTask(previous[old], run.Tasks[i])
			}
			if same && (keep && (marshalTaskFinished(previous[old].State) || manualSave) || previous[old].State == marshal.Merged || previous[old].State == marshal.Cancelled) {
				run.Tasks[i] = previous[old]
				continue
			}
			if ownerEdit != nil && old >= 0 && previous[old].State != marshal.Merged && previous[old].State != marshal.Cancelled {
				// The owner changed this task's contract: its progress, branch
				// and hand-in stay; only the contract is new.
				kept := run.Tasks[i]
				if err := marshal.ResetTaskForAmendment(&kept, previous[old]); err != nil {
					return run, err
				}
				if err := marshal.RestoreAmendedTaskState(&kept, previous[old]); err != nil {
					return run, err
				}
				kept.Branch, kept.BaseCommit, kept.ResultCommit = previous[old].Branch, previous[old].BaseCommit, previous[old].ResultCommit
				kept.CarryBuildGate(previous[old])
				kept.KeptWork, kept.RebuildSeed = previous[old].KeptWork, previous[old].RebuildSeed
				kept.OwnerWork = previous[old].OwnerWork
				kept.OwnerRebuildPending = previous[old].OwnerRebuildPending
				kept.FailedAttemptCommit, kept.ReturnsByAgent = previous[old].FailedAttemptCommit, previous[old].ReturnsByAgent
				kept.EvidenceAttemptBase, kept.OwnerReworkRequirements = previous[old].EvidenceAttemptBase, previous[old].OwnerReworkRequirements
				run.Tasks[i] = kept
				continue
			}
			run.Tasks[i].EvidenceAttemptBase, err = s.Store.MarshalLastAttempt(ctx, runID, run.Tasks[i].PlanTaskID)
			if err != nil {
				return run, err
			}
			run.Tasks[i].ReturnsByAgent = nil
			run.Tasks[i].Branch = marshalTaskBranch(runID, run.Tasks[i].PlanTaskID, amended.Version)
			var prior []marshal.Task
			if old >= 0 {
				prior = append(prior, previous[old])
			}
			if err := marshal.ResetTaskForAmendment(&run.Tasks[i], prior...); err != nil {
				return run, err
			}
			run.Tasks[i].BaseCommit = run.BaseCommit
			run.Tasks[i].ResultCommit = ""
			run.Tasks[i].FailedAttemptCommit = ""
			if old >= 0 && previous[old].State != marshal.Merged && previous[old].State != marshal.Cancelled {
				run.Tasks[i].OwnerWork = previous[old].OwnerWork
			}
		}
		run.State = marshal.Drafting
		if run.CloseAuthorization != nil {
			run.CloseAuthorization.Voided = true
		}
	}
	if !major {
		for _, task := range d.Tasks {
			if !marshalIdentifier(task.PlanTaskID) {
				return run, errors.New("invalid task ID")
			}
			parent := taskIndex(run, task.PlanTaskID)
			if parent < 0 {
				parent = taskIndex(run, d.Plan.ParentTaskIDs[task.PlanTaskID])
				if parent < 0 || run.Tasks[parent].State != marshal.Queued {
					return run, errors.New("a scoped split requires a queued parent")
				}
			}
			for _, check := range task.Checks {
				approved := false
				for _, old := range run.Tasks[parent].Checks {
					if check.Command != old.Command {
						continue
					}
					approved = true
					for _, criterion := range check.Criteria {
						if !containsMarshal(old.Criteria, criterion) {
							approved = false
						}
					}
					if approved {
						break
					}
				}
				if !approved {
					return run, errors.New("a scoped amendment cannot expand a check's criterion mapping")
				}
			}
		}
	}
	run.PlanVersion = amended.Version
	if !major {
		previous := run.Tasks
		run.Tasks = d.Tasks
		for i := range run.Tasks {
			if manualSave {
				old := taskIndex(marshal.Run{Tasks: previous}, run.Tasks[i].PlanTaskID)
				if old >= 0 && sameManualTask(previous[old], run.Tasks[i]) {
					run.Tasks[i] = previous[old]
					continue
				}
			}
			if err := marshal.ResetTaskForAmendment(&run.Tasks[i]); err != nil {
				return run, err
			}
			run.Tasks[i].Branch = marshalTaskBranch(runID, run.Tasks[i].PlanTaskID, 0)
			if run.ArtifactRevision > 0 {
				run.Tasks[i].Branch = marshalTaskBranch(runID, run.Tasks[i].PlanTaskID, run.ArtifactRevision)
			}
			run.Tasks[i].BaseCommit = run.BaseCommit
			run.Tasks[i].ResultCommit = ""
			run.Tasks[i].FailedAttemptCommit = ""
			run.Tasks[i].ReturnsByAgent = nil
			for _, old := range previous {
				if old.PlanTaskID == run.Tasks[i].PlanTaskID {
					if err := marshal.RestoreAmendedTaskState(&run.Tasks[i], old); err != nil {
						return run, err
					}
					run.Tasks[i].Branch = old.Branch
					run.Tasks[i].BaseCommit = old.BaseCommit
					run.Tasks[i].ResultCommit = old.ResultCommit
					run.Tasks[i].CarryBuildGate(old)
					run.Tasks[i].FailedAttemptCommit = old.FailedAttemptCommit
					run.Tasks[i].RebuildSeed = old.RebuildSeed
					run.Tasks[i].OwnerWork = old.OwnerWork
					run.Tasks[i].OwnerRebuildPending = old.OwnerRebuildPending
					run.Tasks[i].ReturnsByAgent = old.ReturnsByAgent
					run.Tasks[i].EvidenceAttemptBase = old.EvidenceAttemptBase
					break
				}
			}
		}
		run.ApprovalScopeDigest = marshalApprovalDigest(amended.ApprovalScopeDigest, run)
		if run.CloseAuthorization != nil && run.CloseAuthorization.ApprovalScopeDigest != run.ApprovalScopeDigest {
			run.CloseAuthorization.Voided = true
		}
	}
	if runDesignDraftDigest(run) != beforeDraftDigest {
		run.DesignReview = nil
	}
	if ownerEdit != nil {
		return run, s.Store.SaveMarshalPlanState(ctx, s.ProjectID, runID, amended, p.Version, run, rev, ownerEdit)
	}
	event, err := s.decisionEvent(runID, "", events.EventTypeMarshalPlanAmended, map[string]any{"major": major})
	if err != nil {
		return run, err
	}
	return run, s.Store.SaveMarshalPlanState(ctx, s.ProjectID, runID, amended, p.Version, run, rev, &event)
}

// amendedPlanBudget keeps the approved budget contract across a major
// amendment. Model-authored amendment drafts carry no budget, and a plan
// without MaxTasks is refused by the Process 05 entry gate. The task bound
// grows to cover tasks the amendment adds; the owner re-approves the plan.
func amendedPlanBudget(current, proposed plan.Budget, tasks int) plan.Budget {
	if proposed.MaxTasks > 0 {
		return proposed
	}
	budget := current
	if budget.MaxTasks > 0 && budget.MaxTasks < tasks {
		budget.MaxTasks = tasks
	}
	return budget
}

// keepsMergedWork reports whether every merged task survives the amendment
// unchanged, so the integration branch holds only work the amended plan keeps,
// and whether there is any merged work to keep.
func keepsMergedWork(previous, next []marshal.Task) (keep, merged bool) {
	for _, old := range previous {
		if old.State != marshal.Merged {
			continue
		}
		merged = true
		i := taskIndex(marshal.Run{Tasks: next}, old.PlanTaskID)
		if i < 0 || !marshalTaskDefinitionUnchanged(old, next[i]) {
			return false, true
		}
	}
	return true, merged
}

func marshalTaskFinished(state marshal.TaskState) bool {
	return state == marshal.Merged || state == marshal.Accepted
}

// marshalTaskDefinitionUnchanged reports whether an amended task asks for the
// same work as before: same type, scope, criteria, checks and instructions.
func marshalTaskDefinitionUnchanged(old, next marshal.Task) bool {
	return marshal.TaskDefinitionUnchanged(old, next)
}

// validateAmendRoutes checks that a Process 05 amendment has a route for
// every task, using newly supplied routes and retained routes.
func validateAmendRoutes(run marshal.Run, current plan.ExecutionPlan, next MarshalDraft) error {
	if !run.Process05Bound {
		return nil
	}
	for _, task := range next.Plan.Tasks {
		route, supplied := next.Plan.Routes[task.ID]
		if !supplied {
			route = current.Routes[task.ID]
		}
		if strings.TrimSpace(route.Provider) == "" || route.Governance == constitution.GovernanceUnavailable {
			return fmt.Errorf("amended task %q needs a governed route before the plan can be approved", task.ID)
		}
	}
	return nil
}

func withAmendedRoutes(revised, proposed plan.ExecutionPlan) plan.ExecutionPlan {
	routes := make(map[string]plan.Route, len(revised.Tasks))
	for _, task := range revised.Tasks {
		if route, ok := proposed.Routes[task.ID]; ok {
			routes[task.ID] = route
		} else if route, ok := revised.Routes[task.ID]; ok {
			routes[task.ID] = route
		}
	}
	revised.Routes = routes
	if proposed.Assignments.Assignments != nil {
		revised.Assignments = proposed.Assignments
	}
	if proposed.Verification.Obligations != nil {
		revised.Verification = proposed.Verification
	}
	return revised
}

// A replacement worker or split child must keep the approved execution mode.
func validateAmendModes(run marshal.Run, current plan.ExecutionPlan, next MarshalDraft) error {
	modes := map[string]marshal.WorkerMode{}
	for _, task := range run.Tasks {
		modes[task.PlanTaskID] = task.Mode
	}
	for _, task := range run.Tasks {
		if parent := current.ParentTaskIDs[task.PlanTaskID]; parent != "" {
			if mode, ok := modes[parent]; ok && mode != task.Mode {
				return errors.New("approved children have inconsistent execution modes")
			}
			modes[parent] = task.Mode
		}
	}
	for _, task := range next.Tasks {
		id := task.PlanTaskID
		if _, ok := modes[id]; !ok {
			id = next.Plan.ParentTaskIDs[id]
		}
		if mode, ok := modes[id]; ok && mode != task.Mode {
			return errors.New("amendment changes an approved execution mode; create a new plan")
		}
	}
	return nil
}

func (s *MarshalService) Escalate(ctx context.Context, runID, taskID, code, reason string) error {
	return s.escalateWithDetail(ctx, runID, taskID, code, reason, "")
}

// hasEscalatedTask reports whether any task of run waits on an escalation.
func hasEscalatedTask(run marshal.Run) bool {
	for _, t := range run.Tasks {
		if t.State == marshal.Escalated {
			return true
		}
	}
	return false
}

// escalateWithDetail is Escalate with the technical cause the pause keeps
// for the log and the paused card's raw error.
func (s *MarshalService) escalateWithDetail(ctx context.Context, runID, taskID, code, reason, detail string) error {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	if err = unfinishedMarshalOperation(run); err != nil {
		return err
	}
	if reason == "" {
		return errors.New("escalation reason required")
	}
	if taskID != "" {
		i := taskIndex(run, taskID)
		if i < 0 {
			return model.ErrNotFound
		}
		if err := marshal.SetTaskState(&run.Tasks[i], marshal.Escalated); err != nil {
			return err
		}
		run.Tasks[i].EscalationReason = reason
		run.Tasks[i].EscalationCode = escalationCode(code, reason)
	}
	resolution := "resolve the escalation or amend the plan"
	if code == marshal.CodeRunStalled && !hasEscalatedTask(run) {
		resolution = "Press Enter to try again, or amend the plan."
	}
	pause := marshal.Pause{Reason: reason, Resolutions: []string{resolution}, Detail: detail, Code: code, Action: marshal.PauseResume}
	if i := taskIndex(run, taskID); isExtremeBuild && i >= 0 && !isPermanentEscalation(run.Tasks[i]) {
		pause = safetyPause(marshal.CodeEscalated, taskID, firstNonEmpty(detail, reason), marshal.Reviewing)
		pause.Action = marshal.PauseRetryTask
	}
	pauseMarshal(&run, pause)
	if err = s.save(ctx, runID, run, rev); err != nil {
		return err
	}
	data := map[string]any{"reason": reason}
	if detail != "" {
		data["detail"] = detail
	}
	return s.record(ctx, runID, taskID, events.EventTypeMarshalEscalated, data)
}

func amendmentChangesChecks(previous, next []marshal.Task) bool {
	if len(previous) != len(next) {
		return true
	}
	for _, nt := range next {
		idx := taskIndex(marshal.Run{Tasks: previous}, nt.PlanTaskID)
		if idx < 0 {
			return true
		}
		ot := previous[idx]
		if len(ot.Checks) != len(nt.Checks) {
			return true
		}
		for i := range ot.Checks {
			if ot.Checks[i].Command != nt.Checks[i].Command || !slices.Equal(ot.Checks[i].Criteria, nt.Checks[i].Criteria) {
				return true
			}
		}
	}
	return false
}

// Resume takes a paused or interrupted run on again. A resume that does not
// go through keeps the run's pause and records a run notice naming why, so
// the Marshal hears of it even when its chat is closed.
func (s *MarshalService) Resume(ctx context.Context, runID string) (marshal.Run, error) {
	run, err := s.resume(ctx, runID)
	if err != nil {
		s.noteResumeFailure(ctx, runID, err)
	}
	return run, err
}

func (s *MarshalService) resume(ctx context.Context, runID string) (marshal.Run, error) {
	if !isExtremeBuild {
		if id := s.ActiveExecution(runID); id != "" {
			run, err := s.Snapshot(ctx, runID)
			if err == nil {
				run.ExecutionID = id
			}
			return run, err
		}
	}
	w := s.runWriter(runID)
	w.mu.Lock()
	defer w.mu.Unlock()
	if id := w.activeID(); id != "" {
		run, rev, err := s.load(ctx, runID)
		if err == nil && isExtremeBuild && run.Pause.SafetyDecision() && run.Pause.Code == marshal.CodeWallTime && run.CommandFence == "" {
			if err := s.requireSafetyOwner(ctx); err != nil {
				return run, err
			}
			continueSafetyRun(&run)
			err = s.save(ctx, runID, run, rev)
		}
		run.ExecutionID = id
		return run, err
	}
	if isExtremeBuild {
		run, _, err := s.load(ctx, runID)
		if err != nil {
			return run, err
		}
		if run.Pause.SafetyDecision() {
			if err := s.requireSafetyOwner(ctx); err != nil {
				return run, err
			}
		}
	}
	if err := s.autoRunLocked(ctx, runID); err != nil {
		return marshal.Run{}, err
	}
	// The person's resume may apply a result staged while the run was paused.
	ctx = withAuthorizedResume(ctx)
	if err := s.drainRunCommands(ctx, runID); err != nil {
		return marshal.Run{}, err
	}
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return run, err
	}
	if err := s.OwnerConversationIn(runID, run); err != nil {
		return run, err
	}
	if err := run.ValidateReviewPolicy(); err != nil {
		return run, err
	}
	if err := s.executionAdmission(ctx, runID, "", run); err != nil {
		return run, err
	}
	run, rev, err = s.recoverOperation(ctx, runID, run, rev)
	if err != nil {
		return run, err
	}
	run, rev, err = s.reconcileWorkerSlots(ctx, runID, run, rev, false)
	if err != nil {
		return run, err
	}
	run, rev, err = s.observeMarshalCompatibility(ctx, runID, run, rev)
	if err != nil {
		return run, err
	}

	if model, ok := s.Model.(interface{ SetMarshalConversationID(string) }); ok {
		decisions, err := s.Store.MarshalDecisions(ctx, runID)
		if err != nil {
			return run, err
		}
		for _, event := range decisions {
			if id, ok := event.Data["model_session_id"].(string); ok && id != "" {
				model.SetMarshalConversationID(id)
			}
		}
	}
	if waiting, err := s.checkPrivateProcess05Approval(ctx, run); err != nil || waiting {
		if err != nil {
			return run, err
		}
		return run, nil
	}
	// A retained checks-only receipt that no longer binds the current
	// approval, revisions or policy is dropped; a close takes a fresh one.
	if run.ChecksOnly != nil && run.State != marshal.Closed && !checksOnlyReceiptCurrent(run, *run.ChecksOnly) {
		run.ChecksOnly = nil
		if err = s.save(ctx, runID, run, rev); err != nil {
			return run, err
		}
		rev++
	}
	if run.Pause != nil && manualHandInRetryTask(run, run.Pause.TaskID) {
		_, retryErr := s.retryManualHandIn(ctx, runID, run, run.Pause.TaskID)
		after, _, loadErr := s.load(context.WithoutCancel(ctx), runID)
		return after, errors.Join(retryErr, loadErr)
	}
	recoverLostSession := run.State != marshal.AwaitingUser && run.Settings.EffectiveWorkMode() != marshal.WorkModeManual
	if run.State == marshal.AwaitingUser {
		if run.Pause != nil && run.Pause.Code == marshal.CodePlanCheckFix {
			return run, errors.New("approve the plan check fix and use the amended plan to continue")
		}
		if run.AmendmentPendingResume {
			return run, errors.New("use the approved amended plan to continue this run")
		}
		if run.Pause != nil && run.Pause.Code == marshal.CodeStaleBase {
			for i := range run.Tasks {
				if run.Tasks[i].StaleProcessExitUnverified || run.Tasks[i].State == marshal.Dispatched {
					_, baseErr := s.admitLaunchBase(ctx, runID, run, run.Tasks[i], launchBasePinFromOp(run.Operation, run.Tasks[i].PlanTaskID))
					if baseErr == nil {
						baseErr = newStaleBaseRefusal(marshal.EffectsUnknown, LaunchBaseRefusalError{
							TaskID:         run.Tasks[i].PlanTaskID,
							ApprovedRef:    run.TargetRef,
							ApprovedCommit: run.BaseCommit,
							Route:          "review and approve a plan on the current delivery base",
							Reason:         run.Pause.Reason,
							NextCommands:   staleBaseResolutions(nil),
						})
					}
					run, rev, err = s.reconcileStartedStaleLaunch(ctx, runID, run, rev, i, "", baseErr)
					return run, err
				}
			}
			if run.Pause.TaskID != "" {
				if idx := taskIndex(run, run.Pause.TaskID); idx >= 0 {
					if _, baseErr := s.admitLaunchBase(ctx, runID, run, run.Tasks[idx], launchBasePinFromOp(run.Operation, run.Pause.TaskID)); baseErr != nil {
						return run, baseErr
					}
				}
			}
			return run, newStaleBaseRefusal(marshal.EffectsNone, LaunchBaseRefusalError{
				TaskID:         run.Pause.TaskID,
				ApprovedRef:    run.TargetRef,
				ApprovedCommit: run.BaseCommit,
				Route:          "review and approve a plan on the current delivery base",
				Reason:         run.Pause.Reason,
				NextCommands:   run.Pause.Resolutions,
			})
		}
		if run.Pause != nil && run.Pause.ResumeState == "" && run.Pause.Code == marshal.CodeRunStalled && !hasEscalatedTask(run) {
			// A stall with no escalated task has nothing else to resolve:
			// the person's resume takes the run on again. A run that still
			// cannot progress stalls again within the same round bound.
			run.Pause.ResumeState = marshal.Reviewing
		}
		if run.Pause != nil && run.Pause.ResumeState == "" && (run.Pause.Code == marshal.CodeBudget || run.Pause.Code == marshal.CodeWallTime) {
			// A run saved by an older version while paused at a budget or
			// wall-time limit: those limits are gone, so the owner's resume
			// takes the run on from where it was approved.
			run.Pause.ResumeState = marshal.Approved
		}
		if run.FinalFixStopped() && run.FinalCheckRefused() && !ownerExceptionForHead(run, run.Pause.RefusedHead) {
			return run, marshalPauseError(run)
		}
		if run.Pause == nil || run.Pause.ResumeState == "" || run.Pause.SafetyDecision() && run.Pause.Action == marshal.PauseRetryTask {
			return run, marshalPauseError(run)
		}
		if run.Pause.Code == marshal.CodeExecutionPaused && s.process05ResumePaused != nil {
			// The person's resume of this stop is the resume of the part of
			// the run's execution they had paused.
			if err = s.process05ResumePaused(ctx, run); err != nil {
				return run, err
			}
		}
		if run.Pause.SafetyDecision() {
			if err := s.requireSafetyOwner(ctx); err != nil {
				return run, err
			}
			// A retry-limit stop can interrupt reconciliation itself. Resume
			// that path with the owner's credit, preserving lane numbering.
			recoverLostSession = run.Pause.Code == marshal.CodeRetriesUsed && run.Settings.EffectiveWorkMode() != marshal.WorkModeManual
			continueSafetyRun(&run)
		} else {
			run.State, run.Pause = run.Pause.ResumeState, nil
		}
		run.CommandFence = ""
		if err = s.save(ctx, runID, run, rev); err != nil {
			return run, err
		}
		rev++
		if run.State == marshal.AwaitingUser {
			return run, nil
		}
	}
	wm := worktree.New(s.Repository, s.Worktrees)
	for i := range run.Tasks {
		t := &run.Tasks[i]
		if marshal.TaskDropped(run, *t) {
			continue
		}
		if t.ResultCommit != "" && t.State != marshal.Merged && t.State != marshal.Dispatched && t.InterruptedRetry == 0 {
			_, err = wm.Resume(ctx, model.WorktreeRequest{TaskID: taskArtifactID(runID, *t), Branch: t.Branch, BaseCommit: t.ResultCommit})
			if err != nil {
				return run, err
			}
		}
		// A parallel worker this process launched and is still collecting
		// was not interrupted: resuming the run must not return it unless its
		// approved base became stale, in which case capacity stays held until
		// verified exit.
		if t.State == marshal.Dispatched || t.StaleProcessExitUnverified {
			if _, baseErr := s.admitLaunchBase(ctx, runID, run, *t, nil); baseErr != nil || t.StaleProcessExitUnverified {
				if baseErr == nil {
					baseErr = newStaleBaseRefusal(marshal.EffectsUnknown, LaunchBaseRefusalError{
						TaskID:         t.PlanTaskID,
						ApprovedRef:    run.TargetRef,
						ApprovedCommit: run.BaseCommit,
						Route:          "review and approve a plan on the current delivery base",
						Reason:         "stale_base: started process requires verified exit and quarantine",
						NextCommands:   []string{"/marshal amend", "/marshal use-plan"},
					})
				}
				run, rev, err = s.reconcileStartedStaleLaunch(ctx, runID, run, rev, i, "", baseErr)
				return run, err
			}
		}
		if t.State == marshal.Dispatched && !s.dispatchLive(runID, t.PlanTaskID) {
			if s.requeueGovernedApprovalTask(ctx, run, *t) {
				if err := marshal.SetTaskState(&run.Tasks[i], marshal.Queued); err != nil {
					return run, err
				}
				if err = s.save(ctx, runID, run, rev); err != nil {
					return run, err
				}
				run, rev, err = s.load(ctx, runID)
				if err != nil {
					return run, err
				}
				continue
			}
			if j := run.SlotIndex(t.LaunchKey); j >= 0 && run.Slots[j].Active() {
				return run, errWorkerExitHeld
			}
			if how := s.stoppedAttemptOf(ctx, run, *t); how != attemptNotStopped {
				if err = s.restartStoppedTask(ctx, runID, run, rev, i, how); err != nil {
					return run, err
				}
				run, rev, err = s.load(ctx, runID)
				if err != nil {
					return run, err
				}
				if run.State == marshal.AwaitingUser {
					return run, marshalPauseError(run)
				}
				continue
			}
			if freed, err := s.freeStrandedManualBuild(ctx, runID, run, t.PlanTaskID); err != nil {
				return run, err
			} else if freed {
				if run, rev, err = s.load(ctx, runID); err != nil {
					return run, err
				}
				continue
			}
			if recoverLostSession {
				retried, retryErr := s.retryInterruptedTask(ctx, runID, run, rev, i, slotAttempt(*t), model.LostSession)
				if retryErr != nil {
					return run, retryErr
				}
				if !retried {
					if err := s.checkFreshRetry(ctx, runID, run, rev, i); err != nil {
						// Publish the saved pause, not the pre-recovery dispatch.
						after, _, loadErr := s.load(ctx, runID)
						if loadErr != nil {
							return run, errors.Join(err, loadErr)
						}
						return after, err
					}
					return run, model.ErrConflict
				}
				run, rev, err = s.load(ctx, runID)
				if err != nil {
					return run, err
				}
				continue
			}
			if infraRetryApplies(run, *t) {
				// Observe the failed attempt before preparing a base checkout.
				// Its branch may legitimately have advanced before hand-in.
				run.State = marshal.Reviewing
				if err = s.returnInfraFailure(ctx, runID, run, rev, i, workerInterruptedCause); err != nil {
					return run, err
				}
				run, rev, err = s.load(ctx, runID)
				if err != nil {
					return run, err
				}
				continue
			}
			_, err = wm.Prepare(ctx, model.WorktreeRequest{TaskID: taskArtifactID(runID, *t), Branch: t.Branch, BaseCommit: t.BaseCommit})
			if err != nil {
				pauseMarshal(&run, marshal.Pause{Reason: "interrupted worker worktree: " + err.Error(), Resolutions: []string{"inspect retained worktree and amend the plan"}, Code: marshal.CodeInterruptedWorktree, Action: marshal.PauseResume})
			} else if run.State != marshal.AwaitingUser {
				run.State = marshal.Reviewing
			}
			if _, err = s.finishMarshalReturn(ctx, runID, run, rev, i, marshal.Review{Reviewer: "marshal-runtime", Reasons: []string{"worker interrupted by restart"}}, nil); err != nil {
				return run, err
			}
			run, rev, err = s.load(ctx, runID)
			if err != nil {
				return run, err
			}
		}
	}
	return run, nil
}

func marshalTargetWorktree(ctx context.Context, repository, target string) (string, error) {
	output, err := gitMarshal(ctx, repository, "worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	path := ""
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "worktree ") {
			path = strings.TrimPrefix(line, "worktree ")
		}
		if line == "branch "+target {
			return path, nil
		}
	}
	return "", nil
}

var marshalCommitPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

var marshalMergeAttr = regexp.MustCompile(`(^|\s)merge=`)

// marshalSetsMergeDriverFrom reports whether branch changes a merge driver attribute relative to base.
func marshalSetsMergeDriverFrom(ctx context.Context, dir, base, branch string) (bool, error) {
	// -z: without it Git quotes a path with non-ASCII bytes, and a
	// .gitattributes in such a folder would not be recognised.
	names, err := gitMarshal(ctx, dir, "diff", "--no-ext-diff", "--no-textconv", "--name-only", "-z", base+"..."+branch)
	if err != nil {
		return false, err
	}
	for _, name := range strings.Split(names, "\x00") {
		if filepath.Base(name) != ".gitattributes" || strings.ContainsAny(name, "\r\n") {
			continue
		}
		content, err := gitMarshal(ctx, dir, "show", branch+":"+name)
		if err != nil {
			continue // deleted in the hand-in
		}
		for _, line := range strings.Split(content, "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") && marshalMergeAttr.MatchString(line) {
				return true, nil
			}
		}
	}
	return false, nil
}

func zeroMarshalCharge() marshal.Charge {
	return marshal.Charge{Tokens: marshal.Amount{Known: true}, Money: marshal.Amount{Known: true}}
}

func (s *MarshalService) requireIndependentVerifier(ctx context.Context, run marshal.Run) error {
	if s.VerifierProvider == nil || s.IndependentVerify == nil || s.ModelProvider == "" {
		return errors.New("independent verifier is unavailable")
	}
	provider, err := s.VerifierProvider(ctx, run)
	if err != nil {
		return err
	}
	// The wired selector starts the verifier in a fresh session, preferring a
	// provider that did none of the tasks.
	if provider == "" {
		return errors.New("independent verifier is unavailable")
	}
	return nil
}

// parkPausedTask puts a task whose execution run the person paused back to
// waiting: the pause is neither a failure nor rework, and the next dispatch
// after resume continues the same lane. It reports whether cause was such a
// pause.
func (s *MarshalService) parkPausedTask(ctx context.Context, runID string, dispatch MarshalDispatch, cause error) (bool, error) {
	if !errors.Is(cause, ErrProcess05Paused) {
		return false, nil
	}
	run, rev, err := s.load(context.WithoutCancel(ctx), runID)
	if err != nil {
		return true, err
	}
	i := taskIndex(run, dispatch.TaskID)
	if i < 0 || run.Tasks[i].State != marshal.Dispatched {
		return true, errors.Join(cause, model.ErrConflict)
	}
	if err := marshal.SetTaskState(&run.Tasks[i], marshal.Queued); err != nil {
		return true, err
	}
	if s.HeldTask != nil && s.HeldTask(runID, dispatch.TaskID) {
		// This session's pause holds the task: Execute waits for the hold.
		return true, s.save(context.WithoutCancel(ctx), runID, run, rev)
	}
	if s.process05RootRunning != nil && s.process05RootRunning(context.WithoutCancel(ctx), run) {
		// The person resumed the run before this task's stop was collected:
		// nothing ran, and the next dispatch continues its lane.
		return true, s.save(context.WithoutCancel(ctx), runID, run, rev)
	}
	// No pause hold of this session waits for the person's resume (a
	// restart drops it), so dispatching again would only find the same
	// paused run, round after round, until the run counted as stalled
	// (rv06: 239 silent dispatches in five seconds). The run waits for the
	// person instead, and says so; Enter resumes the paused part and
	// continues (Resume, CodeExecutionPaused).
	pause := executionPausedPause(dispatch.TaskID, cause)
	pauseMarshal(&run, pause)
	if err := s.save(context.WithoutCancel(ctx), runID, run, rev); err != nil {
		return true, err
	}
	return true, s.record(context.WithoutCancel(ctx), runID, dispatch.TaskID, events.EventTypeMarshalEscalated, map[string]any{
		"reason": pause.Reason, "summary": pause.Reason, "detail": pause.Detail, "code": pause.Code, "counted": false,
	})
}

// executionPausedPause is the run's stop when a task could not start because
// Stop left part of the run's execution waiting for Continue.
func executionPausedPause(taskID string, cause error) marshal.Pause {
	return marshal.Pause{Reason: "You stopped part of the run, so " + taskID + " could not start. Nothing ran.",
		Resolutions: []string{"Choose Ctrl+K Continue or use the Web Continue button."},
		Detail:      redactWorkerDiagnostic(cause.Error()), ResumeState: marshal.Reviewing, Code: marshal.CodeExecutionPaused, Action: marshal.PauseResume}
}
