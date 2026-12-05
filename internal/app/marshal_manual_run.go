package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/verification"
)

// A default-edition Manual draft can execute directly with native workers.
func standaloneManualRun(run marshal.Run) bool {
	return marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && !run.Process05Bound
}

// standaloneManualTurnKey marks the model turns of one stage of a standalone
// Manual run (review, cross-review, final check). Such a run was approved
// from the owner's own order with no project contract, so its read-only
// review turns judge the task against the order's acceptance criteria
// instead of waiting for an architecture nobody asked for. Only
// ManualRunStage sets it; it grants no worker authority.
type standaloneManualTurnKey struct{}

func withStandaloneManualTurn(ctx context.Context) context.Context {
	return context.WithValue(ctx, standaloneManualTurnKey{}, true)
}

func standaloneManualTurn(ctx context.Context) bool {
	on, _ := ctx.Value(standaloneManualTurnKey{}).(bool)
	return on && marshal.ManualSafeguardsOptional
}

// manualBuildKey carries the caller's hooks into a Manual build: started is
// called once the worker is dispatched, note with each step worth telling
// the owner (a provider check before the build).
type manualBuildKey struct{}

type manualBuildHooks struct {
	started func()
	note    func(string)
}

// WithManualBuildHooks lets the caller of a Manual build learn when its
// worker started (so a chat order can answer only then, with the real
// outcome of admission) and what the build did first. Either may be nil.
// Hooks already on ctx still run, before these.
func WithManualBuildHooks(ctx context.Context, started func(), note func(string)) context.Context {
	prev := manualBuildHooksOf(ctx)
	h := manualBuildHooks{started: started, note: note}
	if prev.started != nil && started != nil {
		h.started = func() { prev.started(); started() }
	} else if started == nil {
		h.started = prev.started
	}
	if prev.note != nil && note != nil {
		h.note = func(text string) { prev.note(text); note(text) }
	} else if note == nil {
		h.note = prev.note
	}
	return context.WithValue(ctx, manualBuildKey{}, h)
}

func manualBuildHooksOf(ctx context.Context) manualBuildHooks {
	h, _ := ctx.Value(manualBuildKey{}).(manualBuildHooks)
	return h
}

// manualWorkerCheck checks a worker provider's harness: the one model call
// y on Home makes. Tests replace it.
var manualWorkerCheck = func(ctx context.Context, r *Runtime, provider string) error {
	installed := installedCLIVersion(ctx, provider)
	if installed == "" {
		return fmt.Errorf("%s is not installed or does not answer --version", provider)
	}
	modelName := ""
	if profile, err := r.store.GetHarnessProfile(ctx, marshalHarnessName(provider)); err == nil && profile != nil && profile.InstalledVersion == installed {
		modelName = strings.TrimSpace(profile.DefaultModel) // a stale check keeps its model
	}
	_, err := r.VerifyMarshalWorker(ctx, provider, modelName)
	return err
}

// ensureManualWorkerChecked runs the worker provider's check before a
// default-edition Manual build when admission would refuse the build only
// for want of it. The owner's order is the consent for this one model call;
// a check that fails is returned as the refusal, with what fixes it.
func (s *MarshalService) ensureManualWorkerChecked(ctx context.Context, runID string, run marshal.Run, taskID string) error {
	if !marshal.ManualSafeguardsOptional || s.runtime == nil || s.GateState == nil {
		return nil
	}
	i := taskIndex(run, taskID)
	if i < 0 || run.Tasks[i].Worker == "" || run.Tasks[i].Mode == marshal.Governed {
		return nil
	}
	state, err := s.GateState(ctx, runID, taskID)
	if err != nil || state.HarnessGovernance != constitution.GovernanceUnverified && state.HarnessGovernance != constitution.GovernanceDegraded {
		return nil
	}
	provider := run.Tasks[i].Worker
	if provider == "claude-code" {
		provider = "claude"
	}
	hooks := manualBuildHooksOf(ctx)
	if hooks.note != nil {
		hooks.note("Checking " + provider + " before building " + taskID + " (one model call).")
	}
	if err := manualWorkerCheck(ctx, s.runtime, provider); err != nil {
		return &ProviderNotCheckedError{Provider: provider, Stale: state.HarnessGovernance == constitution.GovernanceDegraded, CheckFailed: err}
	}
	if hooks.note != nil {
		hooks.note(provider + " is checked; building " + taskID + ".")
	}
	return nil
}

