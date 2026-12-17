//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/usage"
)

var defaultFailoverOrder = providerFallbackOrder

func markProviderUnavailable(provider string, until time.Time) {
	providerHealth.Mark(provider, "provider limit", until)
}

func isProviderUnavailable(provider string, now time.Time) bool {
	_, cooling := providerHealth.Cooling(provider, now)
	return cooling
}

func getProviderCooldownUntil(provider string) (time.Time, bool) {
	until, _, ok := providerHealth.CooldownUntil(provider)
	return until, ok
}

// ResetProviderCooldowns clears all provider cooldowns (for test isolation).
func ResetProviderCooldowns() { providerHealth.Reset() }

// GetEffectiveFailoverOrder returns the active failover order for settings/run,
// excluding providers disabled by project settings.
func GetEffectiveFailoverOrder(s marshal.Settings) []string {
	var base []string
	if order := s.EffectiveFailoverOrder(); len(order) > 0 {
		base = order
	} else {
		base = append([]string(nil), defaultFailoverOrder...)
	}
	var out []string
	for _, p := range base {
		if s.ProviderEnabled(p) {
			out = append(out, p)
		}
	}
	return out
}

func orderReassignCandidates(policy marshal.Settings, names []string) []string {
	order := policy.EffectiveFailoverOrder()
	if len(order) == 0 {
		return names
	}
	var ordered []string
	seen := map[string]bool{}
	for _, want := range order {
		for _, name := range names {
			if !seen[name] && marshalHarnessName(name) == marshalHarnessName(want) {
				seen[name] = true
				ordered = append(ordered, name)
			}
		}
	}
	return ordered
}

// errWaitingOnQuota marks a task paused until a provider quota resets.
var errWaitingOnQuota = errors.New("waiting_on_quota")

// quotaWaitError is errWaitingOnQuota with the mode and the reset time the
// pause records. Its message is unchanged; errors.Is(err, errWaitingOnQuota)
// still holds, and handleWorkerLimit reads until with errors.As.
type quotaWaitError struct {
	mode  marshal.WorkerMode
	until time.Time
	// reason is why the provider that resets first is cooling down.
	reason string
}

func (e *quotaWaitError) Error() string {
	msg := fmt.Sprintf("%v: every provider for %s mode is cooling down until %s", errWaitingOnQuota, e.mode, e.until.UTC().Format(time.RFC3339))
	if e.afterFailures() {
		msg += " (" + e.reason + ")"
	}
	return msg
}

// afterFailures reports a cooldown taken after repeated worker failures, not
// after a usage limit: the stop must not call it a quota.
func (e *quotaWaitError) afterFailures() bool {
	return strings.HasPrefix(e.reason, "infrastructure failure")
}

func (e *quotaWaitError) Is(target error) bool { return target == errWaitingOnQuota }

// StopReason is the stop as the Board shows it. A dispatch refused because
// every provider is cooling down returns this error without pausing the run,
// so without it the Board said "The run stopped unexpectedly." while the
// reason and the reset time were known (and only in Activity).
func (e *quotaWaitError) StopReason() (string, string) {
	if e.afterFailures() {
		return "Every AI provider for " + string(e.mode) + " mode is paused after repeated failures until " + formatLocalUntil(e.until, time.Now()) + " (" + adapter.DiagnosticSummary(e.reason, 300) + ").", "Check the failed attempts on the Board, then press Enter after that time to try again."
	}
	return "Every AI provider for " + string(e.mode) + " mode is at its usage limit until " + formatLocalUntil(e.until, time.Now()) + ".", "Press Enter after that time to try again."
}

// markKnownEmpty treats a provider the limits reader reports as known-empty
// (0% left) as cooling: it marks it in providerHealth with its reset time
// (the limits reader's when known, else defaultCooldown), so the existing
// cooling, waiting and pausing logic applies to it unchanged.
func (s *MarshalService) markKnownEmpty(provider string, now time.Time) {
	if s.QuotaLeft == nil {
		return
	}
	left, known := s.QuotaLeft(provider)
	if !known || left > 0 {
		return
	}
	if _, cooling := providerHealth.Cooling(provider, now); cooling {
		return
	}
	markProviderUnavailable(provider, now.Add(defaultCooldown))
}

