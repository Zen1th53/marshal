package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

const maxRequestBody = 1 << 20
const responseWriteTimeout = 30 * time.Second

type Server struct {
	runtime                *app.Runtime
	operator               http.Handler
	boardLink              func() (string, error)
	boardLinkReused        func() bool
	boardFailure           func(*app.CommandFailureUpdate) app.CommandFailureState
	homeRestart            *centreproc.HomeRestart
	homeRestartRuntimeDir  string
	onListening            func()
	operatorStreamLifetime time.Duration
	// peerUID is an internal test seam, never configurable by a request.
	peerUID func(net.Conn) (uint32, error)
}

func NewServer(runtime *app.Runtime) *Server { return &Server{runtime: runtime} }

// WithOnListening registers a callback invoked once the Unix socket is bound,
// secured, and ready to accept connections.
func (s *Server) WithOnListening(fn func()) *Server {
	s.onListening = fn
	return s
}

func (s *Server) socketKind() string {
	if s.operator != nil {
		return "operator"
	}
	return "runtime"
}

func (s *Server) Serve(ctx context.Context, socketPath string) error {
	if s.runtime == nil || socketPath == "" {
		return fmt.Errorf("%w: runtime and socket path are required", model.ErrInvalid)
	}
	if s.operator != nil && !s.runtime.IsLifecycleOwner() {
		return app.ErrRuntimeOwned
	}
	kind := s.socketKind()
	if err := prepareSocketKind(socketPath, kind); err != nil {
		return err
	}
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return fmt.Errorf("listen on %s socket: %w", kind, err)
	}
	if err := os.Chmod(socketPath, 0o600); err != nil {
		listener.Close()
		os.Remove(socketPath)
		return fmt.Errorf("secure %s socket: %w", kind, err)
	}
	owner, err := socketOwner(filepath.Join(s.runtime.ProjectRoot(), projectid.StateDirName))
	if err != nil {
		listener.Close()
		os.Remove(socketPath)
		return err
	}
	if socketUID, socketErr := socketOwner(filepath.Dir(socketPath)); socketErr != nil || socketUID != owner {
		listener.Close()
		os.Remove(socketPath)
		return fmt.Errorf("local socket directory does not match project state owner")
	}
	if s.operator != nil && s.homeRestart != nil {
		unpublish, err := workerlaunch.PublishOperatorEndpoint(s.homeRestartRuntimeDir, socketPath)
		if err != nil {
			listener.Close()
			return fmt.Errorf("publish control centre operator endpoint: %w", err)
		}
		defer unpublish()
	}
	if s.operator == nil {
		// This listener exposes only the worker protocol. Operator authority
		// lives on a separate endpoint and must never enter the allowlist.
		revoke, err := workerlaunch.RegisterWorkerSocket(socketPath)
		if err != nil {
			listener.Close()
			os.Remove(socketPath)
			return err
		}
		defer revoke()
	}
	peerUID := s.peerUID
	if peerUID == nil {
		peerUID = kernelPeerUID
	}
	routes := s.routes()
	if s.operator != nil {
		routes = s.operator
	}
	server := &http.Server{
		Handler: s.localTransport(owner, routes),
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			// Admission wraps the transport; authenticate the original Unix socket.
			if limited, ok := conn.(*limitedConnection); ok {
				conn = limited.Conn
			}
			uid, err := peerUID(conn)
			return context.WithValue(ctx, peerKey{}, peerIdentity{uid: uid, valid: err == nil})
		},
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      responseWriteTimeout,
		IdleTimeout:       60 * time.Second,
	}
	stopped := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdownCtx)
		case <-stopped:
		}
	}()
	if s.operator != nil {
		listener = &connectionLimitListener{Listener: listener, slots: make(chan struct{}, 64)}
	}
	if s.onListening != nil {
		s.onListening()
	}
	err = server.Serve(listener)
	close(stopped)
	_ = listener.Close()
	_ = os.Remove(socketPath)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", s.handle(func(ctx context.Context, _ *http.Request) (any, error) {
		return Version{APIVersion: "v1"}, nil
	}))
	mux.HandleFunc("GET /v1/health", s.handle(func(ctx context.Context, _ *http.Request) (any, error) {
		if _, err := s.runtime.Status(ctx); err != nil {
			return nil, err
		}
		return Health{Status: "ready"}, nil
	}))
	mux.HandleFunc("GET /v1/status", s.handle(func(ctx context.Context, _ *http.Request) (any, error) {
		return s.runtime.Status(ctx)
	}))
	mux.HandleFunc("POST /v1/agents", s.handle(func(ctx context.Context, request *http.Request) (any, error) {
		var input app.RegisterAgentRequest
		if err := decode(request, &input); err != nil {
			return nil, err
		}
		return s.runtime.RegisterAgent(ctx, input)
	}))
	mux.HandleFunc("GET /v1/agents", s.handle(func(ctx context.Context, _ *http.Request) (any, error) {
		return s.runtime.Agents(ctx)
	}))
	mux.HandleFunc("POST /v1/tasks/import", s.handle(func(ctx context.Context, request *http.Request) (any, error) {
		var tasks []model.Task
		if err := decode(request, &tasks); err != nil {
			return nil, err
		}
		return s.runtime.ImportTasks(ctx, tasks)
	}))
	mux.HandleFunc("GET /v1/tasks", s.handle(func(ctx context.Context, _ *http.Request) (any, error) {
		return s.runtime.Tasks(ctx)
	}))
	mux.HandleFunc("GET /v1/tasks/{id}", s.handle(func(ctx context.Context, request *http.Request) (any, error) {
		return s.runtime.Task(ctx, request.PathValue("id"))
	}))
	mux.HandleFunc("POST /v1/tasks/{id}/claim", s.handle(func(ctx context.Context, request *http.Request) (any, error) {
		var input app.ClaimRequest
		if err := decode(request, &input); err != nil {
			return nil, err
		}
		if input.TaskID != "" && input.TaskID != request.PathValue("id") {
			return nil, fmt.Errorf("%w: task path and body differ", model.ErrInvalid)
		}
		input.TaskID = request.PathValue("id")
		return s.runtime.Claim(ctx, input)
	}))
	mux.HandleFunc("POST /v1/tasks/{id}/release", s.handle(func(ctx context.Context, request *http.Request) (any, error) {
		var input app.ReleaseRequest
		if err := decode(request, &input); err != nil {
			return nil, err
		}
		if input.TaskID != "" && input.TaskID != request.PathValue("id") {
			return nil, fmt.Errorf("%w: task path and body differ", model.ErrInvalid)
		}
		input.TaskID = request.PathValue("id")
		return struct{}{}, s.runtime.Release(ctx, input)
	}))
	mux.HandleFunc("POST /v1/tasks/{id}/run", s.handleRun(func(ctx context.Context, request *http.Request) (any, error) {
		var input app.RunRequest
		if err := decode(request, &input); err != nil {
			return nil, err
		}
		if input.TaskID != "" && input.TaskID != request.PathValue("id") {
			return nil, fmt.Errorf("%w: task path and body differ", model.ErrInvalid)
		}
		input.TaskID = request.PathValue("id")
		return s.runtime.Run(ctx, input)
	}))
	mux.HandleFunc("POST /v1/tasks/{id}/cancel", s.handle(func(ctx context.Context, request *http.Request) (any, error) {
		return struct{}{}, s.runtime.CancelTask(ctx, request.PathValue("id"))
	}))
	mux.HandleFunc("GET /v1/events", s.handle(func(ctx context.Context, _ *http.Request) (any, error) {
		return s.runtime.Events(ctx)
	}))
	mux.HandleFunc("GET /v1/artifacts", s.handle(func(ctx context.Context, _ *http.Request) (any, error) {
		return s.runtime.Artifacts(ctx)
	}))
	mux.HandleFunc("POST /v1/verify", s.handle(func(ctx context.Context, request *http.Request) (any, error) {
		var input app.VerifyRequest
		if err := decode(request, &input); err != nil {
			return nil, err
		}
		return s.runtime.Verify(ctx, input)
	}))
	mux.HandleFunc("POST /v1/reconcile", s.handle(func(ctx context.Context, request *http.Request) (any, error) {
		var input app.ReconcileRequest
		if err := decode(request, &input); err != nil {
			return nil, err
		}
		return s.runtime.Reconcile(ctx, input)
	}))
	return mux
}

