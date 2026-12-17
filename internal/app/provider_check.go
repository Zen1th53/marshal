package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// ProviderNotCheckedError is the admission refusal for work given to a
// provider whose harness has not been checked (or whose check went stale).
// The gate reports this as a reduced-mode outcome with no reason code, so
// without this error the owner saw only "CONST_ALLOWED ()".
//
// MARSHAL checks a provider by itself the first time a plan routes work to
// it (checkProviderFirstUse); this error is what is left when that check
// could not run (no check hook, the provider at a limit) or failed.
type ProviderNotCheckedError struct {
	Provider string
	// Stale is set when a check exists but no longer matches the installed CLI.
	Stale bool
	// CheckFailed is set when MARSHAL ran the check itself and it failed: the
	// reason is its cause.
	CheckFailed error
	// TaskPaused is set when the task was already stopped for this cause
	// (Escalated, code provider_check); the caller only moves on to the next.
	TaskPaused bool
	// AtLimit is set (to the limit's reason, a phrase that follows the
	// provider's name) when the provider has no current check and dispatch
	// admission would refuse it for a limit, so MARSHAL did not call it: the
	// task waits for the limit to lift.
	AtLimit string
}

func (e *ProviderNotCheckedError) Error() string {
	if e.AtLimit != "" {
		return fmt.Sprintf("%s %s, so it could not be checked and the work did not start. The task waits for the limit to lift: retry it then, and %s is checked first.", e.Provider, redactWorkerDiagnostic(e.AtLimit), e.Provider)
	}
	if e.CheckFailed != nil {
		cause := plainCheckCause(e.CheckFailed)
		return fmt.Sprintf("%s could not be checked, so the work did not start: %s. Make sure %s is signed in (run %s once in a terminal), then retry the task.", e.Provider, cause, e.Provider, marshal.SignInCommand(e.Provider))
	}
	what := "has not been checked yet"
	if e.Stale {
		what = "needs to be checked again"
	}
	return fmt.Sprintf("%s %s, so the work did not start. MARSHAL cannot check it from here: type /provider check %s, then retry the task.", e.Provider, what, e.Provider)
}

// plainCheckCause is a failed check's cause in a few words: its first line
// without the error class prefixes and the process diagnostics.
func plainCheckCause(err error) string {
	cause, _, _ := strings.Cut(strings.TrimSpace(redactWorkerDiagnostic(err.Error())), "\n")
	for {
		trimmed := strings.TrimPrefix(strings.TrimPrefix(cause, "unavailable: "), "invalid input: ")
		if trimmed == cause {
			break
		}
		cause = trimmed
	}
	if i := strings.Index(cause, " (exit_code="); i > 0 {
		cause = cause[:i]
	}
	cause = strings.TrimSuffix(strings.TrimSpace(cause), ".")
	if r := []rune(cause); len(r) > 300 {
		cause = string(r[:300]) + "…"
	}
	return cause
}

// firstUseMemo remembers, for one Execute call (or one Manual build), what
// each provider's check said, so a provider is checked once however many
// tasks route work to it. A failed check is remembered too: the other tasks
// on that provider stop with the same cause instead of calling it again.
type firstUseMemo struct {
	mu      sync.Mutex
	results map[string]error
}

type firstUseMemoKey struct{}

// withFirstUseMemo carries one memo on ctx; a ctx that has one keeps it.
func withFirstUseMemo(ctx context.Context) context.Context {
	if firstUseMemoOf(ctx) != nil {
		return ctx
	}
	return context.WithValue(ctx, firstUseMemoKey{}, &firstUseMemo{results: map[string]error{}})
}

func firstUseMemoOf(ctx context.Context) *firstUseMemo {
	memo, _ := ctx.Value(firstUseMemoKey{}).(*firstUseMemo)
	return memo
}

// probeProvider is the one place a provider's check (one model call) is made
// for task t. It makes no call, and returns nil, when dispatch admission would
// refuse t's provider for a limit (providerLimitReason: a known empty quota, a
// cooldown of the model or of the provider; a check must never go past a
// limit) or when no check hook is wired. A provider already checked in this
// round is not called again: its remembered result is returned. A made check
// writes one Activity line, whatever its result.
func (s *MarshalService) probeProvider(ctx context.Context, run marshal.Run, t marshal.Task) error {
	if s.ProbeWorker == nil {
		return nil
	}
	if s.providerLimitReason(ctx, run, t, s.clock()) != "" {
		return nil
	}
	key := providerHealthKey(t.Worker)
	ctx = withFirstUseMemo(ctx)
	memo := firstUseMemoOf(ctx)
	memo.mu.Lock()
	defer memo.mu.Unlock()
	if err, done := memo.results[key]; done {
		return err
	}
	err := s.ProbeWorker(ctx, t.Worker)
	memo.results[key] = err
	if s.RecordActivity != nil {
		if err != nil {
			s.RecordActivity(fmt.Sprintf("%s could not be checked the first time a plan used it: %s.", key, plainCheckCause(err)))
		} else {
			s.RecordActivity(fmt.Sprintf("%s was checked the first time a plan used it: ready.", key))
		}
	}
	return err
}

