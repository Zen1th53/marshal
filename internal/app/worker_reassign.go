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

func (r *Runtime) clearProviderLimit(provider string) {
	if r != nil {
		providerHealth.Clear(provider)
	}
}

// providerLimitPattern recognises a provider's own quota or rate-limit
// message in its output.
var providerLimitPattern = regexp.MustCompile(`(?i)free messages|quota|rate[ -]?limit|usage limit|hit your [^.]*limit|limit reached|limit exceeded|too many requests|\b429\b|out of credits|insufficient credits|resets? at`)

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
	s := r.Marshal()
	if s == nil {
		return "", false, errIndependentVerifierUnavailable
	}
	provider, _, workerProvider, err = s.independentVerifierModel(context.Background(), run, unusable)
	return
}

func (s *MarshalService) independentVerifierModel(ctx context.Context, run marshal.Run, unusable func(string) (string, bool)) (string, string, bool, error) {
	selection := roleSelection{service: s, role: "final checker"}
	provider, id, worker, err := s.chooseVerifier(ctx, run, unusable, &selection)
	var stopped *LimitAskError
	if err != nil && selection.failures == nil && !errors.As(err, &stopped) {
		selection.recheck(ctx, run.Settings)
		return s.chooseVerifier(ctx, run, unusable, &selection)
	}
	return provider, id, worker, err
}

func (s *MarshalService) chooseVerifier(ctx context.Context, run marshal.Run, unusable func(string) (string, bool), selection *roleSelection) (string, string, bool, error) {
	r := s.runtime
	installed := installedMarshalProviders()
	limited := map[string]string{} // left out only by a limit, with the model it is about
	spentModels := map[string]string{}
	var workers, available, excluded []string
	models := map[string]string{}
	for _, task := range run.Tasks {
		workers = append(workers, task.Worker)
	}
	for _, candidate := range MarshalProviders() {
		unavailable := ""
		if candidate == "agy" {
			if run.Settings.ProviderEnabled(candidate) && !r.agyRoleHasRoom() {
				unavailable = errAgyGroupLimit.Error()
			}
		} else if reason, limited := r.providerLimited(candidate); limited {
			unavailable = "limited: " + reason
		}
		atLimit := unavailable != "" && r.reviewRoomError(candidate, "").limit
		if unusable != nil && run.EffectiveReviewPolicy().Effective().FinalProvider != candidate {
			if reason, bad := unusable(candidate); bad {
				atLimit = false
				if unavailable == "" {
					unavailable = "cannot check: " + reason
				}
			}
		}
		reasons := marshal.FinalCheckerGaps(candidate, slices.Contains(installed, candidate), !run.Settings.ProviderEnabled(candidate), unavailable, run.EffectiveReviewPolicy())
		if len(reasons) == 0 {
			explicit := s.knowledgeRoleCLI(candidate, s.Repository).ownerTurnModel(ctx)
			watched, note := watchModelLimit(ctx)
			id, err := selection.selectModel(watched, run.Settings, candidate, explicit, "", nil)
			if spent := note.left(candidate, id); spent != "" {
				spentModels[candidate] = spent
				if err != nil {
					limited[candidate] = spent
				}
			}
			var noModel *roleModelError
			switch {
			case errors.As(err, &noModel):
				reasons = append(reasons, noModel.detail)
			case err != nil:
				reasons = append(reasons, reviewErrorText(err))
			default:
				models[candidate] = id
			}
		} else if atLimit && len(marshal.FinalCheckerGaps(candidate, slices.Contains(installed, candidate), !run.Settings.ProviderEnabled(candidate), "", run.EffectiveReviewPolicy())) == 0 {
			limited[candidate] = ""
		}
		if len(reasons) != 0 {
			excluded = append(excluded, candidate+": "+strings.Join(reasons, ", "))
		} else {
			available = append(available, candidate)
		}
	}
	first := func(from []string) (string, bool) {
		for _, candidate := range from {
			if !sameProviderAsWorker(candidate, workers...) {
				return candidate, false
			}
		}
		return from[0], true
	}
	chosen, workerProvider := "", false
	if len(available) > 0 {
		chosen, workerProvider = first(available)
	}
	// The checker that would be first if limits did not count.
	wanted := chosen
	if len(limited) > 0 {
		wanted, _ = first(slices.DeleteFunc(MarshalProviders(), func(p string) bool {
			_, out := limited[p]
			return !out && !slices.Contains(available, p)
		}))
	}
	if manualLimitAsk(run) {
		if answer := limitMoveAnswered(run.LimitAsk, false); answer != nil && slices.Contains(available, answer.To) &&
			(spentModels[answer.To] == "" || answer.ToModel == models[answer.To]) {
			return answer.To, models[answer.To], sameProviderAsWorker(answer.To, workers...), nil
		}
		ask := marshal.LimitAsk{Stage: "check", From: wanted}
		if spent, out := limited[wanted]; out && wanted != "" {
			ask.FromModel, ask.To = spent, chosen
		} else if spent := spentModels[wanted]; spent != "" {
			ask.FromModel, ask.To, ask.ToModel = spent, wanted, models[wanted]
		} else {
			wanted = ""
		}
		if wanted != "" {
			ask.ResetAt = s.limitReset(ask.From, ask.FromModel, time.Now())
			return "", "", false, &LimitAskError{Ask: ask}
		}
	}
	if chosen == "" {
		return "", "", false, errors.Join(errIndependentVerifierUnavailable, &roleModelError{role: "final checker", detail: strings.Join(excluded, "; ")})
	}
	if step := (marshal.LimitAsk{}).Step(""); wanted != chosen {
		s.noteProviderMoved(marshalRunID(run), wanted, chosen, step)
	} else if spent := spentModels[chosen]; spent != "" {
		s.noteModelMoved(marshalRunID(run), chosen, spent, models[chosen], step)
	}
	return chosen, models[chosen], workerProvider, nil
}

