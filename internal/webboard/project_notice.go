package webboard

import (
	"context"
	"net/http"
	"reflect"
)

// ackProjectNotice is the action a page posts once it has shown
// Frame.ProjectNotice; Value is the notice's ID. It only ends the notice, so
// it needs no action token.
const ackProjectNotice = "ack-project-notice"

// ConfigureProjectNotice says how a shown notice is ended.
func (s *Server) ConfigureProjectNotice(shown func(ctx context.Context, id string) error) {
	s.projectNotice.Store(&shown)
}

func (s *Server) serveProjectNotice(w http.ResponseWriter, q *http.Request, req actRequest) {
	if req.Value == "" || !reflect.DeepEqual(req, actRequest{Action: ackProjectNotice, Value: req.Value}) {
		refuse(w, http.StatusBadRequest, "The notice could not be read.")
		return
	}
	shown := s.projectNotice.Load()
	if shown == nil {
		refuse(w, http.StatusNotFound, "This Board has no such notice.")
		return
	}
	if (*shown)(q.Context(), req.Value) != nil {
		refuse(w, http.StatusServiceUnavailable, "Marshal could not note that the notice was shown.")
		return
	}
	s.invalidateFrame()
	writeJSON(w, http.StatusOK, Result{Status: "done"})
}
