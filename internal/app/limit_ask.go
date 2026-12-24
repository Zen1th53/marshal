package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// In Manual a provider or model without limit moves no work: the step stops
// with a LimitAskError, the question is saved with the run, and only the
// owner's answer moves it. Auto moves the work and says so in Activity.

// LimitAskError stops a Manual step whose provider or model has no limit left.
type LimitAskError struct {
	Ask  marshal.LimitAsk
	Task string
}

func (e *LimitAskError) Error() string {
	if e.Ask.Unreadable {
		return LimitAskCause(e.Ask) + ". Choose Go on now, Wait longer or Stop."
	}
	text := LimitAskCause(e.Ask) + ". Nothing was moved: the " + e.Ask.Step(e.Task) + " waits for the owner, who can "
	if e.Ask.To != "" {
		text += "move it to " + LimitMoveTarget(e.Ask) + ", "
	}
	return text + "wait for the reset or stop it on the Board."
}

// LimitAskCause is "Codex has no limit left" or, for one model, "… for <model>".
func LimitAskCause(a marshal.LimitAsk) string {
	if a.Unreadable {
		return "Marshal could not read the usage limit after the reset"
	}
	text := ProviderDisplayName(a.From) + " has no limit left"
	if a.FromModel != "" {
		text += " for " + a.FromModel
	}
	return RedactApprovalText(text)
}

// LimitMoveTarget names where a move takes the step.
func LimitMoveTarget(a marshal.LimitAsk) string {
	if a.SameProvider() {
		return RedactApprovalText(a.ToModel + " on " + ProviderDisplayName(a.To))
	}
	return ProviderDisplayName(a.To)
}

func manualLimitAsk(run marshal.Run) bool {
	return run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
}

// limitMoveAnswered is the owner's open "move" answer for a step, nil when
// there is none.
func limitMoveAnswered(ask *marshal.LimitAsk, build bool) *marshal.LimitAsk {
	if ask == nil || ask.Answer != marshal.LimitMove || manualBuildStageName(ask.Stage) != build {
		return nil
	}
	return ask
}

// limitReset is when the provider said its limit is back, zero when it did
// not: Marshal's own fallback cooldowns are no such statement.
func (s *MarshalService) limitReset(provider, modelID string, now time.Time) time.Time {
	keys := []string{provider}
	if modelID != "" {
		keys = []string{modelHealthKey(provider, modelID), provider}
	}
	for _, key := range keys {
		until, _, _ := providerHealth.CooldownUntil(key)
		wait := until.Sub(providerHealth.MarkedAt(key)).Round(time.Minute)
		if until.After(now) && wait != defaultCooldown && wait != providerLimitWindow {
			return until
		}
	}
	return s.runtime.reviewRoomError(provider, modelID).wait.ResetAt
}

// modelLimitNote collects, for one choice of a model, the model that would
// have been chosen if it had limit left.
type modelLimitNote struct{ model string }

type modelLimitNoteKey struct{}

func watchModelLimit(ctx context.Context) (context.Context, *modelLimitNote) {
	note := &modelLimitNote{}
	return context.WithValue(ctx, modelLimitNoteKey{}, note), note
}

func noteModelLimit(ctx context.Context, id string) {
	if note, _ := ctx.Value(modelLimitNoteKey{}).(*modelLimitNote); note != nil && note.model == "" {
		note.model = id
	}
}

// left is the model that was passed over for chosen, "" when none was.
func (n *modelLimitNote) left(provider, chosen string) string {
	if n.model == "" || chosen != "" && providers.SameModel(marshal.WorkerProviderID(provider), n.model, chosen) {
		return ""
	}
	return n.model
}

// ModelMovedActivity is the line of a step that runs on another model of the
// same provider because the first one has no limit left.
func ModelMovedActivity(provider, from, to, step string) string {
	return LimitAskCause(marshal.LimitAsk{From: provider, FromModel: from}) + ": the " + step + " moved to " + RedactApprovalText(to) + "."
}

// ProviderMovedActivity is the line of a step that moved to another provider
// because the first one has no limit left.
func ProviderMovedActivity(from, to, step string) string {
	return LimitAskCause(marshal.LimitAsk{From: from}) + ": the " + step + " moved to " + ProviderDisplayName(to) + "."
}

// buildMovedActivity is ProviderMovedActivity for the build of a task.
func buildMovedActivity(from, to, task string) string {
	return ProviderMovedActivity(from, to, marshal.LimitAsk{Stage: "build"}.Step(task))
}

// stalledMovedActivity is buildMovedActivity for a worker that hung.
func stalledMovedActivity(from, to, task string) string {
	return ProviderDisplayName(from) + " stopped answering: the " + marshal.LimitAsk{Stage: "build"}.Step(task) + " moved to " + RedactApprovalText(to) + "."
}

