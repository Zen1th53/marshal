package webboard

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/usage"
)

// LimitsRefresh asks the provider limit readers for an explicit refresh
// (Codex’s app-server read). It returns the pending requests at once.
type LimitsRefresh func() []app.LimitRefresh

type limitsRefreshPointer struct{ atomic.Pointer[LimitsRefresh] }

// ConfigureLimitsRefresh enables the Team page's "Refresh limits" action.
func (s *Server) ConfigureLimitsRefresh(fn LimitsRefresh) { s.limitsRefresh.Store(&fn) }

// refreshLimitsAction is the action the Team page posts when it opens and
// when the owner presses Refresh limits. It changes nothing in the project;
// the readers it wakes keep their own limits (Codex: one app-server read per
// home every five minutes at most), so it needs no action token.
const refreshLimitsAction = "refresh-limits"

func (s *Server) serveLimitsRefresh(w http.ResponseWriter, q *http.Request, req actRequest) {
	if !reflect.DeepEqual(req, actRequest{Action: refreshLimitsAction}) {
		refuse(w, http.StatusBadRequest, "The action could not be read.")
		return
	}
	fn := s.limitsRefresh.Load()
	if fn == nil || *fn == nil {
		refuse(w, http.StatusNotFound, "This Board cannot refresh provider limits.")
		return
	}
	s.actMu.Lock()
	if s.ctx.Err() != nil || !s.authorized(q) {
		s.actMu.Unlock()
		refuse(w, http.StatusUnauthorized, "Reopen the Board to authenticate.")
		return
	}
	if s.actionsPaused() {
		s.actMu.Unlock()
		refuse(w, http.StatusForbidden, actionsPausedText)
		return
	}
	requests := (*fn)()
	s.actMu.Unlock()
	ctx, cancel := context.WithTimeout(q.Context(), actWait)
	defer cancel()
	writeJSON(w, http.StatusOK, Result{Status: "done", Text: limitsRefreshText(ctx, requests)})
}

func limitsRefreshText(ctx context.Context, requests []app.LimitRefresh) string {
	if len(requests) == 0 {
		return "There are no accounts that can refresh limits on demand."
	}
	lines := make([]string, 0, len(requests))
	for _, request := range requests {
		status := "limits refresh is queued or still running."
		select {
		case result := <-request.Result:
			cooldown, throttled := errors.AsType[*usage.CodexLimitsCooldown](result.Err)
			switch {
			case throttled:
				status = "throttled. Next read allowed " + cooldown.NextRead.Local().Format("Jan 2 15:04:05") + "."
			case errors.Is(result.Err, usage.ErrCodexLimitsBusy):
				status = "a limits read is already in progress."
			case result.Err != nil:
				status = "limits read failed."
			case result.Queued:
				status = "a limits read is already queued."
			case result.Changed:
				status = "limits read completed."
			default:
				status = "no limits read started."
			}
		case <-ctx.Done():
		}
		lines = append(lines, request.Label+": "+status)
	}
	return strings.Join(lines, " ")
}

// LimitLabels projects the same limits as the Web Board header for the
// architecture review picker, which is served on a separate local address.
func LimitLabels(snapshot []vm.ProviderLimits, now time.Time) map[string]string {
	accounts := make(map[string]vm.ProviderLimits)
	for _, quota := range snapshot {
		if current, ok := accounts[quota.Provider]; !ok || quota.Dispatch && !current.Dispatch {
			accounts[quota.Provider] = quota
		}
	}
	labels := make(map[string]string, len(accounts))
	for provider, quota := range accounts {
		stale := quota.Stale || quota.Err != "" || !quota.AsOf.IsZero() && now.Sub(quota.AsOf) >= usage.FreshFor
		words := "Limits unknown"
		for _, row := range quota.Rows {
			if row.PercentLeft < 0 && row.Source != "" {
				words = row.Source
				break
			}
		}
		bestPct := -1.0
		var bestReset time.Time
		var bestExpired bool
		for _, row := range quota.Rows {
			pct := float64(row.PercentLeft)
			if row.ExactLeft != nil {
				pct = *row.ExactLeft
			}
			if !(pct >= 0 && pct <= 100) {
				continue
			}
			expired := !row.ResetsAt.IsZero() && !row.ResetsAt.After(now)
			earlier := !row.ResetsAt.IsZero() && (bestReset.IsZero() || row.ResetsAt.Before(bestReset))
			if bestPct < 0 || bestExpired && !expired || bestExpired == expired && (pct < bestPct || pct == bestPct && earlier) {
				bestPct, bestReset, bestExpired = pct, row.ResetsAt, expired
			}
		}
		if bestPct >= 0 {
			words = (usage.Window{LeftPercent: bestPct}).LeftShown() + "% left"
		}
		if bestPct >= 0 && (stale || bestExpired) {
			words += " · Stale"
		}
		labels[provider] = words
	}
	return labels
}
