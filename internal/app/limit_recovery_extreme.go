//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// An out-of-limit pause recovers by itself. When a task cannot start because
// its provider is at its limit and no provider has room, the run pauses with
// the coded S4 cause (provider-limit) and the time the limit should lift. The
// runtime then does what the owner would: it moves the task to another
// provider the owner left enabled that has known limit room, or waits and
// resumes the run when a provider has known room, and says which in one
// Activity line.
//
// It never acts on a free-text cause, an escalated task, an owner stop, a
// provider the owner switched off, a provider whose limit it cannot read (a
// pay-per-token account exposes no subscription window, so it never counts as
// having room, and a run is never resumed on the hope that one has), or past
// S4's retry bound as the owner's settings read now. A task the owner pinned
// to a provider only waits for that provider. Going past a limit and
// switching a provider on stay the owner's.

// limitRecoveryEvery is how often the host looks at its runs.
const limitRecoveryEvery = QuotaResumeCheckEvery

// limitWaitAnnounced remembers the pauses whose wait line is written, so the
// line is written once however often the host looks.
var limitWaitAnnounced sync.Map

func limitAnnounceKey(runID string, p *marshal.Pause) string {
	return runID + "|" + p.TaskID + "|" + p.Until.UTC().Format(time.RFC3339)
}

// limitPauseUntil is when the limit that paused a task should lift: the
// earliest reset the dispatch found, else a default cooldown from now.
func limitPauseUntil(err error, now time.Time) time.Time {
	var quota *quotaWaitError
	if errors.As(err, &quota) && !quota.until.IsZero() {
		return quota.until
	}
	var role *roleModelError
	if errors.As(err, &role) && role.until.After(now) {
		return role.until
	}
	return now.Add(defaultCooldown)
}

// limitWaitPause turns the pause of a hand-in that no reviewer could review
// into the out-of-limit pause the runtime recovers, when a limit is what keeps
// a reviewer out. It reports false, and leaves pause as it is, for every other
// refusal, in Manual, and past the retry bound: those are the owner's.
func (s *MarshalService) limitWaitPause(run marshal.Run, pause *marshal.Pause, cause error) bool {
	var role *roleModelError
	if !errors.As(cause, &role) || !role.limited || run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return false
	}
	i := taskIndex(run, firstNonEmpty(role.taskID, pause.TaskID))
	if i < 0 || run.Tasks[i].State != marshal.HandedIn || run.Tasks[i].LimitRecoveries >= freshRetryLimit(s.projectSettingsSnapshot(context.Background(), run.Settings)) {
		return false
	}
	resume := pause.ResumeState
	*pause = safetyPause(marshal.CodeSafetyProviderLimit, run.Tasks[i].PlanTaskID, boundedRedacted(NoStrongModel+role.role+". "+role.detail, runNoticeDetailLimit), resume)
	pause.Until = limitPauseUntil(cause, s.clock())
	return true
}

// limitPauseTask is the index of the task of run's pause when the pause is the
// coded provider-limit stop of a task that has not started, was sent back or
// waits for its review (never an escalated one), on a run no operation, command or owner stop
// holds; -1 otherwise. It reads the persisted run only, never its free text.
func limitPauseTask(run marshal.Run) int {
	p := run.Pause
	if run.State != marshal.AwaitingUser || p == nil || p.Code != marshal.CodeSafetyProviderLimit ||
		p.Kind != marshal.SafetyDecisionKind || p.Action != marshal.PauseResume ||
		p.TaskID == "" || p.Until.IsZero() || p.ResumeState == "" || p.ResumeState == marshal.AwaitingUser {
		return -1
	}
	if run.CommandFence != "" || run.Operation != nil || run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return -1
	}
	for _, t := range run.Tasks {
		if t.State == marshal.Escalated {
			return -1
		}
	}
	i := taskIndex(run, p.TaskID)
	if i < 0 {
		return -1
	}
	switch run.Tasks[i].State {
	case marshal.Queued, marshal.Returned, marshal.Reassigned, marshal.HandedIn:
		return i
	}
	return -1
}

