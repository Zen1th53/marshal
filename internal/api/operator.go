package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

const operatorBoardFailurePath = "/v1/operator/board/command-failure"
const operatorBoardStatusPath = "/v1/operator/board/status"
const operatorCodexAccountPath = "/v1/operator/codex-account"
const operatorSessionPath = "/v1/operator/session"

// maxSessionBody has room for the largest attachment in its JSON form. Only
// attachment/put may use it; other operations have maxRequestBody.
const maxSessionBody = control.MaxAttachmentBytes/3*4 + 1<<20

// WithBoardLinks installs the lifecycle owner’s Board before starting the listener.
func (s *Server) WithBoardLinks(link func() (string, error), reused func() bool) *Server {
	s.boardLink = link
	s.boardLinkReused = reused
	return s
}

// WithBoardFailure shares transient Board status over the owner transport.
func (s *Server) WithBoardFailure(failure func(*app.CommandFailureUpdate) app.CommandFailureState) *Server {
	s.boardFailure = failure
	return s
}

// OperatorBoardOnlyVersion identifies a TUI publishing Board links without a serve host.
const OperatorBoardOnlyVersion = "v1-board"

// OperatorVersionReply says which Marshal answers and whether it takes new work.
// A client compares Build and StateFormat with its own before it attaches.
type OperatorVersionReply struct {
	Version, ProjectID string
	// Build is the version of the running program.
	Build string
	// StateFormat is the newest format of the project's state that the program
	// reads and writes.
	StateFormat int
	// Edition is "default" or "governed". An earlier program does not say it.
	Edition string `json:",omitempty"`
	// Draining is true when this host finishes its work and ends. A client waits
	// for its end and then starts a new host.
	Draining bool `json:",omitempty"`
}

// Edition is the edition of this program as OperatorVersionReply names it.
func Edition() string {
	if statepath.PublicEngine {
		return "default"
	}
	return "governed"
}

func (s *Server) operatorBoardRoutes(mux *http.ServeMux, credential *workerlaunch.Credential, host control.Client, version string) {
	s.providerHomeRoutes(mux, credential)
	mux.HandleFunc("POST /v1/operator/board/link", s.handle(func(ctx context.Context, r *http.Request) (any, error) {
		if !credential.Authorizes(r.Header.Get("Authorization")) {
			return nil, fmt.Errorf("%w: %s", model.ErrPolicyDenied, credential.ExclusionReason())
		}
		if s.boardLink == nil {
			return nil, model.ErrUnavailable
		}
		link, err := s.boardLink()
		return struct{ URL string }{link}, err
	}))
	mux.HandleFunc("GET "+operatorBoardStatusPath, s.handle(func(_ context.Context, r *http.Request) (any, error) {
		if !credential.Authorizes(r.Header.Get("Authorization")) {
			return nil, fmt.Errorf("%w: %s", model.ErrPolicyDenied, credential.ExclusionReason())
		}
		if s.boardLinkReused == nil {
			return nil, model.ErrUnavailable
		}
		return struct{ LinkReused bool }{s.boardLinkReused()}, nil
	}))
	failure := s.handle(func(_ context.Context, r *http.Request) (any, error) {
		if !credential.Authorizes(r.Header.Get("Authorization")) {
			return nil, fmt.Errorf("%w: %s", model.ErrPolicyDenied, credential.ExclusionReason())
		}
		if s.boardFailure == nil {
			return nil, model.ErrUnavailable
		}
		if r.Method == http.MethodGet {
			return s.boardFailure(nil), nil
		}
		var update app.CommandFailureUpdate
		if err := decode(r, &update); err != nil {
			return nil, err
		}
		if (update.Text == "") == (update.DismissSequence == 0) {
			return nil, model.ErrInvalid
		}
		if update.TerminalID == "" || update.UpdateNumber == 0 {
			return nil, model.ErrInvalid
		}
		return s.boardFailure(&update), nil
	})
	mux.HandleFunc("GET "+operatorBoardFailurePath, failure)
	mux.HandleFunc("POST "+operatorBoardFailurePath, failure)
	mux.HandleFunc("GET /v1/operator/version", s.handle(func(context.Context, *http.Request) (any, error) {
		reply := OperatorVersionReply{Version: version, ProjectID: s.runtime.ProjectIdentity(), Build: buildversion.Version, StateFormat: store.LatestSchemaVersion, Edition: Edition()}
		if host, ok := host.(interface{ Phase() app.HostPhase }); ok {
			reply.Draining = host.Phase() != app.HostServing
		}
		return reply, nil
	}))
}

// sessionOperation serves the operations on hosted conversations. Reading one
// needs the credential too, because the replies hold what was said in it.
func (s *Server) sessionOperation(host control.Client, credential *workerlaunch.Credential) handler {
	return func(ctx context.Context, r *http.Request) (any, error) {
		if !credential.Authorizes(r.Header.Get("Authorization")) {
			return nil, fmt.Errorf("%w: %s", model.ErrPolicyDenied, credential.ExclusionReason())
		}
		sessions, ok := host.(control.SessionClient)
		if !ok {
			return nil, fmt.Errorf("%w: this host has no conversations", model.ErrUnavailable)
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxSessionBody+1))
		if err != nil {
			return nil, fmt.Errorf("%w: the request was cut off", model.ErrInvalid)
		}
		if len(body) > maxSessionBody {
			return nil, fmt.Errorf("%w: the request is too large: an attachment has at most %d MiB", model.ErrInvalid, control.MaxAttachmentBytes>>20)
		}
		command, err := decodeSessionCommand(body)
		if err != nil {
			return nil, err
		}
		if command.ProjectID != "" && command.ProjectID != s.runtime.ProjectIdentity() {
			return nil, model.ErrPolicyDenied
		}
		command.ProjectID = s.runtime.ProjectIdentity()
		if err := command.Validate(); err != nil {
			return nil, err
		}
		local, err := s.runtime.OpenLocalControl(ctx)
		if err != nil {
			return nil, err
		}
		return sessions.SessionOperation(local.Context(ctx), command)
	}
}