// modelMovesTold holds the moves already said; a service lives for one order.
var modelMovesTold sync.Map

// noteModelMoved says it once for each move of a step: a build that waits for
// a free slot chooses its model again on every try.
func (s *MarshalService) noteModelMoved(runID, provider, from, to, step string) {
	if _, told := modelMovesTold.LoadOrStore([6]string{s.ProjectID, runID, step, providerHealthKey(provider), from, to}, true); told || s.RecordActivity == nil {
		return
	}
	s.RecordActivity(ModelMovedActivity(provider, from, to, step))
}

// noteProviderMoved is noteModelMoved for a step that went to another provider
// because the limit of the first one was already known.
func (s *MarshalService) noteProviderMoved(runID, from, to, step string) {
	if _, told := modelMovesTold.LoadOrStore([6]string{s.ProjectID, runID, step, from, to}, true); told || s.RecordActivity == nil {
		return
	}
	s.RecordActivity(ProviderMovedActivity(from, to, step))
}

// recordLimitAsk saves the question on the task, or on the run for its final
// check. It runs with the run writer held.
func (s *MarshalService) recordLimitAsk(ctx context.Context, runID, taskID, stage string, ask marshal.LimitAsk) error {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	ask.Stage, ask.AskedAt, ask.Answer = stage, s.clock(), ""
	place := &run.LimitAsk
	if ask.Stage != "review" && !manualBuildStageName(ask.Stage) {
		taskID = ""
		if p := run.Pause; run.State == marshal.AwaitingUser && p != nil && p.ResumeState == marshal.Verifying && !p.SafetyDecision() {
			// The check was started again from its pause and stopped on this
			// question, which takes the place of the earlier reason.
			run.State, run.Pause = marshal.Verifying, nil
		}
	} else {
		i := taskIndex(run, taskID)
		if i < 0 {
			return model.ErrNotFound
		}
		place, ask.Commit = &run.Tasks[i].LimitAsk, run.Tasks[i].ResultCommit
	}
	if ask.ID, err = model.NewID("limit-ask-"); err != nil {
		return err
	}
	*place = &ask
	if err := s.save(ctx, runID, run, rev); err != nil {
		return err
	}
	if s.RecordActivity != nil {
		s.RecordActivity(LimitAskCause(ask) + ": the " + ask.Step(taskID) + " waits for your answer.")
	}
	return nil
}

// ErrLimitAskChanged refuses an answer to a question that is no longer open.
var ErrLimitAskChanged = errors.New("this question is no longer open")

type retryLimitKey struct{}
type retryLimit struct {
	run, task, provider string
	used                atomic.Bool
}

// RetryUnreadableLimit consumes the owner's answer and scopes the retry to
// the stopped build. All capacity, cooldown and pacing checks still apply.
func (r *Runtime) RetryUnreadableLimit(ctx context.Context, s *MarshalService, runID, taskID, id string) (context.Context, error) {
	ask, err := r.AnswerLimitAsk(ctx, s, runID, taskID, id, "retry")
	if err != nil {
		return nil, err
	}
	return context.WithValue(ctx, retryLimitKey{}, &retryLimit{run: runID, task: taskID, provider: ask.From}), nil
}

// AnswerLimitAsk records the owner's answer. The Marshal's own chat orders
// carry the owner's session and are refused here: a move is never an agent's.
// The caller starts the step again after LimitMove.
func (r *Runtime) AnswerLimitAsk(ctx context.Context, s *MarshalService, runID, taskID, id, answer string) (marshal.LimitAsk, error) {
	actor, err := r.requireManualPlanningOwner(ctx)
	if err != nil {
		return marshal.LimitAsk{}, err
	}
	if s.runtime != r || IsMarshalChatOrder(ctx) {
		return marshal.LimitAsk{}, model.ErrUnauthorized
	}
	return s.changeLimitAsk(ctx, runID, taskID, id, "", func(ask *marshal.LimitAsk) (*marshal.LimitAsk, string, error) {
		step := ask.Step(taskID)
		switch {
		case answer == marshal.LimitMove && ask.To != "":
			ask.Answer = answer
			return ask, "You moved the " + step + " to " + LimitMoveTarget(*ask) + ": " + LimitAskCause(*ask) + ".", nil
		case answer == "retry" && ask.Unreadable && manualBuildStageName(ask.Stage):
			return nil, "You chose to retry the " + step + " without a usage reading.", nil
		case answer == marshal.LimitWait:
			if ask.Unreadable {
				ask.ResetAt = s.clock().Add(5 * time.Minute)
			}
			ask.Answer = answer
			line := "The " + step + " waits for " + ProviderDisplayName(ask.From) + "."
			if ask.Unreadable {
				line = "Marshal will try the " + step + " again in about six minutes."
			} else if !ask.ResetAt.IsZero() {
				line = "The " + step + " waits for " + ProviderDisplayName(ask.From) + " and starts after the reset at " + LimitResetTime(ask.ResetAt, s.clock()) + "."
			}
			return ask, line, nil
		case answer == marshal.LimitStop:
			return nil, "You stopped the " + step + ": " + LimitAskCause(*ask) + ". The work done so far is kept.", nil
		}
		return nil, "", errors.New("that choice is not on the card")
	}, actor)
}