// providerNeedsCheck reports whether worker has no current check, so work
// given to it needs the first-use check. A CLI that is not installed has
// nothing to check (provider admission says so), and a provider the owner
// switched off is never touched.
//
// Auto's round (forTask) judges the task's own governance, as the governed
// worker verification always did: a governed task whose provider has only
// native capability evidence is checked (once per Execute) before the
// governance verdict stops it. A Manual build judges the provider's check
// alone, so it makes no further model call for a provider already checked.
func (s *MarshalService) providerNeedsCheck(ctx context.Context, run marshal.Run, t marshal.Task, forTask bool) bool {
	if s.ProbeWorker == nil || s.InstalledVersion == nil || s.Store == nil {
		return false
	}
	if !s.projectSettingsSnapshot(ctx, run.Settings).ProviderEnabled(t.Worker) {
		return false
	}
	state := s.workerGovernance(ctx, t.Worker).State
	if forTask {
		state = s.workerTaskGovernance(ctx, t).State
	}
	switch state {
	case constitution.GovernanceUnverified, constitution.GovernanceDegraded:
		return true
	}
	return false
}

// checkProviderFirstUse checks t's provider by itself, once, the first time
// work is routed to it: before any governance or admission step could refuse
// the work as "not checked". A passing check leaves the task to dispatch. A
// failing one stops only that task (pauseTaskProviderCheck) and returns the
// refusal marked TaskPaused. It never switches a provider on or off and
// never moves work to another provider.
func (s *MarshalService) checkProviderFirstUse(ctx context.Context, runID string, run marshal.Run, t marshal.Task, forTask bool) error {
	if !s.providerNeedsCheck(ctx, run, t, forTask) {
		return nil
	}
	err := s.probeProvider(ctx, run, t)
	if err == nil {
		return nil
	}
	refusal := &ProviderNotCheckedError{Provider: providerHealthKey(t.Worker), CheckFailed: err}
	if pauseErr := s.pauseTaskProviderCheck(ctx, runID, t.PlanTaskID, refusal); pauseErr != nil {
		return fmt.Errorf("%w (and the task could not be stopped: %v)", refusal, pauseErr)
	}
	refusal.TaskPaused = true
	return refusal
}

// firstUseBeforeAdmission is checkProviderFirstUse for the task a dispatch is
// about to admit, run before the constitutional admission can refuse an
// unchecked provider. Only a task about to start is checked.
func (s *MarshalService) firstUseBeforeAdmission(ctx context.Context, runID string, run marshal.Run, index int) error {
	if index < 0 || index >= len(run.Tasks) {
		return nil
	}
	t := run.Tasks[index]
	if t.State != marshal.Queued && t.State != marshal.Returned && t.State != marshal.Reassigned {
		return nil
	}
	return s.checkProviderFirstUse(ctx, runID, run, t, false)
}

// pauseTaskProviderCheck stops one task for the provider check that failed or
// could not run: the task is Escalated with the code provider_check and the
// cause, one event records it, and the other tasks of the run go on. Only a
// standalone Manual run, which has no round to go on with, is also paused, on
// that task's retry card, so the owner sees the From-you card at once.
func (s *MarshalService) pauseTaskProviderCheck(ctx context.Context, runID, taskID string, cause *ProviderNotCheckedError) error {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return fmt.Errorf("task %s is not in run %s", taskID, runID)
	}
	t := &run.Tasks[i]
	reason := cause.Error()
	if err := marshal.SetTaskState(t, marshal.Escalated); err != nil {
		return err
	}
	t.EscalationCode, t.EscalationReason = marshal.CodeProviderCheck, reason
	if standaloneManualRun(run) {
		pauseMarshal(&run, providerCheckPause(*t, reason))
	}
	if err := s.save(ctx, runID, run, rev); err != nil {
		return err
	}
	if cause.CheckFailed == nil && s.RecordActivity != nil {
		// No check ran, so no check wrote its line: the stop is told here.
		s.RecordActivity(firstNonEmpty(strings.TrimSpace(t.Title), t.PlanTaskID) + " is waiting: " + reason)
	}
	return s.record(ctx, runID, taskID, events.EventTypeMarshalEscalated, map[string]any{"reason": reason, "code": marshal.CodeProviderCheck, "provider": cause.Provider})
}

// providerCheckPause is the From-you pause for a task stopped by a provider
// check: its coded cause and the retry that checks again.
func providerCheckPause(t marshal.Task, reason string) marshal.Pause {
	return marshal.Pause{
		Reason:      reason,
		Detail:      reason,
		Code:        marshal.CodeProviderCheck,
		Action:      marshal.PauseRetryTask,
		TaskID:      t.PlanTaskID,
		Resolutions: []string{"Sign in to " + providerHealthKey(t.Worker) + " if needed, then press Enter to retry " + t.PlanTaskID + "; it is checked again."},
	}
}

// providerCheckStops counts the tasks stopped by a provider check.
func providerCheckStops(run marshal.Run) int {
	n := 0
	for _, t := range run.Tasks {
		if t.State == marshal.Escalated && t.EscalationCode == marshal.CodeProviderCheck {
			n++
		}
	}
	return n
}

// pauseRunOnProviderCheck is the end of an Auto round in which nothing else
// can move: the run waits for the owner on the retry card of the first task a
// provider check stopped. It reports whether it paused the run; a run with no
// such task is left as it is.
func (s *MarshalService) pauseRunOnProviderCheck(ctx context.Context, runID string) (bool, error) {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return false, err
	}
	if run.State == marshal.AwaitingUser || run.State == marshal.Closed || run.State == marshal.Drafting {
		return false, nil
	}
	for _, t := range run.Tasks {
		if t.State != marshal.Escalated || t.EscalationCode != marshal.CodeProviderCheck {
			continue
		}
		pauseMarshal(&run, providerCheckPause(t, t.EscalationReason))
		if err := s.save(ctx, runID, run, rev); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

// taskStoppedByProviderCheck reports whether err is the refusal of a task that
// was already stopped for its provider's check: the caller moves on.
func taskStoppedByProviderCheck(err error) bool {
	var unchecked *ProviderNotCheckedError
	return errors.As(err, &unchecked) && unchecked.TaskPaused
}