type manualSkipChecksKey struct{}

func skipManualChecks(ctx context.Context, run marshal.Run) bool {
	skip, _ := ctx.Value(manualSkipChecksKey{}).(bool)
	return marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && skip
}

// MarshalChatOrderVia names, in a stage's record, that the Marshal chat ran
// it on the owner's chat order rather than the owner running it directly.
const MarshalChatOrderVia = "marshal-chat on owner order"

type marshalChatOrderKey struct{}

// WithMarshalChatOrder marks ctx as a stage the Marshal chat runs on the
// owner's chat order. It grants nothing; it only labels the record.
func WithMarshalChatOrder(ctx context.Context) context.Context {
	return context.WithValue(ctx, marshalChatOrderKey{}, true)
}

func isMarshalChatOrder(ctx context.Context) bool {
	on, _ := ctx.Value(marshalChatOrderKey{}).(bool)
	return on
}

// ManualRunStage runs one owner-selected operation against the advertised run
// revision. Build includes collecting the worker's output as its result.
func (r *Runtime) ManualRunStage(ctx context.Context, s *MarshalService, runID string, revision int64, stage, taskID string) (string, error) {
	actor, err := r.requireManualPlanningOwner(ctx)
	if err != nil {
		return "", err
	}
	if s.runtime != r {
		return "", model.ErrUnauthorized
	}
	writer := s.runWriter(runID)
	writer.mu.Lock()
	defer writer.mu.Unlock()
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return "", err
	}
	if rev != revision {
		return "", model.ErrConflict
	}
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return "", ErrManualStageRequiresOwner
	}
	goal, err := r.ManualGoal(ctx)
	if err != nil {
		return "", err
	}
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return "", err
	}
	if !p.Goal.Matches(goal) {
		return "", model.ErrGoalConflict
	}
	if err := unfinishedMarshalOperation(run); err != nil {
		return "", err
	}
	if err := s.requireUncancelledScope(ctx, runID, run, rev); err != nil {
		return "", err
	}
	if err := manualStageReady(run, stage, taskID); err != nil {
		return "", err
	}
	if standaloneManualRun(run) {
		ctx = withStandaloneManualTurn(ctx)
	}
	switch stage {
	case "build", "build.skip-tests":
		skip := stage == "build.skip-tests"
		if skip && !marshal.ManualSafeguardsOptional {
			return "", errors.New("task checks are required in this edition")
		}
		if err := s.ensureManualWorkerChecked(ctx, runID, run, taskID); err != nil {
			return "", err
		}
		admission, release := reserveExecution(s.Gate)
		release()
		ctx = context.WithValue(ctx, admissionGateKey{}, admission)
		ctx = context.WithValue(ctx, manualSkipChecksKey{}, skip)
		d, err := s.dispatchWithBrief(ctx, runID, taskID, "", MarshalTaskBrief)
		if err != nil {
			return "", err
		}
		if started := manualBuildHooksOf(ctx).started; started != nil {
			started()
		}
		s.markDispatchLive(runID, []MarshalDispatch{d})
		defer s.clearDispatchLive(runID, taskID)
		h, err := s.CollectHandIn(ctx, runID, d)
		if err != nil {
			return "", err
		}
		changeTask := true
		if i := taskIndex(run, taskID); i >= 0 {
			changeTask = run.Tasks[i].EffectiveType() == marshal.TaskChange
		}
		if h.ResultCommit == "" || changeTask && (h.ResultCommit == h.BaseCommit || len(h.FilesTouched) == 0 && strings.TrimSpace(h.Diff) == "") {
			return "", fmt.Errorf("the worker stopped without changes to %s%s", taskID, workerReason(h))
		}
		if after, err := s.Snapshot(ctx, runID); err == nil {
			if i := taskIndex(after, taskID); i >= 0 && after.Tasks[i].State != marshal.HandedIn {
				return "", fmt.Errorf("the hand-in of %s was not kept (task is %s)%s; rebuild it with /marshal build %s", taskID, after.Tasks[i].State, workerReason(h), taskID)
			}
		}
		if !changeTask {
			return fmt.Sprintf("Build finished: %s handed in. Next: review it (%s).", taskID, manualNext("review", taskID)), nil
		}
		return fmt.Sprintf("Build finished: %s changed %s. Next: review it (%s).", taskID, strings.Join(h.FilesTouched, ", "), manualNext("review", taskID)), nil
	case "review":
		attempt := 1
		if i := taskIndex(run, taskID); i >= 0 {
			attempt += run.Tasks[i].EvidenceAttemptBase + taskReturns(run.Tasks[i])
		}
		verdict, err := s.Review(ctx, runID, taskID, unknownMarshalCharge())
		if err != nil {
			return "", err
		}
		var reasons []string
		if review, err := s.Store.GetMarshalReview(ctx, runID, taskID, attempt); err == nil {
			reasons = append(reasons, review.Value.Reasons...)
			if review.Value.Independent != nil {
				reasons = append(reasons, review.Value.Independent.Reasons...)
			}
		}
		state := marshal.TaskState("")
		if after, err := s.Snapshot(ctx, runID); err == nil {
			if i := taskIndex(after, taskID); i >= 0 {
				state = after.Tasks[i].State
			}
		}
		return manualReviewReply(taskID, verdict, state, reasons), nil
	case "accept-unreviewed":
		if !marshal.ManualSafeguardsOptional {
			return "", errors.New("task review is required in this edition")
		}
		i := taskIndex(run, taskID)
		if i < 0 || run.Tasks[i].State != marshal.HandedIn {
			return "", errors.New("task has no hand-in")
		}
		task := &run.Tasks[i]
		if err := marshal.SetTaskState(task, marshal.Accepted); err != nil {
			return "", err
		}
		data := map[string]any{"actor": actor, "review_omitted": true, "result_commit": task.ResultCommit}
		if isMarshalChatOrder(ctx) {
			data["via"] = MarshalChatOrderVia
		}
		event, err := s.decisionEvent(runID, taskID, events.EventTypeMarshalTaskAccepted, data)
		if err != nil {
			return "", err
		}
		if err := s.saveMarshalState(ctx, runID, run, rev, &event, nil, 0); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s is accepted without review. Next: merge it (%s).", taskID, manualNext("merge", taskID)), nil
	case "merge":
		if err := s.Merge(ctx, runID, taskID); err != nil {
			return "", err
		}
		after, err := s.Snapshot(ctx, runID)
		if err != nil {
			return fmt.Sprintf("%s is merged.", taskID), nil
		}
		if i := taskIndex(after, taskID); i >= 0 && after.Tasks[i].State != marshal.Merged {
			return fmt.Sprintf("%s was not merged: the task is now %s; the run on the Board says why.", taskID, after.Tasks[i].State), nil
		}
		next := ""
		if after.State == marshal.Verifying {
			next = " Every task is merged. Next: close the run, which puts the work on your branch (" + manualNext("close", "") + ")"
			if !marshal.ManualSafeguardsOptional {
				next = " Every task is merged. Next: the final check (" + manualNext("check", "") + ")"
			}
			next += "."
		}
		return fmt.Sprintf("%s is merged.%s", taskID, next), nil
	case "check":
		if run.State != marshal.Verifying && (run.Pause == nil || run.Pause.ResumeState != marshal.Verifying) {
			return "", errors.New("merge all tasks before running the final check")
		}
		result, err := s.VerifyMerged(ctx, runID, unknownMarshalCharge())
		if err != nil {
			return "", err
		}
		if result != verification.VerifiedComplete {
			return fmt.Sprintf("Final check did not pass: %s.", firstNonEmpty(manualCheckWords[result], "the result is not complete")), nil
		}
		return "Final check passed. Next: close the run, which puts the work on your branch (" + manualNext("close", "") + ").", nil
	case "close":
		approved := *s
		approved.ApprovalActor = func(_ context.Context, id, purpose string) (string, error) {
			if id != runID || purpose != "close" {
				return "", model.ErrUnauthorized
			}
			return actor, nil
		}
		if err := approved.Close(ctx, runID); err != nil {
			return "", err
		}
		return "Run delivered: the work is on your branch.", nil
	default:
		return "", model.ErrInvalid
	}
}

