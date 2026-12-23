package app

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/usage"
)

var errAgyGroupLimit = errors.New("agy has no quota left for the selected model group")

func (r *Runtime) agyQuota(now time.Time) usage.Quota {
	if r == nil {
		return usage.Quota{}
	}
	if polling := r.pollingService.Load(); polling != nil {
		if q, ok := usage.DispatchQuota(polling.Quotas(), "agy"); ok {
			return q
		}
	}
	q, _ := usage.CachedAgy(now, usage.AgySeenGroupsFile())
	return q
}

func agyGroupHealthKey(family string) string {
	return "agy quota group " + family
}

// agyModelCooling covers a limit reported by the CLI before the next quota
// poll. A group hit applies to every model drawing from that group.
func agyModelCooling(q usage.Quota, model string, now time.Time) bool {
	family := q.AgyFamily(model)
	_, limited := providerHealth.Cooling(agyGroupHealthKey(family), now)
	return family != "" && limited
}

func (r *Runtime) markAgyGroupLimit(model, reason string, now, until time.Time) bool {
	family := r.agyQuota(now).AgyFamily(model)
	if family == "" {
		return false
	}
	providerHealth.Mark(agyGroupHealthKey(family), reason, until)
	r.workerQuotaFinished("agy")
	return true
}

func agyModelAvailable(q usage.Quota, id string, now time.Time) bool {
	offered, listed := q.FamilyOffered(id)
	return q.Reason != usage.ReasonNotSignedIn && (!listed || offered) &&
		!agyModelCooling(q, id, now) && !q.OutOfLimit(id, now)
}

// agyQuotaModel keeps the preferred model until its group is spent. A
// replacement must be offered and have measured room. Governed worker
// callers supply their verified alternatives.
func (r *Runtime) agyQuotaModel(preferred string, candidates []string, now time.Time) (string, bool) {
	q := r.agyQuota(now)
	model := usage.UsedModel("agy", preferred)
	_, cooling := providerHealth.Cooling("agy", now)
	cooldownAllows := func(id string) bool {
		since := providerHealth.MarkedAt("agy")
		if !cooling || usage.FamilyRoomAfter(q, id, since, now) {
			return true
		}
		// The Board may have a newer reading than the cached report.
		if r != nil {
			if read := r.modelRoomSince.Load(); read != nil {
				return (*read)("agy", id, since)
			}
		}
		return false
	}
	available := func(id string) bool {
		return agyModelAvailable(q, id, now) && cooldownAllows(id)
	}
	offered := usage.AgyOfferedModels(now)
	if available(model) {
		if preferred != "" || len(offered) == 0 || !q.Known || candidates != nil {
			return preferred, true
		}
		if slices.Contains(offered, model) {
			return model, true
		}
	}
	if q.Stale || !q.AsOf.IsZero() && now.Sub(q.AsOf) >= usage.FreshFor {
		return "", false
	}
	if candidates == nil {
		candidates = offered
	}
	best, bestRank := "", -1
	for _, id := range candidates {
		if len(offered) > 0 && !slices.Contains(offered, id) || !available(id) || ownerOnlyModel(id) {
			continue
		}
		win, known := q.ModelBindingAt(id, now)
		if !known || win.LeftPercent <= 0 {
			continue
		}
		// Prefer Opus, then Sonnet over other models when Claude and GPT
		// have room. Within either model use the offered high variant first.
		rank := 0
		switch {
		case strings.HasPrefix(id, "claude-opus-"):
			rank = 4
		case strings.HasPrefix(id, "claude-sonnet-"):
			rank = 2
		}
		if strings.HasSuffix(id, "-high") {
			rank++
		}
		if q.AgyFamily(id) == q.AgyFamily(model) {
			rank += 10
		}
		if rank > bestRank {
			best, bestRank = id, rank
		}
	}
	return best, best != ""
}

func (r *Runtime) agyWorkerDispatch(t marshal.Task, admission providerDispatch, candidates []string, now time.Time) (providerDispatch, bool) {
	if r == nil || providerHealthKey(t.Worker) != "agy" {
		return admission, true
	}
	if choice := t.WorkerChoiceFor(t.Worker); choice != nil && choice.ModelArg != "" && !choice.ByDefault {
		candidates = []string{} // A task-specific selector is binding.
	}
	selected, ok := r.agyQuotaModel(admission.model, candidates, now)
	if !ok {
		return admission, false
	}
	if selected != admission.model {
		q, preferred := r.agyQuota(now), usage.UsedModel("agy", admission.model)
		if _, cooling := providerHealth.Cooling("agy", now); selected != preferred && (cooling || agyModelCooling(q, preferred, now) || q.OutOfLimit(preferred, now)) {
			admission.spent = preferred
		}
		admission.model, admission.choice = selected, nil
	}
	return admission, true
}

func (r *Runtime) rememberAgyLimit(model, reason, limitText string) bool {
	now := time.Now()
	wait, parsed := parseCooldownFound(limitText, now)
	if !parsed {
		wait = providerLimitWindow
	}
	return r.markAgyGroupLimit(model, redactWorkerDiagnostic(reason), now, now.Add(wait))
}

func (r *Runtime) agyRoleHasRoom() bool {
	_, ok := r.agyQuotaModel("", nil, time.Now())
	return ok
}