// LimitPauseRecoverable reports whether the runtime itself recovers run's
// pause, within retryLimit: the owner's fresh-session-retry-limit as it reads
// now (0 means no automatic recovery).
func LimitPauseRecoverable(run marshal.Run, retryLimit int) bool {
	i := limitPauseTask(run)
	return i >= 0 && run.Tasks[i].LimitRecoveries < retryLimit
}

// limitPauseOwned reports whether the runtime recovers run's pause now, and
// the project settings it judged on. The retry bound is the current project
// setting, not the run's saved copy, so lowering it while a task waits
// takes the pause back to its owner; an amendment waiting for the owner's
// decision holds the run (the host would refuse its resume), so the card stays.
func (s *MarshalService) limitPauseOwned(ctx context.Context, runID string, run marshal.Run) (marshal.Settings, bool) {
	if limitPauseTask(run) < 0 {
		return marshal.Settings{}, false
	}
	policy := s.projectSettingsSnapshot(ctx, run.Settings)
	if !LimitPauseRecoverable(run, freshRetryLimit(policy)) {
		return policy, false
	}
	if _, err := loadPendingAmendment(ctx, s, runID); err == nil || !errors.Is(err, model.ErrNotFound) {
		return policy, false
	}
	return policy, true
}

// RecoversLimitPause reports whether this host recovers run's pause: its
// service is bound here and the pause is one the runtime owns now.
func (h *ExecutionHost) RecoversLimitPause(runID string, run marshal.Run) bool {
	// The cheap read of the run first: the Board asks on every paint.
	if limitPauseTask(run) < 0 {
		return false
	}
	h.mu.Lock()
	s, closed := h.services[runID], h.closed
	h.mu.Unlock()
	if s == nil || closed {
		return false
	}
	_, owned := s.limitPauseOwned(context.Background(), runID, run)
	return owned
}

func (h *ExecutionHost) startLimitRecovery() {
	ctx, cancel := context.WithCancel(context.Background())
	h.limitRecoveryCancel = cancel
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		tick := time.NewTicker(limitRecoveryEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				h.recoverLimitPauses(ctx)
			}
		}
	}()
}

// recoverLimitPauses recovers at most one run a look: the host runs one
// execution at a time. Each recovered run is taken on through the host's own
// resume, the path an owner's Enter takes, so its execution is the host's.
func (h *ExecutionHost) recoverLimitPauses(ctx context.Context) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	services := make(map[string]*MarshalService, len(h.services))
	for id, s := range h.services {
		services[id] = s
	}
	for _, e := range h.executions {
		if e.state.Running {
			h.mu.Unlock()
			return
		}
	}
	h.mu.Unlock()
	ids := make([]string, 0, len(services))
	for id := range services {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		resume, undo, err := services[id].RecoverLimitPause(ctx, id)
		if err != nil || !resume {
			continue
		}
		request, err := model.NewID("limit-recovery-")
		if err == nil {
			_, err = h.Submit(ctx, control.Command{RequestID: request, IdempotencyKey: request, TargetID: id, Operation: control.MarshalResume{ByItself: true}})
		}
		if err != nil {
			// The host did not admit the resume (a pending amendment, another
			// execution, shutdown): the run goes back to its pause rather than
			// stand with nothing to drive it, and the next look tries again.
			_ = undo(context.WithoutCancel(ctx))
		}
		return
	}
}