// manualNext names the owner's next Manual step in plain words: the Marshal
// chat takes it as an order, the Board takes the command.
func manualNext(stage, taskID string) string {
	say, cmd := stage, "/marshal "+stage
	if taskID != "" {
		say += " " + taskID
		cmd += " " + taskID
	}
	return fmt.Sprintf("ask the Marshal to %s, or type %s on the Board", say, cmd)
}

// manualReviewReply says what the review decided and what comes next, from
// the task's state after the review, never a bare verdict code.
func manualReviewReply(taskID string, verdict marshal.Verdict, state marshal.TaskState, reasons []string) string {
	why := ""
	if len(reasons) > 0 {
		text := strings.Join(reasons, "; ")
		if r := []rune(text); len(r) > 600 {
			text = string(r[:600]) + "…"
		}
		why = " The review said: " + text
		if !strings.HasSuffix(why, ".") && !strings.HasSuffix(why, "…") {
			why += "."
		}
	}
	switch state {
	case marshal.Accepted:
		return fmt.Sprintf("Review passed: %s is accepted. Next: merge it (%s).", taskID, manualNext("merge", taskID))
	case marshal.Returned, marshal.Reassigned:
		return fmt.Sprintf("Review sent %s back for changes.%s Next: build it again (%s).", taskID, why, manualNext("build", taskID))
	case marshal.Escalated:
		return fmt.Sprintf("The reviewers could not settle %s, so the run waits for you on the Board.%s", taskID, why)
	case marshal.HandedIn:
		return fmt.Sprintf("Review of %s finished and the task waits for your acceptance on the Board.%s", taskID, why)
	}
	words := map[marshal.Verdict]string{marshal.VerdictAccept: "accepted", marshal.VerdictReturn: "sent back", marshal.VerdictReassign: "sent to another worker", marshal.VerdictEscalate: "handed to you"}
	return fmt.Sprintf("Review of %s finished: %s.%s", taskID, firstNonEmpty(words[verdict], "done"), why)
}