// formatLocalUntil is a reset time in local time: the clock alone today,
// the weekday and date otherwise.
func formatLocalUntil(t time.Time, now time.Time) string {
	local, current := t.Local(), now.Local()
	if local.Year() == current.Year() && local.YearDay() == current.YearDay() {
		return local.Format("15:04")
	}
	return local.Format("Mon 2 Jan 15:04")
}

// selectFailoverWorker picks the next available provider from the failover order.
// If all matching providers are in cooldown it returns their earliest reset.
func (s *MarshalService) selectFailoverWorker(ctx context.Context, currentWorker string, mode marshal.WorkerMode, drivers map[string]driver.Driver, order []string) (string, error) {
	return s.selectFailoverWorkerFor(ctx, currentWorker, mode, drivers, order, s.candidateModel)
}

// selectFailoverWorkerFor judges each candidate on the limits of the model
// it would run.
func (s *MarshalService) selectFailoverWorkerFor(ctx context.Context, currentWorker string, mode marshal.WorkerMode, drivers map[string]driver.Driver, order []string, modelFor func(context.Context, string, time.Time) string, modelAdmitted ...func(string) bool) (string, error) {
	if len(order) == 0 {
		return "", fmt.Errorf("empty failover order")
	}
	currIdx := -1
	for i, p := range order {
		if marshalHarnessName(p) == marshalHarnessName(currentWorker) {
			currIdx = i
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	now := s.clock()
	var earliest time.Time
	var earliestReason string
	// Collect every eligible candidate in failover order, then return the
	// one with the most limit left: the highest known percent first,
	// unknown candidates after, ties by failover order.
	var cands []failoverCandidate
	for offset := 1; offset <= len(order); offset++ {
		cand := order[(currIdx+offset)%len(order)]
		d := drivers[cand]
		if d == nil {
			for name, candidate := range drivers {
				if marshalHarnessName(name) == marshalHarnessName(cand) {
					cand = name
					d = candidate
					break
				}
			}
		}
		if d == nil || d.Mode() != mode {
			continue
		}
		if s.InstalledVersion != nil && s.InstalledVersion(ctx, cand) == "" {
			continue
		}
		// A provider the limits reader reports known-empty is cooling;
		// with per-model limits, only the model it would run counts.
		candModel := usedModel(cand, modelFor(ctx, cand, now))
		if len(modelAdmitted) > 0 && !modelAdmitted[0](cand) {
			continue
		}
		if s.markKnownEmptyFor(cand, candModel, now) {
			if until := modelOutUntil(cand, candModel); now.Before(until) && (earliest.IsZero() || until.Before(earliest)) {
				earliest, earliestReason = until, "no limit left for "+candModel
			}
			continue
		}
		until, limited := getProviderCooldownUntil(cand)
		// A cooldown of the whole provider does not keep out a candidate
		// whose own model group was read with limit left after it.
		if limited && now.Before(until) && s.providerCoolingFor(cand, candModel, now) {
			if earliest.IsZero() || until.Before(earliest) {
				earliest = until
				earliestReason, _ = providerHealth.Cooling(cand, now)
			}
			continue
		}
		if mode == marshal.Governed && s.InstalledVersion != nil && !s.workerGovernance(ctx, cand).Governed() {
			if s.runtime != nil && len(modelAdmitted) > 0 || s.ProbeWorker == nil || s.ProbeWorker(ctx, cand) != nil || !s.workerGovernance(ctx, cand).Governed() {
				continue
			}
		}
		left, known := s.routingQuota(cand, candModel)
		if known && !HasDispatchRoom(cand, left) {
			continue
		}
		cands = append(cands, failoverCandidate{name: cand, left: left, known: known})
	}
	if len(cands) > 0 {
		best := 0
		for i := 1; i < len(cands); i++ {
			if cands[i].betterThan(cands[best]) {
				best = i
			}
		}
		return cands[best].name, nil
	}
	if earliest.IsZero() {
		return "", fmt.Errorf("no provider supports %s mode for failover", mode)
	}
	return "", &quotaWaitError{mode: mode, until: earliest, reason: earliestReason}
}

// failoverCandidate is one eligible failover provider and how much of its
// limit is left, as the limits reader reports it.
type failoverCandidate struct {
	name  string
	left  int
	known bool
}

// betterThan ranks candidates for "most limit left": a known percent beats
// an unknown one, a higher known percent beats a lower, and equal or both
// unknown keep failover order (the caller holds them in it and takes the
// first, so a later equal is never better).
func (c failoverCandidate) betterThan(other failoverCandidate) bool {
	if c.known != other.known {
		return c.known
	}
	if c.known {
		return c.left > other.left
	}
	return false
}

// handleWorkerLimit performs automatic provider failover under the Marshal build tag.
func (s *MarshalService) handleWorkerLimit(ctx context.Context, runID string, dispatch MarshalDispatch, handin marshal.HandIn, reason string, cooldown time.Duration) (out marshal.HandIn, retErr error) {
	reason = redactWorkerDiagnostic(reason)
	defer func() {
		if retErr == nil {
			return
		}
		r, v, e := s.load(context.WithoutCancel(ctx), runID)
		if e != nil {
			return
		}
		idx := taskIndex(r, dispatch.TaskID)
		if idx < 0 || r.Tasks[idx].State != marshal.Dispatched {
			return
		}
		if err := marshal.SetTaskState(&r.Tasks[idx], marshal.Escalated); err != nil {
			retErr = errors.Join(retErr, err)
			return
		}
		machine := "provider failover interrupted: " + redactWorkerDiagnostic(retErr.Error())
		r.Tasks[idx].EscalationReason = machine
		r.Tasks[idx].EscalationCode = escalationCode(marshal.CodeFailoverInterrupted, r.Tasks[idx].EscalationReason)
		r.Operation = nil
		plain := "Moving a task to another AI provider was interrupted."
		pauseMarshal(&r, marshal.Pause{Reason: plain, Resolutions: []string{"Press Enter to try again."}, Detail: machine, Code: marshal.CodeFailoverInterrupted, Action: marshal.PauseResume})
		retErr = errors.Join(retErr, s.saveFailoverDecision(context.WithoutCancel(ctx), runID, r, v, dispatch.TaskID, events.EventTypeMarshalEscalated, map[string]any{"reason": machine, "summary": plain}))
	}()
	run, rev, loadErr := s.load(context.WithoutCancel(ctx), runID)
	if loadErr != nil {
		return handin, loadErr
	}
	i := taskIndex(run, dispatch.TaskID)
	if i < 0 {
		return handin, model.ErrNotFound
	}
	t := &run.Tasks[i]
	currentWorker := t.Worker
	failureText, _ := workerFailureText(nil, handin, dispatch.Handle)
	diagnostic := ""
	if strings.Contains(failureText, "stderr:") {
		diagnostic = adapter.DiagnosticSummary(redactWorkerDiagnostic(failureText), 1000)
	}

	now := s.clock()
	until := now.Add(cooldown)
	// A limited model fails over to another verified model of the same
	// provider first; the provider cools down only when none is left.
	limitedModel := handin.Model
	if dispatch.Handle != nil && dispatch.Handle.Request().Model != "" {
		limitedModel = dispatch.Handle.Request().Model
	}
	policy := s.projectSettingsSnapshot(context.WithoutCancel(ctx), run.Settings)
	sameProvider := false
	if limitedModel != "" {
		providerHealth.markForHome(modelHealthKey(currentWorker, limitedModel), dispatch.codexHomeID, reason, until)
	}
	groupHit := providerHealthKey(currentWorker) == "agy" && s.runtime.markAgyGroupLimit(limitedModel, reason, now, until)
	if limitedModel != "" {
		if policy.ProviderEnabled(currentWorker) {
			if other := s.dispatchModel(ctx, run, *t, policy, now).model; other != "" && other != limitedModel &&
				!s.markKnownEmptyFor(currentWorker, other, now) && !s.providerCoolingFor(currentWorker, other, now) {
				sameProvider = true
			}
		}
	}
	if !sameProvider && !groupHit {
		// Mark limited provider unavailable until cooldown
		providerHealth.markForHome(currentWorker, dispatch.codexHomeID, "provider limit", until)
	}

	drivers := s.Drivers
	if t.Mode == marshal.Governed && s.GovernedDrivers != nil {
		drivers = s.GovernedDrivers
	}
	order := GetEffectiveFailoverOrder(policy)

	nextWorker, err := currentWorker, error(nil)
	if !sameProvider && ownerChoseWorker(*t) {
		// The owner gave this task to currentWorker: it is not moved. The
		// task stops with the limit and the providers that can run it now.
		err = s.ownerWorkerError(ctx, *t, "reached its limit ("+reason+")", "", policy, now)
	} else if !sameProvider {
		nextWorker, err = s.selectFailoverWorkerFor(ctx, currentWorker, t.Mode, drivers, order, func(ctx context.Context, worker string, now time.Time) string {
			candidate := *t
			candidate.Worker = worker
			return s.dispatchModel(ctx, run, candidate, policy, now).model
		})
	}
	if err != nil {
		if err := marshal.SetTaskState(t, marshal.Escalated); err != nil {
			return marshal.HandIn{}, err
		}
		machine := "provider failover: " + redactWorkerDiagnostic(err.Error())
		t.EscalationReason = machine
		baseCode := marshal.CodeProviderFailover
		if errors.Is(err, errWaitingOnQuota) {
			baseCode = marshal.CodeProviderQuota
		}
		t.EscalationCode = escalationCode(baseCode, t.EscalationReason)
		run.Operation = nil
		if diagnostic != "" {
			machine += "; " + diagnostic
			t.EscalationReason = machine
		}
		pause := safetyPause(marshal.CodeSafetyProviderLimit, t.PlanTaskID, machine, marshal.Dispatching)
		pause.Action = marshal.PauseRetryTask
		var quota *quotaWaitError
		if errors.As(err, &quota) {
			pause.Until = quota.until
		}
		reason := pause.Reason
		pauseMarshal(&run, pause)
		return handin, errors.Join(err, s.saveFailoverDecision(context.WithoutCancel(ctx), runID, run, rev, dispatch.TaskID, events.EventTypeMarshalEscalated, map[string]any{"reason": machine, "summary": reason}))
	}

	// Archive the limited attempt, including dirty files, while retaining the
	// canonical task branch and worktree identity for Process 05.
	head, err := gitMarshal(context.WithoutCancel(ctx), dispatch.Handle.Worktree(), "rev-parse", "HEAD")
	if err != nil {
		return handin, err
	}
	ref := fmt.Sprintf("refs/"+statepath.RefName+"/%s/limited/%s/attempt-%d", runID, dispatch.TaskID, t.ProviderFailovers+1)
	if _, err = gitMarshal(context.WithoutCancel(ctx), s.Repository, "update-ref", ref, strings.TrimSpace(head)); err != nil {
		return handin, err
	}

	archivePath := fmt.Sprintf("%s-limited-%d", dispatch.Handle.Worktree(), t.ProviderFailovers+1)
	archiveMoved, archiveRenamed, committed := false, false, false
	archiveBranch := fmt.Sprintf(statepath.RefName+"/%s/limited-%s-%d", runID, t.PlanTaskID, t.ProviderFailovers+1)
	defer func() {
		if committed {
			return
		}
		if archiveRenamed {
			_, rollbackErr := gitMarshal(context.WithoutCancel(ctx), archivePath, "branch", "-m", t.Branch)
			retErr = errors.Join(retErr, rollbackErr)
		}
		if archiveMoved {
			_, rollbackErr := gitMarshal(context.WithoutCancel(ctx), s.Repository, "worktree", "move", archivePath, dispatch.Handle.Worktree())
			retErr = errors.Join(retErr, rollbackErr)
		}
	}()

	if _, err = gitMarshal(context.WithoutCancel(ctx), s.Repository, "worktree", "move", dispatch.Handle.Worktree(), archivePath); err != nil {
		return handin, err
	}
	archiveMoved = true
	if _, err = gitMarshal(context.WithoutCancel(ctx), archivePath, "branch", "-m", archiveBranch); err != nil {
		return handin, err
	}

	archiveRenamed = true
	if s.AfterLifecycleEffect != nil {
		if err = s.AfterLifecycleEffect("provider_failover", ref); err != nil {
			return handin, err
		}
	}

	// Reassign task with fresh session, same brief and scope
	t.Worker = nextWorker
	if err := marshal.SetTaskState(t, marshal.Reassigned); err != nil {
		return marshal.HandIn{}, err
	}
	t.ResultCommit = ""
	t.EscalationReason = ""
	t.EscalationCode = ""
	if t.ReturnsByAgent == nil {
		t.ReturnsByAgent = map[string]int{}
	}
	// A provider failover is not a worker rework: the next worker starts with
	// a fresh return count and earlier workers' returns are retired (kept for
	// lane numbering), so its first return goes back to it instead of
	// escalating as if a second worker had failed the task too. An operator
	// reassignment keeps its own rule.
	retireFailoverReturns(t, nextWorker)
	// A failed lane is retained; the replacement opens the next attempt.
	if run.Process05Parallel && run.Process05Bound && t.Mode == marshal.Governed {
		t.LaneReworkBase++
	}
	t.ProviderFailovers++
	t.ProviderFailoverPending = true
	t.FailoverBrief = dispatch.Handle.Request().Brief
	run.Operation = nil
	if run.CloseAuthorization != nil {
		run.CloseAuthorization.Voided = true
	}
	// The audit summary is the same plain line Activity shows.
	actMsg := rerouteActivity(currentWorker, 1, nextWorker)

	// Audit every failover
	auditData := map[string]any{
		"failover":          true,
		"previous_worker":   currentWorker,
		"worker":            nextWorker,
		"reason":            reason,
		"summary":           actMsg,
		"cooldown":          cooldown.String(),
		"retained_worktree": archivePath,
		"retained_ref":      ref,
	}
	if err = s.saveFailoverDecision(context.WithoutCancel(ctx), runID, run, rev, dispatch.TaskID, events.EventTypeMarshalTaskReassigned, auditData); err != nil {
		return handin, err
	}

	committed = true

	// Show failover in activity, in one plain line.
	if s.RecordActivity != nil {
		s.RecordActivity(actMsg)
	}

	elapsed := s.clock().Sub(dispatch.Started)
	if elapsed < 0 {
		elapsed = 0
	}
	chargeErr := s.Charge(context.WithoutCancel(ctx), runID, dispatch.TaskID, "failover_reassign", marshal.Charge{Tokens: marshal.Amount{Known: false}, Money: marshal.Amount{Known: false}, WallTime: elapsed})

	return marshal.HandIn{}, chargeErr
}

// rerouteActivity is the one plain line a reroute shows: canonical provider
// names, no task ids and no cooldown. The TUI collapses consecutive
// identical-pair lines within a minute into one, so its wording is fixed.
func rerouteActivity(from string, n int, to string) string {
	noun := "task"
	if n != 1 {
		noun = "tasks"
	}
	return fmt.Sprintf("%s reached its limit — I moved %d %s to %s.", providerHealthKey(from), n, noun, providerHealthKey(to))
}

func isProviderFailover(t marshal.Task) bool {
	return t.ProviderFailoverPending && t.State == marshal.Reassigned
}
func providerFailoverBrief(t marshal.Task, brief string) string {
	if isProviderFailover(t) {
		return t.FailoverBrief
	}
	return brief
}

func finishProviderFailoverDispatch(t *marshal.Task) {
	t.ProviderFailoverPending = false
	t.FailoverBrief = ""
}

func (s *MarshalService) saveFailoverDecision(ctx context.Context, runID string, run marshal.Run, rev int64, taskID string, kind events.EventType, data map[string]any) error {
	event, err := s.decisionEvent(runID, taskID, kind, data)
	if err != nil {
		return err
	}
	return s.saveMarshalState(ctx, runID, run, rev, &event, nil, 0)
}

// prepareProviderDispatch selects a launchable provider and prepares any
// reassignment write. A rebuild defers the write until admission passes.
func (s *MarshalService) prepareProviderDispatch(ctx context.Context, runID string, run *marshal.Run, index int, brief string) (providerDispatch, error) {
	t := &run.Tasks[index]
	now := s.clock()
	policy := s.projectSettingsSnapshot(ctx, run.Settings)
	selectBuilder := s.builderSelector(ctx, *run, policy)
	var rejected []string
	models := map[string]providerDispatch{}
	modelFor := func(ctx context.Context, worker string, now time.Time) string {
		if admission, ok := models[worker]; ok {
			return admission.model
		}
		candidate := *t
		candidate.Worker = worker
		admission := s.dispatchModel(ctx, *run, candidate, policy, now)
		if s.runtime != nil && candidate.ImportedResult == nil && policy.ProviderEnabled(worker) {
			admission.model, admission.modelErr = selectBuilder(candidate, admission)
			if refusal := admission.modelErr; refusal != nil {
				var noModel *roleModelError
				if errors.As(refusal, &noModel) {
					rejected = append(rejected, noModel.detail)
				} else {
					rejected = append(rejected, worker+": "+reviewErrorText(refusal))
				}
			}
		}
		models[worker] = admission
		return admission.model
	}
	taskModel := modelFor(ctx, t.Worker, now)
	// A worker the owner gave the task is never replaced here: it runs the
	// task, or the build is refused with the reason and the choices and the
	// run is left as it is.
	if ownerChoseWorker(*t) {
		if err := s.ownerWorkerRefusal(ctx, *t, taskModel, models[t.Worker].modelErr, policy, now); err != nil {
			if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual && (s.markKnownEmptyFor(t.Worker, taskModel, now) || s.providerCoolingFor(t.Worker, taskModel, now)) {
				err = errors.Join(errSafetyProviderLimit, err)
			}
			return providerDispatch{}, err
		}
		return models[t.Worker], models[t.Worker].modelErr
	}
	disabled := !policy.ProviderEnabled(t.Worker)
	// A worker the limits reader reports known-empty is cooling too; with
	// per-model limits, only when the model this task runs on is out.
	modelOut := !disabled && s.markKnownEmptyFor(t.Worker, taskModel, now)
	left, known := s.routingQuota(t.Worker, taskModel)
	low := known && left > 0 && !HasDispatchRoom(t.Worker, left)
	if !disabled && models[t.Worker].modelErr == nil && !modelOut && !low && !s.providerCoolingFor(t.Worker, taskModel, now) {
		return models[t.Worker], nil
	}
	drivers := s.Drivers
	if t.Mode == marshal.Governed && s.GovernedDrivers != nil {
		drivers = s.GovernedDrivers
	}
	next, err := s.selectFailoverWorkerFor(ctx, t.Worker, t.Mode, drivers, GetEffectiveFailoverOrder(policy), modelFor, func(worker string) bool {
		return models[worker].modelErr == nil
	})
	if err != nil {
		// A safety pause displays a fixed quota sentence. Mixed refusals
		// need the model-choice pause so the owner sees each reason.
		if len(rejected) > 0 && !disabled {
			// Only inspect workers reached by this dispatch. A fallback can
			// pass model selection but lack room for another task.
			workers := []string{t.Worker}
			for worker := range models {
				if worker != t.Worker {
					workers = append(workers, worker)
				}
			}
			slices.Sort(workers[1:])
			for _, worker := range workers {
				id := usedModel(worker, models[worker].model)
				remaining, reported := left, known
				if worker != t.Worker {
					remaining, reported = s.routingQuota(worker, id)
				}
				until := modelOutUntil(worker, id)
				if s.providerCoolingFor(worker, id, now) {
					if end, _ := getProviderCooldownUntil(worker); end.After(until) {
						until = end
					}
				}
				cooling := until.After(now)
				if !cooling && (!reported || HasDispatchRoom(worker, remaining)) {
					continue
				}
				name := providerHealthKey(worker)
				reason := name + " is cooling down"
				if reported {
					reason = fmt.Sprintf("%s has %d%% left", name, remaining)
					var q usage.Quota
					if name == "agy" {
						q = s.runtime.agyQuota(now)
					} else if polling := s.runtime.pollingService.Load(); polling != nil {
						q, _ = usage.DispatchQuota(polling.Quotas(), name)
					}
					win, ok := q.ModelBindingAt(id, now)
					if id == "" {
						win, ok = q.BindingAt(now)
					}
					if ok && QuotaLeft(win) == remaining && win.ResetsAt.After(now) {
						reason += " until " + formatLocalUntil(win.ResetsAt, now)
					}
					if cooling {
						reason += " and is cooling down"
					}
				}
				if cooling {
					reason += " until " + formatLocalUntil(until, now)
				}
				rejected = append(rejected, reason)
			}
			return providerDispatch{}, &roleModelError{role: "builder", detail: strings.Join(rejected, "; ")}
		}
		if disabled {
			err = &ProviderDisabledError{Provider: t.Worker, Cause: err}
		} else if modelOut {
			err = fmt.Errorf("%w: %w; %s has no limit left for %s", errSafetyProviderLimit, err, t.Worker, taskModel)
		} else if low {
			err = fmt.Errorf("%w: %w; %s has %d%% limit left", errSafetyProviderLimit, err, t.Worker, left)
		} else if reason, _ := providerHealth.Cooling(t.Worker, now); reason != "" {
			err = fmt.Errorf("%w: %w; %s", errSafetyProviderLimit, err, reason)
		}
		if errors.Is(err, errWaitingOnQuota) && !errors.Is(err, errSafetyProviderLimit) {
			err = errors.Join(errSafetyProviderLimit, err)
		}
		return providerDispatch{}, err
	}
	if next == t.Worker {
		return models[t.Worker], nil
	}
	previous := t.Worker
	if run.CloseAuthorization != nil {
		run.CloseAuthorization.Voided = true
	}
	t.Worker = next
	if err := marshal.SetTaskState(t, marshal.Reassigned); err != nil {
		return providerDispatch{}, err
	}
	t.ProviderFailoverPending = true
	t.FailoverBrief = brief
	if t.ReturnsByAgent == nil {
		t.ReturnsByAgent = map[string]int{}
	}
	// A cooldown failover is not a reassignment after failed rework: like a
	// limit failover, earlier workers' returns are retired (kept for lane
	// numbering) and the next worker starts with the normal rework
	// allowance. Keeping the earlier worker's entry made NextAfterReturn
	// treat the task as failed by two workers, so the new worker's first
	// genuine return escalated at once.
	retireFailoverReturns(t, next)
	reason := "provider cooldown"
	if disabled {
		reason = "provider disabled"
	}
	data := map[string]any{"failover": true, "admission": true, "previous_worker": previous, "worker": next, "reason": reason}
	admission := models[next]
	admission.commit = func(rev int64) (int64, error) {
		if err := s.saveFailoverDecision(ctx, runID, *run, rev, t.PlanTaskID, events.EventTypeMarshalTaskReassigned, data); err != nil {
			return rev, err
		}
		if s.RecordActivity != nil {
			if disabled {
				s.RecordActivity(fmt.Sprintf("%s is disabled — I moved 1 task to %s.", providerHealthKey(previous), providerHealthKey(next)))
			} else {
				s.RecordActivity(rerouteActivity(previous, 1, next))
			}
		}
		return rev + 1, nil
	}
	return admission, nil
}

// providerFailoverPending reports a durable failover decision the dispatch
// rebinds; a manual reassignment never sets it.
func providerFailoverPending(t marshal.Task) bool { return t.ProviderFailoverPending }

func retireFailoverReturns(t *marshal.Task, next string) {
	for agent, returns := range t.ReturnsByAgent {
		t.LaneReworkBase += returns
		if agent != next {
			delete(t.ReturnsByAgent, agent)
		}
	}
	t.ReturnsByAgent[next] = 0
}

// workerOutOfLimit reports a provider Marshal knows has no limit left: the
// model group Marshal would use on it reads 0%, or a cooldown is recorded
// after the provider's own limit message. A spent group Marshal would not
// use never counts: agy with Gemini at 36% is usable although its Claude
// and GPT group is at 0%.
func (r *Runtime) workerOutOfLimit(provider string, now time.Time) bool {
	return r.workerOutOfLimitFor(provider, "", now)
}

// workerOutOfLimitFor is workerOutOfLimit for a task that would run on
// model: a model the plan names for the provider (an explicit route) is
// judged on its own group and its own cooldown, so a route to a spent group
// is seen although the provider's usual model has limit left. With no model
// named, the model the provider would choose is judged. A provider-wide
// cooldown counts unless the judged group was read with limit left after it.
func (r *Runtime) workerOutOfLimitFor(provider, model string, now time.Time) bool {
	used := model
	if used == "" && r != nil && r.store != nil {
		used, _ = flexibleWorkerModel(context.Background(), r.store, provider, "", now)
	}
	if r != nil && providerHealthKey(provider) == "agy" {
		// A model the plan names binds, as a task's own selector does at
		// dispatch (agyWorkerDispatch): its spent group is out of limit and
		// is never judged on another group's room. Only the provider's own
		// choice may fall back to a verified model of another group.
		candidates := []string{}
		if model == "" && r.store != nil {
			candidates = verifiedAgyModels(context.Background(), r.store, now)
		}
		chosen, ok := r.agyQuotaModel(used, candidates, now)
		if !ok {
			return true
		}
		used = chosen
	}
	used = usedModel(provider, used)
	r.switchCodexHomeForDispatch(provider, used, now)
	if isProviderUnavailable(provider, now) {
		room := providerHealthKey(provider) == "agy" && usage.FamilyRoomAfter(r.agyQuota(now), used, providerHealth.MarkedAt(provider), now)
		if !room && r != nil && used != "" {
			if read := r.modelRoomSince.Load(); read != nil {
				room = (*read)(provider, used, providerHealth.MarkedAt(provider))
			}
		}
		if !room {
			return true
		}
	}
	if used != "" && modelLimited(provider, used, now) {
		return true
	}
	if r == nil {
		return false
	}
	if read := r.modelQuotaLeft.Load(); read != nil && used != "" {
		if left, known, scoped := (*read)(provider, used); known || scoped {
			return known && !HasDispatchRoom(provider, left)
		}
	}
	if read := r.quotaLeft.Load(); read != nil {
		if left, known := (*read)(provider); known && !HasDispatchRoom(provider, left) {
			return true
		}
	}
	return false
}

// moveLimitedManualWorkers gives a Manual task list's tasks planned on a
// provider known to be out of limit to the next installed provider with
// limit left, and names each move for the reply. A provider the owner
// turned off (enabled says no) is treated the same way: the tasks stage
// never assigns a provider that is spent or that the owner excluded. When no
// installed provider can take such a task the list is refused.
func (r *Runtime) moveLimitedManualWorkers(draft *MarshalDraft, enabled func(string) bool) ([]string, error) {
	now := time.Now()
	installed := installedMarshalProviders()
	return moveUnusableDraftWorkers(draft, enabled, func(provider, model string) bool { return r.workerOutOfLimitFor(provider, model, now) }, func(provider string) bool {
		return slices.Contains(installed, provider) && (provider != "agy" || privateAGYEnabled())
	})
}

// moveUnusableDraftWorkers is moveLimitedManualWorkers over injected facts:
// enabled (the owner has not turned the provider off), spent (out of limit
// for a task that runs on model there, "" when the plan names none) and
// usable (installed here). Each task is judged on the model its own route
// names for its provider: a task routed to a spent model group is moved
// although the provider has limit left for the model it would otherwise use.
func moveUnusableDraftWorkers(draft *MarshalDraft, enabled func(string) bool, spent func(provider, model string) bool, usable func(string) bool) ([]string, error) {
	if enabled == nil {
		enabled = func(string) bool { return true }
	}
	routeModel := func(task marshal.Task) string {
		if route, ok := draft.Plan.Routes[task.PlanTaskID]; ok && marshalHarnessName(route.Provider) == marshalHarnessName(task.Worker) {
			return route.Model
		}
		return ""
	}
	why := func(task marshal.Task) string {
		provider := reassignProviderName(task.Worker)
		if !enabled(provider) {
			return provider + " is turned off in project settings"
		}
		if m := routeModel(task); m != "" {
			return provider + " has no limit left for " + m
		}
		return provider + " has no limit left"
	}
	out := func(task marshal.Task) bool {
		provider := reassignProviderName(task.Worker)
		return !enabled(provider) || spent(provider, routeModel(task))
	}
	var moves []string
	for i, task := range draft.Tasks {
		provider := reassignProviderName(task.Worker)
		if provider == "" || task.HasOwnerWorker() || !out(task) {
			continue
		}
		for _, candidate := range workerFallbackOrder {
			if candidate == provider || !enabled(candidate) || spent(candidate, "") || !usable(candidate) {
				continue
			}
			moves = append(moves, task.PlanTaskID+" goes to "+candidate+" ("+why(task)+")")
			if route, ok := draft.Plan.Routes[task.PlanTaskID]; ok && marshalHarnessName(route.Provider) == marshalHarnessName(task.Worker) {
				route.Provider, route.Model = candidate, ""
				draft.Plan.Routes[task.PlanTaskID] = route
			}
			draft.Tasks[i].Worker = candidate
			break
		}
	}
	return moves, unassignableDraftWorkers(*draft, out, why)
}