// NewBoardOperatorServer exposes the owner TUI's links on the private operator socket.
func NewBoardOperatorServer(runtime *app.Runtime, credential *workerlaunch.Credential) *Server {
	s := NewServer(runtime)
	mux := http.NewServeMux()
	s.operatorBoardRoutes(mux, credential, nil, OperatorBoardOnlyVersion)
	s.operator = mux
	return s
}

// NewConfinedOperatorServer authenticates mutations with the private operator
// token and requires a successful confinement probe in governed builds.
// A nil credential is read-only.
func NewConfinedOperatorServer(runtime *app.Runtime, host control.Client, credential *workerlaunch.Credential) *Server {
	s := NewServer(runtime)
	s.operatorStreamLifetime = 5 * time.Minute
	mux := http.NewServeMux()
	s.operatorBoardRoutes(mux, credential, host, "v1")
	codexAccount := s.handle(func(ctx context.Context, r *http.Request) (any, error) {
		if !credential.Authorizes(r.Header.Get("Authorization")) {
			return nil, fmt.Errorf("%w: %s", model.ErrPolicyDenied, credential.ExclusionReason())
		}
		if r.Method == http.MethodGet {
			return runtime.OperatorCodexAccount()
		}
		var input struct{ Label string }
		if err := decode(r, &input); err != nil {
			return nil, err
		}
		return runtime.SelectOperatorCodexAccount(ctx, input.Label)
	})
	mux.HandleFunc("GET "+operatorCodexAccountPath, codexAccount)
	mux.HandleFunc("POST "+operatorCodexAccountPath, codexAccount)
	mux.HandleFunc("GET /v1/operator/snapshot", s.handle(func(ctx context.Context, r *http.Request) (any, error) {
		if r.URL.Query().Has("execution") {
			return host.Snapshot(ctx, control.MarshalExecution{ID: r.URL.Query().Get("execution")})
		}
		if id := r.URL.Query().Get("run"); id != "" {
			return host.Snapshot(ctx, control.Run{ID: id})
		}
		return host.Snapshot(ctx, control.Runs{})
	}))
	mux.HandleFunc("GET /v1/operator/receipt/{id}", s.handle(func(ctx context.Context, r *http.Request) (any, error) { return host.Receipt(ctx, r.PathValue("id")) }))
	submit := func(ctx context.Context, r *http.Request) (any, error) {
		if !credential.Authorizes(r.Header.Get("Authorization")) {
			return nil, fmt.Errorf("%w: %s", model.ErrPolicyDenied, credential.ExclusionReason())
		}
		var wire OperatorCommand
		if err := decode(r, &wire); err != nil {
			return nil, err
		}
		if wire.ProjectID != "" && wire.ProjectID != runtime.ProjectIdentity() {
			return nil, model.ErrPolicyDenied
		}
		wire.ProjectID = runtime.ProjectIdentity()
		command, err := wire.Command()
		if err != nil {
			return nil, err
		}
		_, manual := command.Operation.(control.ManualPlanning)
		if manual != (r.URL.Path == "/v1/operator/manual") {
			return nil, model.ErrInvalid
		}
		local, err := runtime.OpenLocalControl(ctx)
		if err != nil {
			return nil, err
		}
		if manual {
			// The step belongs to the host. A terminal that is closed while it
			// waits for the reply does not stop it.
			ctx = context.WithoutCancel(ctx)
		}
		return host.Submit(local.Context(ctx), command)
	}
	mux.HandleFunc("POST /v1/operator/submit", s.handle(submit))
	mux.HandleFunc("POST /v1/operator/manual", s.handleRun(submit))
	// An owner command can take longer than an ordinary reply may.
	mux.HandleFunc("POST "+operatorSessionPath, s.handleRun(s.sessionOperation(host, credential)))
	streams := make(chan struct{}, 16)
	mux.HandleFunc("GET /v1/operator/events", func(w http.ResponseWriter, r *http.Request) {
		select {
		case streams <- struct{}{}:
			defer func() { <-streams }()
		default:
			http.Error(w, "operator event stream capacity reached", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.operatorStreamLifetime)
		defer cancel()
		sub, err := host.Subscribe(ctx, control.Cursor{HostEpoch: r.URL.Query().Get("epoch")})
		if err != nil {
			writeError(w, "", err)
			return
		}
		defer sub.Close()
		controller := http.NewResponseController(w)
		// Leave normal HTTP response finalization a usable connection when the
		// stream expires while waiting for the next event.
		defer controller.SetWriteDeadline(time.Time{})
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		heartbeat := time.NewTicker(15 * time.Second)
		defer heartbeat.Stop()
		for {
			var payload []byte
			select {
			case <-ctx.Done():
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
			deadline := time.Now().Add(5 * time.Second)
			// A blocked write must not extend the stream's total lifetime.
			if expires, ok := ctx.Deadline(); ok && expires.Before(deadline) {
				deadline = expires
			}
			if controller.SetWriteDeadline(deadline) != nil {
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
	s.operator = countedRequests(host, mux)
	return s
}

// countedRequests tells the host about each open request, so that it does not end
// while a client reads its events or waits for a reply.
func countedRequests(host control.Client, next http.Handler) http.Handler {
	counter, ok := host.(interface{ ClientRequest() func() })
	if !ok {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer counter.ClientRequest()()
		next.ServeHTTP(w, r)
	})
}
