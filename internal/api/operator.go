package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// NewOperatorServer exposes copied observations on a separate endpoint. No
// operator authority is granted until worker exclusion is enforceable by the
// host composition. Same-account filesystem permissions alone are insufficient.
func NewOperatorServer(runtime *app.Runtime, host control.Client) *Server {
	s := NewServer(runtime)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/operator/version", s.handle(func(ctx context.Context, _ *http.Request) (any, error) {
		return struct{ Version, ProjectID string }{"v1", runtime.ProjectID()}, nil
	}))
	mux.HandleFunc("GET /v1/operator/snapshot", s.handle(func(ctx context.Context, r *http.Request) (any, error) {
		if id := r.URL.Query().Get("run"); id != "" {
			return host.Snapshot(ctx, control.Run{ID: id})
		}
		return host.Snapshot(ctx, control.Runs{})
	}))
	mux.HandleFunc("GET /v1/operator/receipt/{id}", s.handle(func(ctx context.Context, r *http.Request) (any, error) { return host.Receipt(ctx, r.PathValue("id")) }))
	mux.HandleFunc("POST /v1/operator/submit", s.handle(func(context.Context, *http.Request) (any, error) {
		return nil, fmt.Errorf("%w: operator mutations disabled: worker credential exclusion is not proven", model.ErrPolicyDenied)
	}))
	mux.HandleFunc("GET /v1/operator/events", func(w http.ResponseWriter, r *http.Request) {
		sub, err := host.Subscribe(r.Context(), control.Cursor{HostEpoch: r.URL.Query().Get("epoch")})
		if err != nil {
			writeError(w, "", err)
			return
		}
		defer sub.Close()
		controller := http.NewResponseController(w)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		heartbeat := time.NewTicker(15 * time.Second)
		defer heartbeat.Stop()
		for {
			var payload []byte
			select {
			case <-r.Context().Done():
				return
			case event, ok := <-sub.Events():
				if !ok {
					return
				}
				data, err := json.Marshal(event)
				if err != nil {
					return
				}
				payload = append(append([]byte("data: "), data...), '\n', '\n')
			case <-heartbeat.C:
				payload = []byte(": heartbeat\n\n")
			}
			if controller.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil {
				return
			}
			if _, err := w.Write(payload); err != nil {
				return
			}
			if controller.Flush() != nil {
				return
			}
		}
	})
	s.operator = mux
	return s
}
