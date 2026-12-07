package webboard

import (
	"net/http"
	"reflect"
	"sync/atomic"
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