// manualCheckWords is the final check's outcome in plain words.
var manualCheckWords = map[verification.Decision]string{
	verification.PartiallySatisfied: "some of the goal's criteria are not proven yet",
	verification.VerificationFailed: "the merged work failed the check",
	verification.Blocked:            "the check could not run",
	verification.NeedsReexecution:   "a task has to be built again",
	verification.NeedsReplan:        "the plan has to change",
	verification.Cancelled:          "the check was cancelled",
}

// workerReason quotes the worker's own last words, if it gave any.
func workerReason(h marshal.HandIn) string {
	for i := len(h.Claims) - 1; i >= 0; i-- {
		if claim := strings.TrimSpace(h.Claims[i]); claim != "" {
			if len(claim) > 600 {
				claim = claim[:600] + "…"
			}
			return ". The worker said: " + claim
		}
	}
	return ""
}

// manualStageReady names what the owner has to do first, instead of a bare
// state refusal from the stage itself.
func manualStageReady(run marshal.Run, stage, taskID string) error {
	unmerged := func() []string {
		var out []string
		for _, t := range run.Tasks {
			if t.State != marshal.Merged && t.State != marshal.Cancelled {
				out = append(out, t.PlanTaskID+" ("+string(t.State)+")")
			}
		}
		return out
	}
	switch stage {
	case "review", "accept-unreviewed", "merge":
		i := taskIndex(run, taskID)
		if i < 0 {
			return fmt.Errorf("there is no task %q in this run", taskID)
		}
		state := run.Tasks[i].State
		want := marshal.HandedIn
		if stage == "merge" {
			want = marshal.Accepted
		}
		if state == want {
			return nil
		}
		switch state {
		case marshal.Queued:
			return fmt.Errorf("task %s has not been built yet: /marshal build %s", taskID, taskID)
		case marshal.Returned, marshal.Reassigned:
			return fmt.Errorf("task %s was returned, so its earlier hand-in is not up for %s; build it again: /marshal build %s", taskID, stage, taskID)
		case marshal.HandedIn:
			return fmt.Errorf("task %s is waiting for review: /marshal review %s", taskID, taskID)
		case marshal.Accepted:
			return fmt.Errorf("task %s is already accepted: /marshal merge %s", taskID, taskID)
		case marshal.Merged:
			return fmt.Errorf("task %s is already merged", taskID)
		}
		return fmt.Errorf("task %s is %s, not ready for %s", taskID, state, stage)
	case "check", "close":
		if run.State == marshal.Verifying || run.Pause != nil && run.Pause.ResumeState == marshal.Verifying {
			return nil
		}
		if left := unmerged(); len(left) > 0 {
			return fmt.Errorf("merge every task before %s; not merged yet: %s", stage, strings.Join(left, ", "))
		}
	}
	return nil
}
