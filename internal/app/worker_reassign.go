package app

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/sessionmcp"
)

// workerFallbackOrder is the provider order a task falls back to when its
// planned worker has no current verified harness.
var workerFallbackOrder = providerFallbackOrder

// nextVerifiedWorker returns the first provider in order, other than failed,
// that verified accepts; "" when none does.
func nextVerifiedWorker(order []string, failed string, verified func(string) bool) string {
	for _, candidate := range order {
		if candidate != failed && verified(candidate) {
			return candidate
		}
	}
	return ""
}

// reassignDraftWorkers moves every governed draft task whose worker verified
// rejects to the next verified provider, reporting each move through record
// before it is made. A task with no verified alternative keeps its worker.
func reassignDraftWorkers(draft *MarshalDraft, verified func(string) bool, record func(task, from, to string) error) error {
	known := map[string]bool{}
	check := func(provider string) bool {
		ok, seen := known[provider]
		if !seen {
			ok = verified(provider)
			known[provider] = ok
		}
		return ok
	}
	for i, task := range draft.Tasks {
		provider := reassignProviderName(task.Worker)
		if provider == "" || task.HasOwnerWorker() || task.Mode != "governed" || check(provider) {
			continue
		}
		replacement := nextVerifiedWorker(workerFallbackOrder, provider, check)
		if replacement == "" {
			continue
		}
		if err := record(task.PlanTaskID, provider, replacement); err != nil {
			return err
		}
		draft.Tasks[i].Worker = replacement
	}
	return nil
}

// reassignLimitedDraftWorkers moves every draft task whose worker is known
// to have no limit left to the first provider in workerFallbackOrder that
// has limit left and usable accepts, reporting each move through record
// before it is made. With no such provider the task keeps its worker and
// the dispatch-time failover decides.
func reassignLimitedDraftWorkers(draft *MarshalDraft, out, usable func(string) bool, record func(task, from, to string) error) error {
	for i, task := range draft.Tasks {
		provider := reassignProviderName(task.Worker)
		if provider == "" || task.HasOwnerWorker() || !out(provider) {
			continue
		}
		replacement := ""
		for _, candidate := range workerFallbackOrder {
			if candidate != provider && !out(candidate) && usable(candidate) {
				replacement = candidate
				break
			}
		}
		if replacement == "" {
			continue
		}
		if err := record(task.PlanTaskID, provider, replacement); err != nil {
			return err
		}
		draft.Tasks[i].Worker = replacement
	}
	return nil
}

// providerLimitWindow is how long a provider stays skipped after it reported
// its own quota or rate limit; a later successful verification clears it.
const providerLimitWindow = time.Hour

// noteProviderLimit records that provider reported its own quota or rate
// limit; it returns false when the text names no such limit.
func (r *Runtime) noteProviderLimit(provider, text string) bool {
	reason := providerLimitReason([]byte(text))
	if r == nil || provider == "" || reason == "" {
		return false
	}
	now := time.Now()
	window, parsed := parseCooldownFound(providerLimitText(text), now)
	if !parsed {
		window = providerLimitWindow
	}
	providerHealth.Mark(provider, reason, now.Add(window))
	return true
}

// providerLimited reports a provider that recently reported its own quota or
// rate limit, with that provider's message.
func (r *Runtime) providerLimited(provider string) (string, bool) {
	if r == nil {
		return "", false
	}
	return providerHealth.Cooling(provider, time.Now())
}

// roleProviders lists the installed providers a review or verification role
// may use; in the private edition a recently limited provider is left out
// while another remains.
func (r *Runtime) roleProviders() []string {
	var installed []string
	for _, provider := range installedMarshalProviders() {
		// A review or verify turn needs the Marshal MCP server on its CLI.
		if sessionmcp.MarshalProvider(provider) {
			installed = append(installed, provider)
		}
	}
	if !providerLimitFallback {
		return installed
	}
	var available []string
	for _, provider := range installed {
		if _, limited := r.providerLimited(provider); !limited {
			available = append(available, provider)
		}
	}
	if len(available) == 0 {
		return installed
	}
	return available
}

func (r *Runtime) clearProviderLimit(provider string) {
	if r != nil {
		providerHealth.Clear(provider)
	}
}

// providerLimitPattern recognises a provider's own quota or rate-limit
// message in its output.
var providerLimitPattern = regexp.MustCompile(`(?i)free messages|quota|rate[ -]?limit|usage limit|limit reached|limit exceeded|too many requests|\b429\b|out of credits|insufficient credits|resets? at`)

// providerLimitReason returns the provider's own quota or rate-limit line
// from its output, bounded, or "" when it reported none. It lets a failed
// verification say "You've used today's free messages" instead of a generic
// "did not produce the exact reply". JSON events are read through
// providerLimitText: only a refused rate_limit_event, an error result or an
// error message counts, never an informational event or a raw JSON line.
func providerLimitReason(outputs ...[]byte) string {
	for _, output := range outputs {
		if isProviderAuthFailure(string(output)) {
			return ""
		}
	}
	for _, output := range outputs {
		for _, line := range strings.Split(providerLimitText(string(output)), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || !providerLimitPattern.MatchString(line) {
				continue
			}
			if len(line) > 300 {
				line = line[:300]
			}
			return line
		}
	}
	return ""
}