// EndLimitWait closes a question the owner answered with "wait" once its
// reset has passed. No owner is asked for: the saved answer is the order. The
// returned context is the authority to start that one step again, and no other.
func (r *Runtime) EndLimitWait(ctx context.Context, s *MarshalService, runID, taskID, id string) (context.Context, error) {
	if err := r.requireLifecycleOwner(); err != nil {
		return nil, err
	}
	if s.runtime != r {
		return nil, model.ErrUnauthorized
	}
	if manual, err := r.ManualWorkMode(ctx); err != nil || !manual {
		return nil, cmp.Or(err, marshal.ErrManualWorkModeUnavailable)
	}
	ask, err := s.changeLimitAsk(ctx, runID, taskID, id, marshal.LimitWait, func(ask *marshal.LimitAsk) (*marshal.LimitAsk, string, error) {
		if ask.ResetAt.IsZero() || s.clock().Before(ask.ResetAt) {
			return nil, "", ErrLimitAskChanged
		}
		return nil, "The limit of " + ProviderDisplayName(ask.From) + " was due back: the " + ask.Step(taskID) + " starts again.", nil
	}, waitedStepActor)
	if err != nil {
		return nil, err
	}
	return r.waitedStepContext(runID, taskID, ask)
}

// startsAfterReset is a question whose owner chose to wait for a known reset:
// its step starts by itself then.
func startsAfterReset(ask *marshal.LimitAsk) bool {
	return ask != nil && ask.Answer == marshal.LimitWait && !ask.ResetAt.IsZero()
}

// limitWaits are the tasks of run whose step starts by itself after a reset, ""
// for its final check.
func limitWaits(run marshal.Run) []string {
	var tasks []string
	for _, t := range run.Tasks {
		if startsAfterReset(run.OpenLimitAsk(t.PlanTaskID)) {
			tasks = append(tasks, t.PlanTaskID)
		}
	}
	if startsAfterReset(run.OpenLimitAsk("")) {
		tasks = append(tasks, "")
	}
	return tasks
}

// limitWaitBackTime bounds how long a Stop waits for a step of the run that is
// just ending.
const limitWaitBackTime = 15 * time.Second

// TakeBackLimitWaits is the owner's Stop for the steps that wait for a reset:
// their questions are open again, so nothing starts before a new answer. It
// names the steps.
func (r *Runtime) TakeBackLimitWaits(ctx context.Context, s *MarshalService, runID string) ([]string, error) {
	if err := r.requireLifecycleOwner(); err != nil {
		return nil, err
	}
	if s.runtime != r {
		return nil, model.ErrUnauthorized
	}
	run, _, err := s.load(ctx, runID)
	if errors.Is(err, model.ErrNotFound) || err == nil && len(limitWaits(run)) == 0 {
		return nil, nil
	}
	var steps []string
	if err == nil {
		err = s.reopenLimitAsks(ctx, runID, func(run *marshal.Run) error {
			steps = nil
			for _, task := range limitWaits(*run) {
				ask := *run.OpenLimitAsk(task)
				ask.Answer = ""
				if err := putLimitAsk(run, task, ask); err != nil {
					return err
				}
				steps = append(steps, ask.Step(task))
			}
			return nil
		})
	}
	return steps, err
}

// AskLimitAgain puts the question back of a step that was released after its
// reset and did not start: unanswered when the owner's Stop came first, with the
// answer it had when another step held the run.
func (r *Runtime) AskLimitAgain(ctx context.Context, s *MarshalService, runID, taskID string, ask marshal.LimitAsk) error {
	if err := r.requireLifecycleOwner(); err != nil {
		return err
	}
	if s.runtime != r {
		return model.ErrUnauthorized
	}
	return s.reopenLimitAsks(ctx, runID, func(run *marshal.Run) error {
		if run.OpenLimitAsk(taskID) != nil {
			return nil
		}
		return putLimitAsk(run, taskID, ask)
	})
}

