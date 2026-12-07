package webboard

import (
	"fmt"
	"net/http"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/usage"
)

// LimitsRefresh asks the provider limit readers for an explicit refresh
// (Codex's app-server read). It must return at once; the new figures reach
// the page with a later frame.
type LimitsRefresh func()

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
	(*fn)()
	s.actMu.Unlock()
	writeJSON(w, http.StatusOK, Result{Status: "done", Text: "Asked the providers for their limits."})
}

// LimitLabels projects the same limits as the Web Board header for the
// architecture review picker, which is served on a separate local address.
func LimitLabels(snapshot []vm.ProviderLimits, now time.Time) map[string]string {
	labels := make(map[string]string)
	type reading struct {
		pct            float64
		reset          time.Time
		expired, stale bool
	}
	best := make(map[string]reading)
	stale := make(map[string]bool)
	for _, quota := range snapshot {
		old := quota.Stale || quota.Err != "" || !quota.AsOf.IsZero() && now.Sub(quota.AsOf) >= usage.FreshFor
		stale[quota.Provider] = stale[quota.Provider] || old
		words := "Limits unknown"
		if quota.Provider == "opencode" {
			words = "Not exposed"
		}
		labels[quota.Provider] = words
		for _, row := range quota.Rows {
			pct := float64(row.PercentLeft)
			if row.ExactLeft != nil {
				pct = *row.ExactLeft
			}
			if !(pct >= 0 && pct <= 100) {
				continue
			}
			expired := !row.ResetsAt.IsZero() && !row.ResetsAt.After(now)
			next := reading{pct: pct, reset: row.ResetsAt, expired: expired, stale: old || expired}
			prev, ok := best[quota.Provider]
			earlier := !next.reset.IsZero() && (prev.reset.IsZero() || next.reset.Before(prev.reset))
			if !ok || prev.expired && !expired || prev.expired == expired && (pct < prev.pct || pct == prev.pct && earlier) {
				best[quota.Provider] = next
			}
		}
	}
	for provider, wording := range labels {
		old := stale[provider]
		if got, ok := best[provider]; ok {
			old = got.stale
			switch {
			case got.pct > 0 && got.pct < 0.05:
				wording = "<0.1% left"
			case got.pct < 10:
				wording = fmt.Sprintf("%.1f%% left", got.pct)
			default:
				wording = fmt.Sprintf("%d%% left", int(got.pct))
			}
		}
		if old {
			wording += " · Stale"
		}
		labels[provider] = wording
	}
	return labels
}