// reviewSettings fails closed when project settings cannot be read.
func (s *MarshalService) reviewSettings(ctx context.Context) (marshal.Settings, error) {
	if s == nil || s.Store == nil || s.ProjectID == "" {
		return marshal.DefaultSettings(), nil
	}
	rec, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	return rec.Value, err
}

func (r *Runtime) reviewProviderHasRoom(provider, modelID string) bool {
	if _, limited := r.providerLimited(provider); provider != "agy" && limited {
		return false
	}
	if _, failed := machineCheckFailure(provider); failed {
		return false
	}
	if r == nil {
		return true
	}
	if r.ProviderCheckSnapshot(provider).Auth.Status == AuthStatusNotSignedIn {
		return false
	}
	if provider == "agy" {
		if modelID == "" {
			// The offered catalog supplies the exact model after provider admission.
			return r.agyRoleHasRoom()
		}
		_, ok := r.agyQuotaModel(modelID, []string{}, time.Now())
		return ok
	}
	if modelID != "" {
		if quota := r.modelQuotaLeft.Load(); quota != nil {
			left, known, scoped := (*quota)(provider, modelID)
			if known || scoped {
				return !known || left > 0
			}
		}
	}
	if quota := r.quotaLeft.Load(); quota != nil {
		left, known := (*quota)(provider)
		return !known || left > 0
	}
	return true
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
	case errors.Is(err, errAgyGroupLimit):
		return "quota or rate limit", true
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

// crossReviewFailover routes either hand-in review role. A specific provider
// is a pin. Automatic runs can move to another eligible provider after a
// provider-side error. A requested review leaves that choice to the owner.
func (r *Runtime) crossReviewFailover(ctx context.Context, s *MarshalService, preferredOther string, task marshal.Task, handin marshal.HandIn, turn func(provider string) (marshal.Review, error)) (marshal.Review, string, error) {
	return r.routeHandInReview(ctx, s, preferredOther, "reviewer", task, handin, nil, func(provider, _ string) (marshal.Review, error) {
		return turn(provider)
	})
}

func (r *Runtime) routeHandInReview(ctx context.Context, s *MarshalService, preferredOther, role string, task marshal.Task, handin marshal.HandIn, selection *roleSelection, turn func(string, string) (marshal.Review, error)) (marshal.Review, string, error) {
	var tried []string
	var lastErr error
	var failedProvider, failureReason string
	var spentReviewers []string // the tried providers whose review ended at their limit
	worker := marshal.WorkerProviderID(firstNonEmpty(handin.Provider, firstNonEmpty(handin.Worker, task.Worker)))
	for {
		settings, err := s.reviewSettings(ctx)
		if err != nil {
			return marshal.Review{}, "", err
		}
		pin := reviewProviderPin(ctx, settings)
		var eligible []string
		models := map[string]string{}
		limited := map[string]*reviewStartError{} // the enabled providers left out only by their limit
		spentModels := map[string]string{}
		var blocked *reviewStartError
		var reasons []string
		var atLimit bool    // a provider's strong models are all at their limit
		var until time.Time // the earliest reset of those
		if selection != nil && lastErr != nil {
			reasons = append(reasons, failedProvider+": "+reviewErrorText(lastErr))
		}
		for _, provider := range handInReviewProviders {
			if pin != "any" && pin != provider || slices.Contains(tried, provider) {
				continue
			}
			refusal := r.reviewAdmission(settings, provider, "")
			if refusal != nil && refusal.limit {
				limited[provider] = refusal
			}
			if refusal == nil {
				if selection != nil {
					explicit := s.knowledgeRoleCLI(provider, s.Repository).ownerTurnModel(ctx)
					watched, note := watchModelLimit(ctx)
					id, err := selection.selectModel(watched, settings, provider, explicit, "", nil)
					if spent := note.left(provider, id); spent != "" {
						spentModels[provider] = spent
						if err != nil {
							limited[provider] = s.reviewModelLimit(provider, spent, "")
						}
					}
					if err != nil {
						var noModel *roleModelError
						if errors.As(err, &noModel) {
							reasons = append(reasons, noModel.detail)
							if noModel.limited {
								atLimit, until = true, earlierReset(until, noModel.until)
							}
						} else {
							reasons = append(reasons, provider+": "+reviewErrorText(err))
						}
						continue
					}
					models[provider] = id
				}
				eligible = append(eligible, provider)
			} else if selection != nil && settings.ProviderEnabled(provider) && r.ProviderCheckSnapshot(provider).Auth.Status == AuthStatusNotSignedIn {
				reasons = append(reasons, provider+" is not signed in")
			} else if pin == provider {
				blocked = refusal
				reasons = append(reasons, refusal.Error())
			} else if selection != nil || requestedReview(ctx) && settings.ProviderEnabled(provider) {
				blocked = refusal
				reasons = append(reasons, refusal.Error())
			}
		}
		if len(eligible) == 0 {
			if selection != nil && selection.failures == nil {
				selection.recheck(ctx, settings)
				continue
			}
			if refusal := wantedReviewer(eligible, limited, worker, preferredOther, task.PlanTaskID); refusal != nil && requestedReview(ctx) {
				if len(reasons) > 1 {
					// No other provider can review either: say why.
					refusal.wait.Reason = redactWorkerDiagnostic(strings.Join(reasons, " · "))
				}
				return marshal.Review{}, refusal.wait.Provider, refusal
			}
			if selection != nil && len(reasons) > 0 {
				cause := &roleModelError{role: role, detail: strings.Join(reasons, "; "), taskID: task.PlanTaskID, limited: atLimit || len(limited)+len(spentReviewers) > 0, until: until}
				for _, refusal := range limited {
					cause.until = earlierReset(cause.until, refusal.wait.ResetAt)
				}
				for _, provider := range spentReviewers {
					cause.until = earlierReset(cause.until, s.limitReset(provider, "", time.Now()))
				}
				if requestedReview(ctx) {
					return marshal.Review{}, pin, reviewUnavailable(pin, cause.Error(), time.Time{}, cause)
				}
				return marshal.Review{}, pin, cause
			}
			if lastErr != nil {
				return marshal.Review{}, failedProvider, fmt.Errorf("%w; no other reviewer provider is eligible for task %s", lastErr, task.PlanTaskID)
			}
			if requestedReview(ctx) {
				switch {
				case len(reasons) > 1:
					blocked = reviewUnavailable(pin, strings.Join(reasons, " · "), time.Time{}, model.ErrUnavailable)
				case blocked == nil:
					blocked = reviewUnavailable(pin, "all review providers are switched off in project settings", time.Time{}, model.ErrUnavailable)
				}
				return marshal.Review{}, blocked.wait.Provider, blocked
			}
			return marshal.Review{}, "", fmt.Errorf("review-provider %s: no enabled and available provider with room to review task %s", pin, task.PlanTaskID)
		}
		provider, _ := crossReviewProvider(eligible, []string{worker}, preferredOther, task.PlanTaskID)
		if refusal := wantedReviewer(eligible, limited, worker, preferredOther, task.PlanTaskID); refusal != nil && lastErr == nil {
			if requestedReview(ctx) {
				return marshal.Review{}, refusal.wait.Provider, refusal
			}
			if s != nil {
				s.noteReviewMoved(task.PlanTaskID, ProviderDisplayName(refusal.wait.Provider), ProviderDisplayName(provider), "no limit left")
			}
		}
		if spent := spentModels[provider]; spent != "" {
			if requestedReview(ctx) {
				answer := limitMoveAnswered(task.LimitAsk, false)
				if answer == nil || !answer.SameProvider() || answer.ToModel != models[provider] {
					return marshal.Review{}, provider, s.reviewModelLimit(provider, spent, models[provider])
				}
			} else {
				s.noteModelMoved(task.Branch, provider, spent, models[provider], marshal.LimitAsk{Stage: "review"}.Step(task.PlanTaskID))
			}
		}
		if lastErr != nil && s != nil {
			s.noteReviewMoved(task.PlanTaskID, providerHealthKey(failedProvider), ProviderDisplayName(provider), failureReason)
			if s.Store != nil {
				if id, idErr := model.NewID("EVENT-"); idErr == nil {
					_, _ = s.Store.Append(ctx, events.Event{ID: id, Type: events.EventTypePolicyAllowed, Subject: "marshal-runtime", At: time.Now().UTC(), Data: map[string]any{
						"decision": "review moved off an unavailable provider", "role": "review", "task": task.PlanTaskID, "from": failedProvider, "to": provider, "reason": failureReason,
						"decided_by": "marshal-runtime", "source": "marshal",
					}})
				}
			}
		}
		review, err := turn(provider, models[provider])
		if err == nil {
			if r != nil {
				r.noteProviderSessionSucceeded(provider)
			}
			return review, provider, nil
		}
		if errors.Is(context.Cause(ctx), errReviewStoppedByOwner) {
			return review, provider, err // its end says nothing about the provider
		}
		reason, machine, fault := r.checkerFault(provider, err)
		if machine {
			noteMachineCheckFailure(provider, reason)
		}
		unavailable := errors.Is(err, model.ErrUnavailable)
		if requestedReview(ctx) && ctx.Err() == nil && !errors.Is(err, context.Canceled) {
			var refusal *reviewStartError
			if errors.As(err, &refusal) {
				return review, provider, refusal
			}
			if reason == "quota or rate limit" || errors.Is(err, errAgyGroupLimit) {
				refusal = r.reviewRoomError(provider, "")
				refusal.cause, refusal.limit = err, true
				return review, provider, refusal
			}
			return review, provider, reviewUnavailable(provider, "could not run: "+reviewErrorText(err), time.Time{}, err)
		}
		if pin != "any" && selection != nil && ctx.Err() == nil && (reason == "quota or rate limit" || limitRefusal(err)) {
			return review, provider, &roleModelError{role: role, detail: provider + ": " + reviewErrorText(err), taskID: task.PlanTaskID, limited: true, until: s.limitReset(provider, "", time.Now())}
		}
		if pin != "any" || ctx.Err() != nil || !providerLimitFallback && !unavailable {
			return review, provider, err
		}
		if unavailable {
			reason, fault = err.Error(), true
		}
		if !fault {
			return review, provider, err
		}
		if reason == "quota or rate limit" || limitRefusal(err) {
			spentReviewers = append(spentReviewers, provider)
		}
		tried = append(tried, provider)
		lastErr, failedProvider, failureReason = err, provider, reason
	}
}

// wantedReviewer is the refusal of the provider that would review if limits did
// not count, nil when that provider can review.
func wantedReviewer(eligible []string, limited map[string]*reviewStartError, worker, preferredOther, taskID string) *reviewStartError {
	if len(limited) == 0 {
		return nil
	}
	var all []string
	for _, provider := range handInReviewProviders {
		if limited[provider] != nil || slices.Contains(eligible, provider) {
			all = append(all, provider)
		}
	}
	provider, _ := crossReviewProvider(all, []string{worker}, preferredOther, taskID)
	return limited[provider]
}

// reviewModelLimit refuses a requested review whose model has no limit left;
// to is the provider's next model, "" when it has none.
func (s *MarshalService) reviewModelLimit(provider, spent, to string) *reviewStartError {
	refusal := reviewUnavailable(provider, "no limit left for "+spent, s.limitReset(provider, spent, time.Now()), model.ErrUnavailable)
	refusal.limit, refusal.fromModel, refusal.toModel = true, spent, to
	return refusal
}

// noteReviewMoved says in Activity, important words first, that the review of
// a task moved to another provider and why, and tells the Marshal chat once
// so it can tell the person.
func (s *MarshalService) noteReviewMoved(task, from, to, reason string) {
	reason = redactWorkerDiagnostic(reason)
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
	reason = redactWorkerDiagnostic(reason)
	if s.RecordActivity != nil {
		s.RecordActivity(FinalCheckMovedActivity(from, to, reason))
	}
	if s.TellPlanner != nil {
		s.TellPlanner("The final check moved from " + from + " to " + to + " because " + from + " could not do it (" + reason + "); it still runs in a fresh session. If the person asks about it, say so in one line.")
	}
}