type handler func(context.Context, *http.Request) (any, error)

func (s *Server) handle(next handler) http.HandlerFunc {
	return s.handleWithDeadline(next, false)
}

func (s *Server) handleRun(next handler) http.HandlerFunc {
	return s.handleWithDeadline(next, true)
}

func (s *Server) handleWithDeadline(next handler, longRun bool) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		requestID, err := model.NewID("REQ-")
		if err != nil {
			writeError(writer, "", err)
			return
		}
		writer.Header().Set("X-Request-ID", requestID)
		controller := http.NewResponseController(writer)
		if longRun {
			// Worker duration is bounded by the runtime, not the HTTP write
			// timeout. Keep read limits and bound the eventual response write.
			if err := controller.SetWriteDeadline(time.Time{}); err != nil {
				writeError(writer, requestID, err)
				return
			}
		}
		result, err := next(request.Context(), request)
		if longRun {
			if deadlineErr := controller.SetWriteDeadline(time.Now().Add(responseWriteTimeout)); deadlineErr != nil {
				writeError(writer, requestID, deadlineErr)
				return
			}
		}
		if err != nil {
			writeError(writer, requestID, err)
			return
		}
		writeJSON(writer, http.StatusOK, requestID, result)
	}
}

// tooLarge refuses a request body of more than limit bytes.
func tooLarge(limit int) error {
	what := "it"
	if limit == maxSessionBody {
		what, limit = "an attachment", control.MaxAttachmentBytes
	}
	return fmt.Errorf("%w: the request is too large: %s has at most %d MiB", model.ErrInvalid, what, limit>>20)
}