// putLimitAsk puts ask on its step with an ID of its own: an answer to the card
// that was there before does not count for it.
func putLimitAsk(run *marshal.Run, taskID string, ask marshal.LimitAsk) error {
	id, err := model.NewID("limit-ask-")
	if err != nil {
		return err
	}
	ask.ID = id
	if taskID == "" {
		run.LimitAsk = &ask
		return nil
	}
	i := taskIndex(*run, taskID)
	if i < 0 {
		return model.ErrNotFound
	}
	run.Tasks[i].LimitAsk = &ask
	return nil
}

func (s *MarshalService) reopenLimitAsks(ctx context.Context, runID string, change func(*marshal.Run) error) error {
	ctx, cancel := context.WithTimeout(ctx, limitWaitBackTime)
	defer cancel()
	writer := s.runWriter(runID)
	if err := waitManualPlanWriter(ctx, &writer.mu); err != nil {
		return err
	}
	defer writer.mu.Unlock()
	for try := 0; ; try++ {
		run, rev, err := s.load(ctx, runID)
		if err != nil {
			return err
		}
		if err := change(&run); err != nil {
			return err
		}
		// A step that is ending can save its end without the writer.
		if err = s.save(ctx, runID, run, rev); !errors.Is(err, model.ErrConflict) || try == 20 {
			return err
		}
	}
}

// LimitResetTime is t in the owner's own time, with the day unless it is today.
func LimitResetTime(t, now time.Time) string {
	local, current := t.Local(), now.Local()
	if local.Year() == current.Year() && local.YearDay() == current.YearDay() {
		return local.Format("15:04")
	}
	return local.Format("Mon 2 Jan 15:04")
}

// changeLimitAsk applies one change to the question id while it still has the
// answer want. The returned question is the one that was there.
func (s *MarshalService) changeLimitAsk(ctx context.Context, runID, taskID, id, want string, change func(*marshal.LimitAsk) (*marshal.LimitAsk, string, error), actor string) (marshal.LimitAsk, error) {
	writer := s.runWriter(runID)
	if err := lockManualOwnerOrder(ctx, writer); err != nil {
		return marshal.LimitAsk{}, err
	}
	defer writer.mu.Unlock()
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return marshal.LimitAsk{}, err
	}
	open := run.OpenLimitAsk(taskID)
	if open == nil || open.ID != id || open.Answer != want {
		return marshal.LimitAsk{}, ErrLimitAskChanged
	}
	ask := *open
	next, line, err := change(&ask)
	if err != nil {
		return marshal.LimitAsk{}, err
	}
	if taskID == "" {
		run.LimitAsk = next
	} else {
		run.Tasks[taskIndex(run, taskID)].LimitAsk = next
	}
	if err := s.save(ctx, runID, run, rev); err != nil {
		return marshal.LimitAsk{}, err
	}
	if s.RecordActivity != nil {
		s.RecordActivity(line)
	}
	source := "owner"
	if actor == waitedStepActor {
		source = "marshal"
	}
	if eventID, idErr := model.NewID("EVENT-"); idErr == nil && s.Store != nil {
		_, _ = s.Store.Append(context.WithoutCancel(ctx), events.Event{ID: eventID, Type: events.EventTypePolicyAllowed, Subject: "marshal-runtime", RunID: runID, TaskID: taskID, At: time.Now().UTC(), Data: map[string]any{
			"decision": line, "from": ask.From, "to": ask.To, "decided_by": actor, "source": source,
		}})
	}
	return ask, nil
}

// settleLimitAsk ends a Manual step: a step stopped by a limit leaves its
// question, and a final check that got past the limit closes an older one.
func (s *MarshalService) settleLimitAsk(ctx context.Context, runID, taskID, stage string, stageErr error) error {
	var admission *DispatchAdmissionError
	if IsWaitedStep(ctx) && manualBuildStageName(stage) && errors.As(stageErr, &admission) && admission.Admission.Code == AdmissionQuotaUnknown {
		stageErr = &LimitAskError{Task: taskID, Ask: marshal.LimitAsk{From: admission.Admission.Provider, Stage: stage, Unreadable: true}}
	}
	var stopped *LimitAskError
	if errors.As(stageErr, &stopped) {
		if err := s.recordLimitAsk(ctx, runID, taskID, stage, stopped.Ask); err != nil {
			return errors.Join(stageErr, fmt.Errorf("could not save the question about the limit: %w", err))
		}
		return stageErr
	}
	if stage != "check" && stage != "close" && stage != "merge" {
		return stageErr
	}
	run, rev, err := s.load(ctx, runID)
	if err != nil || run.LimitAsk == nil || stageErr != nil && run.Pause == nil {
		return stageErr
	}
	run.LimitAsk = nil
	return errors.Join(stageErr, s.save(ctx, runID, run, rev))
}
