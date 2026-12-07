package webboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

type ArchitectureSource func(context.Context) (architectureworkspace.Snapshot, error)
type ArchitectureHistorySource func(context.Context, string, int64) (architectureworkspace.Snapshot, error)
type architectureSource struct {
	read    ArchitectureSource
	history ArchitectureHistorySource
}

func (s *Server) ConfigureArchitecture(source ArchitectureSource, history ...ArchitectureHistorySource) {
	var h ArchitectureHistorySource
	if len(history) > 0 {
		h = history[0]
	}
	s.architecture.Store(&architectureSource{source, h})
}
func (s *Server) serveArchitecture(w http.ResponseWriter, q *http.Request) {
	if origin := q.Header.Get("Origin"); origin != "" && !s.originAllowed(origin) {
		deny(w, http.StatusForbidden, "Open the Board from its own origin.")
		return
	}
	source := s.architecture.Load()
	if source == nil || source.read == nil {
		deny(w, http.StatusServiceUnavailable, "Architecture is unavailable for this Board.")
		return
	}
	var snapshot architectureworkspace.Snapshot
	var err error
	kind := q.URL.Query().Get("kind")
	if kind != "" {
		revision, parseErr := strconv.ParseInt(q.URL.Query().Get("revision"), 10, 64)
		if parseErr != nil || revision < 1 || (kind != "NOW" && kind != "THEN") || source.history == nil {
			deny(w, 400, "Invalid revision.")
			return
		}
		snapshot, err = source.history(q.Context(), kind, revision)
	} else {
		snapshot, err = source.read(q.Context())
	}
	if kind == "" && errors.Is(err, projectcontext.ErrReviewPending) {
		deny(w, http.StatusNotFound, "No architecture has been accepted yet.")
		return
	}
	if err != nil {
		deny(w, http.StatusServiceUnavailable, "The architecture could not be read.")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(snapshot)
}

type architecturePointer = atomic.Pointer[architectureSource]