func decode(request *http.Request, target any) error {
	// One byte past the limit is read, so that a longer body is told apart.
	reader := &io.LimitedReader{R: request.Body, N: maxRequestBody + 1}
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if reader.N <= 0 {
			return tooLarge(maxRequestBody)
		}
		return fmt.Errorf("%w: malformed JSON: %v", model.ErrInvalid, err)
	}
	var trailing any
	err := decoder.Decode(&trailing)
	if reader.N <= 0 {
		return tooLarge(maxRequestBody)
	}
	if err != io.EOF {
		return fmt.Errorf("%w: trailing JSON", model.ErrInvalid)
	}
	return nil
}

func writeJSON(writer http.ResponseWriter, status int, requestID string, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		writeError(writer, requestID, err)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(Envelope{RequestID: requestID, Data: data})
}

func writeError(writer http.ResponseWriter, requestID string, err error) {
	status, code := errorStatus(err)
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(Envelope{RequestID: requestID, Error: &Error{Code: code, Message: err.Error()}})
}

func errorStatus(err error) (int, string) {
	switch {
	case errors.Is(err, model.ErrInvalid):
		return http.StatusBadRequest, "invalid_input"
	case errors.Is(err, model.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, model.ErrConflict), errors.Is(err, execution.ErrRunConflict):
		return http.StatusConflict, "conflict"
	case errors.Is(err, model.ErrPolicyDenied):
		return http.StatusForbidden, "policy_denied"
	case errors.Is(err, model.ErrApprovalRequired):
		return http.StatusPreconditionRequired, "approval_required"
	case errors.Is(err, model.ErrUnavailable):
		return http.StatusServiceUnavailable, "unavailable"
	default:
		return http.StatusInternalServerError, "internal"
	}
}

func prepareSocketKind(path, kind string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create %s socket directory: %w", kind, err)
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect %s socket: %w", kind, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%w: refusing to replace non-socket path", model.ErrConflict)
	}
	connection, dialErr := net.DialTimeout("unix", path, 200*time.Millisecond)
	if dialErr == nil {
		connection.Close()
		return fmt.Errorf("%w: %s socket is live", model.ErrConflict, kind)
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) && !errors.Is(dialErr, os.ErrNotExist) {
		return fmt.Errorf("%w: %s socket state is not positively stale: %v", model.ErrConflict, kind, dialErr)
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove stale %s socket: %w", kind, err)
	}
	return nil
}

func remoteError(value *Error) error {
	if value == nil {
		return nil
	}
	var sentinel error
	switch strings.ToLower(value.Code) {
	case "invalid_input":
		sentinel = model.ErrInvalid
	case "not_found":
		sentinel = model.ErrNotFound
	case "conflict":
		sentinel = model.ErrConflict
	case "policy_denied":
		sentinel = model.ErrPolicyDenied
	case "approval_required":
		sentinel = model.ErrApprovalRequired
	case "unavailable":
		sentinel = model.ErrUnavailable
	default:
		sentinel = errors.New("runtime API error")
	}
	// The server message already carries the sentinel text; do not double it.
	return fmt.Errorf("%w: %s", sentinel, strings.TrimPrefix(value.Message, sentinel.Error()+": "))
}