// reassignProviderName is the canonical provider name for fallback order.
func reassignProviderName(worker string) string {
	name := strings.ToLower(strings.TrimSpace(worker))
	if name == "antigravity" {
		return "agy"
	}
	return name
}

var errIndependentVerifierUnavailable = errors.New("marshal: independent verifier unavailable")

// independentVerifierProvider picks the provider for the final check. It
// runs in a fresh session of its own, so it need not differ from the
// workers': a provider that did none of the run's tasks is preferred, and
// otherwise a worker's provider checks the work in a new session. Only a
// provider that is not installed, cannot reach Marshal's tools, is limited,
// or without native identity support is excluded; every exclusion is
// kept so a paused run says exactly what must change.
func (r *Runtime) independentVerifierProvider(run marshal.Run) (string, error) {
	provider, _, err := r.independentVerifierChoice(run)
	return provider, err
}

// independentVerifierChoice is independentVerifierProvider that also
// reports whether the chosen provider did some of the run's tasks.
func (r *Runtime) independentVerifierChoice(run marshal.Run) (provider string, workerProvider bool, err error) {
	return r.independentVerifierChoiceExcluding(run, nil)
}

// independentVerifierChoiceExcluding also leaves out the providers that
// already failed to produce a verdict for this run (unusable reports why),
// unless final-provider names one of them: the owner's explicit choice is
// honoured and tried again.
func (r *Runtime) independentVerifierChoiceExcluding(run marshal.Run, unusable func(string) (string, bool)) (provider string, workerProvider bool, err error) {
	installed := installedMarshalProviders()
	var workers, available, excluded []string
	for _, task := range run.Tasks {
		workers = append(workers, task.Worker)
	}
	for _, candidate := range MarshalProviders() {
		unavailable := ""
		if reason, limited := r.providerLimited(candidate); limited {
			unavailable = "limited: " + reason
		}
		if unusable != nil && unavailable == "" && run.EffectiveReviewPolicy().Effective().FinalProvider != candidate {
			if reason, bad := unusable(candidate); bad {
				unavailable = "cannot check: " + reason
			}
		}
		reasons := marshal.FinalCheckerGaps(candidate, slices.Contains(installed, candidate), !run.Settings.ProviderEnabled(candidate), unavailable, run.EffectiveReviewPolicy())
		if len(reasons) != 0 {
			excluded = append(excluded, candidate+": "+strings.Join(reasons, ", "))
		} else {
			available = append(available, candidate)
		}
	}
	if len(available) == 0 {
		return "", false, fmt.Errorf("%w; no configured provider is installed, MCP-capable, not limited and supports native model identity; excluded providers: %s", errIndependentVerifierUnavailable, strings.Join(excluded, "; "))
	}
	for _, candidate := range available {
		if !sameProviderAsWorker(candidate, workers...) {
			return candidate, false, nil
		}
	}
	return available[0], true, nil
}

// enabledRoleProviders is roleProviders without any provider the owner has
// disabled in the project's current settings. It reads the settings at each
// call, so a change takes effect for the next review of the same run.
func (r *Runtime) enabledRoleProviders(ctx context.Context, s *MarshalService) []string {
	policy := s.projectSettingsSnapshot(ctx, marshal.DefaultSettings())
	var out []string
	var refused []string
	for _, provider := range r.roleProviders() {
		if policy.ProviderEnabled(provider) {
			if _, bad := machineCheckFailure(provider); bad {
				refused = append(refused, provider)
				continue
			}
			out = append(out, provider)
		}
	}
	if len(out) == 0 {
		// Nothing else is left: a refused provider is tried again rather than
		// leaving the review with no reviewer at all.
		return refused
	}
	return out
}

var reviewModelRejection = regexp.MustCompile(`(?i)\b(?:unsupported model|(?:invalid|unsupported)_model|model_(?:not_found|not_supported)|model(?: [^\r\n]{1,100})? (?:not supported|not available|not found|does not exist))\b`)

// reviewLaunchAuthFailure reports whether err is the review CLI's own failure
// to authenticate: its launch error and stderr only. The reviewer's findings
// and stdout are never read.
func reviewLaunchAuthFailure(err error) bool {
	var launch *cliLaunchFailure
	if !errors.As(err, &launch) {
		return false
	}
	code := 0
	var exit *exec.ExitError
	if errors.As(launch.cause, &exit) {
		code = exit.ExitCode()
	}
	return isProviderAuthFailure(cliOwnFailureText(launch.cause, code, launch.stderr))
}