// RecoverLimitPause takes a run out of its out-of-limit pause when the runtime
// owns that pause and a provider has known room: the task's own, or another
// the owner left enabled. It reports whether the run is ready to resume
// (false while it waits) and an undo that puts the pause back if the resume is
// then refused. With no provider known to have room in the applicable
// windows it keeps waiting.
func (s *MarshalService) RecoverLimitPause(ctx context.Context, runID string) (bool, func(context.Context) error, error) {
	w := s.runWriter(runID)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.activeID() != "" {
		return false, nil, nil
	}
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return false, nil, err
	}
	policy, owned := s.limitPauseOwned(ctx, runID, run)
	if !owned {
		return false, nil, nil
	}
	pause := *run.Pause
	i := taskIndex(run, pause.TaskID)
	t := &run.Tasks[i]
	taskID, from := t.PlanTaskID, t.Worker
	now := s.clock()
	key := limitAnnounceKey(runID, &pause)
	review := t.State == marshal.HandedIn
	stay := false
	if review {
		from, stay = s.reviewRoom(ctx, policy, now)
	} else {
		_, stay = s.limitRoom(ctx, run, *t, from, policy, now)
	}
	to := ""
	if !review && !stay && t.Mode == marshal.Native && !t.HasOwnerWorker() {
		to = s.limitTarget(ctx, run, *t, from, policy, now)
	}
	if to == "" && !stay {
		// No provider is known to have room: wait, and say so once. Only a
		// written line counts as said, so a Board that binds later still
		// gets it.
		if s.RecordActivity != nil {
			if _, said := limitWaitAnnounced.LoadOrStore(key, true); !said {
				line := limitWaitActivity(from, taskID, pause.Until, now)
				if review {
					line = reviewWaitActivity(taskID, pause.Until, now)
				}
				s.RecordActivity(line)
			}
		}
		return false, nil, nil
	}
	if to != "" {
		if err := marshal.SetTaskState(t, marshal.Reassigned); err != nil {
			return false, nil, err
		}
		// The runtime's own move, as a limit failover does: a fresh session on
		// the kept branch. A task the owner pinned to its provider never gets
		// here, so no owner's choice of worker is overwritten; a model choice
		// is the provider's own and does not follow the task (WorkerChoiceFor).
		t.Worker = to
		t.EscalationReason, t.EscalationCode = "", ""
		if t.ReturnsByAgent == nil {
			t.ReturnsByAgent = map[string]int{}
		}
		retireFailoverReturns(t, to)
		if run.CloseAuthorization != nil {
			run.CloseAuthorization.Voided = true
		}
	}
	t.LimitRecoveries++
	continueSafetyRun(&run)
	if to != "" {
		data := map[string]any{"failover": true, "limit_recovery": true, "previous_worker": from, "worker": to, "reason": "provider limit", "summary": buildMovedActivity(from, to, taskID)}
		err = s.saveFailoverDecision(ctx, runID, run, rev, taskID, events.EventTypeMarshalTaskReassigned, data)
	} else {
		err = s.save(ctx, runID, run, rev)
	}
	if err != nil {
		return false, nil, err
	}
	// undo puts the pause back, with the count it spent, if the host then
	// refuses the resume. A move already made stays: its provider has room, so
	// the next look resumes the task in place.
	resumeState := pause.ResumeState
	undo := func(ctx context.Context) error {
		w.mu.Lock()
		defer w.mu.Unlock()
		cur, rev, err := s.load(ctx, runID)
		if err != nil || w.activeID() != "" {
			return err
		}
		j := taskIndex(cur, taskID)
		if j < 0 || cur.Pause != nil || cur.State != resumeState || cur.Tasks[j].LimitRecoveries == 0 {
			return nil
		}
		cur.Tasks[j].LimitRecoveries--
		restored := pause
		cur.State, cur.Pause = marshal.AwaitingUser, &restored
		return s.save(ctx, runID, cur, rev)
	}
	_, said := limitWaitAnnounced.LoadAndDelete(key)
	if s.RecordActivity != nil {
		switch {
		case to != "":
			s.RecordActivity(buildMovedActivity(from, to, taskID))
		case review && !said:
			s.RecordActivity(fmt.Sprintf("%s has limit left: I resumed the review of %s.", providerHealthKey(from), taskID))
		case !said:
			s.RecordActivity(fmt.Sprintf("%s has limit left again — I resumed %s.", providerHealthKey(from), taskID))
		}
	}
	// A pause deferred behind this one is the owner's: it stays a card.
	return run.State != marshal.AwaitingUser, undo, nil
}

// limitWaitActivity is the one line a wait shows.
func limitWaitActivity(from, taskID string, until, now time.Time) string {
	if now.Before(until) {
		return fmt.Sprintf("%s reached its limit — I'll resume %s when it resets (%s) or when another provider has room.", providerHealthKey(from), taskID, formatLocalUntil(until, now))
	}
	return fmt.Sprintf("%s reached its limit — I'll resume %s when a provider shows limit left.", providerHealthKey(from), taskID)
}