// reviewProviderFault recognizes provider failures to run a review and
// returns a short reason for the fallback.
func (r *Runtime) reviewProviderFault(provider string, err error) (string, bool) {
	if err == nil || errors.Is(err, context.Canceled) {
		return "", false
	}
	text := err.Error()
	lower := strings.ToLower(text)
	switch {
	case reviewLaunchAuthFailure(err):
		r.NoteProviderAuthFailure(provider)
		return "authentication required", true
	case reviewModelRejection.MatchString(text):
		return "model not supported by this account", true
	case r.noteProviderLimit(provider, text):
		return "quota or rate limit", true
	case errors.Is(err, exec.ErrNotFound) || strings.Contains(lower, "executable file not found") || strings.Contains(lower, "not installed") || strings.Contains(lower, "command not found"):
		return "not installed", true
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(lower, "timed out") || strings.Contains(lower, "deadline exceeded"):
		return "timed out", true
	case strings.Contains(lower, "service unavailable") || strings.Contains(lower, "provider unavailable") || strings.Contains(lower, "overloaded") || strings.Contains(lower, "connection refused"):
		return "provider unavailable", true
	}
	return "", false
}

// crossReviewFailover runs an independent cross-review turn on the best
// reviewer provider. When that turn fails for a provider-side reason, in the
// private edition, the review moves to another provider that is enabled, is
// not the task's worker's and has not failed yet, and the move is recorded.
// A turn that returns a review, whatever its verdict, is returned as is; with
// no eligible alternative the original failure is returned.
func (r *Runtime) crossReviewFailover(ctx context.Context, s *MarshalService, marshalProvider string, task marshal.Task, handin marshal.HandIn, turn func(provider string) (marshal.Review, error)) (marshal.Review, string, error) {
	tried := []string{handin.Provider}
	var lastErr error
	var failedProvider, failureReason string
	for {
		provider, err := crossReviewProvider(r.enabledRoleProviders(ctx, s), tried, marshalProvider, task.PlanTaskID)
		if err != nil {
			return marshal.Review{}, provider, err
		}
		if lastErr != nil {
			if slices.Contains(tried, provider) {
				return marshal.Review{}, provider, fmt.Errorf("%w; no other reviewer provider is eligible for task %s", lastErr, task.PlanTaskID)
			}
			if s != nil {
				s.noteReviewMoved(task.PlanTaskID, providerHealthKey(failedProvider), ProviderDisplayName(provider), failureReason)
			}
			if r.store != nil {
				if id, idErr := model.NewID("EVENT-"); idErr == nil {
					_, _ = r.store.Append(ctx, events.Event{ID: id, Type: events.EventTypePolicyAllowed, Subject: "marshal-runtime", At: time.Now().UTC(), Data: map[string]any{
						"decision": "cross-review moved off an unavailable provider", "role": "cross-review", "task": task.PlanTaskID, "from": failedProvider, "reason": failureReason,
						"decided_by": "marshal-runtime", "source": "marshal",
					}})
				}
			}
		}
		review, err := turn(provider)
		if err == nil && r != nil {
			r.noteProviderSessionSucceeded(provider)
		}
		if err == nil || !providerLimitFallback || r == nil || ctx.Err() != nil || slices.Contains(tried, provider) {
			return review, provider, err
		}
		reason, machine, fault := r.checkerFault(provider, err)
		if fault && machine {
			noteMachineCheckFailure(provider, reason)
		}
		if !fault {
			return review, provider, err
		}
		tried = append(tried, provider)
		lastErr, failedProvider, failureReason = err, provider, reason
	}
}

// noteReviewMoved says in Activity, important words first, that the review of
// a task moved to another provider and why, and tells the Marshal chat once
// so it can tell the person.
func (s *MarshalService) noteReviewMoved(task, from, to, reason string) {
	if s.RecordActivity != nil {
		s.RecordActivity(ReviewMovedActivity(task, from, to, reason))
	}
	if s.TellPlanner != nil {
		s.TellPlanner("The review of task " + task + " moved from " + from + " to " + to + " because " + from + " could not review (" + reason + "); the review is still independent, in a fresh session. If the person asks about the review, say so in one line.")
	}
}

// ReviewMovedActivity is the Activity line of a review moved to another
// provider: what moved and where first, the reason last, so a cut line still
// says what happened.
func ReviewMovedActivity(task, from, to, reason string) string {
	return "Moved the review of task " + task + " to " + to + ": " + from + " could not review (" + reason + ")."
}

// FinalCheckMovedActivity is the Activity line of a final check moved to
// another provider, in the same order.
func FinalCheckMovedActivity(from, to, reason string) string {
	return "Moved the final check to " + to + ": " + from + " could not do it (" + reason + ")."
}

// noteFinalCheckMoved is noteReviewMoved for the final check.
func (s *MarshalService) noteFinalCheckMoved(from, to, reason string) {
	if s.RecordActivity != nil {
		s.RecordActivity(FinalCheckMovedActivity(from, to, reason))
	}
	if s.TellPlanner != nil {
		s.TellPlanner("The final check moved from " + from + " to " + to + " because " + from + " could not do it (" + reason + "); it still runs in a fresh session. If the person asks about it, say so in one line.")
	}
}