// reviewWaitActivity is limitWaitActivity for a hand-in that waits for a reviewer.
func reviewWaitActivity(taskID string, until, now time.Time) string {
	if now.Before(until) {
		return fmt.Sprintf("No reviewer has limit left — I'll resume the review of %s when a limit resets (%s) or when another provider has room.", taskID, formatLocalUntil(until, now))
	}
	return fmt.Sprintf("No reviewer has limit left — I'll resume the review of %s when a provider shows limit left.", taskID)
}

// reviewRoom is the first provider that can review a hand-in now: one the
// owner's settings allow, with a model for the role and known limit left. The
// review that follows chooses its provider and model itself.
func (s *MarshalService) reviewRoom(ctx context.Context, policy marshal.Settings, now time.Time) (string, bool) {
	pin := policy.EffectiveReviewProvider()
	for _, provider := range handInReviewProviders {
		if pin != "any" && pin != provider || s.runtime.reviewAdmission(policy, provider, "") != nil {
			continue
		}
		explicit := s.knowledgeRoleCLI(provider, s.Repository).ownerTurnModel(ctx)
		id, err := s.catalogRoleModel(ctx, policy, "primary reviewer", provider, explicit, "", nil)
		if err != nil || modelLimited(provider, id, now) {
			continue
		}
		if left, known := s.routingQuota(provider, id); known && left > 0 {
			return provider, true
		}
	}
	return "", false
}

// limitRoom reports known limit room on provider for task t: the owner left
// it enabled, it is installed and can run the task's mode, neither it nor the
// model it would run is cooling or out, and the limits reader shows limit
// left. A provider whose limit cannot be read (a pay-per-token account) has
// none, so the runtime never moves work onto one, nor resumes a run on one,
// and the dispatch that follows keeps the task on a provider that is not
// cooling instead of choosing among unread ones.
func (s *MarshalService) limitRoom(ctx context.Context, run marshal.Run, t marshal.Task, provider string, policy marshal.Settings, now time.Time) (int, bool) {
	if !policy.ProviderEnabled(provider) {
		return 0, false
	}
	if s.InstalledVersion != nil && s.InstalledVersion(ctx, provider) == "" {
		return 0, false
	}
	if _, ok := s.limitDriver(t, provider); !ok {
		return 0, false
	}
	candidate := t
	candidate.Worker = provider
	modelName := usedModel(provider, s.dispatchModel(ctx, run, candidate, policy, now).model)
	if s.markKnownEmptyFor(provider, modelName, now) || s.providerCoolingFor(provider, modelName, now) || modelName != "" && modelLimited(provider, modelName, now) {
		return 0, false
	}
	left, known := s.routingQuota(provider, modelName)
	return left, known && HasDispatchRoom(provider, left)
}

// limitDriver is the name provider's driver goes by and whether it can run
// task t's mode.
func (s *MarshalService) limitDriver(t marshal.Task, provider string) (string, bool) {
	drivers := s.Drivers
	if t.Mode == marshal.Governed && s.GovernedDrivers != nil {
		drivers = s.GovernedDrivers
	}
	if d := drivers[provider]; d != nil {
		return provider, d.Mode() == t.Mode
	}
	for name, d := range drivers {
		if d != nil && marshalHarnessName(name) == marshalHarnessName(provider) {
			return name, d.Mode() == t.Mode
		}
	}
	return "", false
}

// limitTarget is the enabled provider other than from with known room and the
// most limit left; ties keep the owner's failover order. "" for none.
func (s *MarshalService) limitTarget(ctx context.Context, run marshal.Run, t marshal.Task, from string, policy marshal.Settings, now time.Time) string {
	best, bestLeft := "", -1
	for _, name := range GetEffectiveFailoverOrder(policy) {
		if marshalHarnessName(name) == marshalHarnessName(from) {
			continue
		}
		left, room := s.limitRoom(ctx, run, t, name, policy, now)
		if !room {
			continue
		}
		if driverName, _ := s.limitDriver(t, name); left > bestLeft {
			best, bestLeft = driverName, left
		}
	}
	return best
}
