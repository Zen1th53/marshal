package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func TestOperatorRefusesSameAccountMutation(t *testing.T) {
	runtime, _ := apiRuntime(t)
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	s := NewOperatorServer(runtime, host)
	req := httptest.NewRequest("POST", "/v1/operator/submit", strings.NewReader(`{"Operation":"task/retry"}`))
	// Even a peer authenticated as the state owner has no operator authority.
	req = req.WithContext(context.WithValue(req.Context(), peerKey{}, peerIdentity{uid: uint32(os.Geteuid()), valid: true}))
	response := httptest.NewRecorder()
	s.localTransport(uint32(os.Geteuid()), s.operator).ServeHTTP(response, req)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
}

func TestOperatorBoardLinkRequiresCredential(t *testing.T) {
	runtime, _ := apiRuntime(t)
	t.Setenv("HOME", t.TempDir())
	credential, err := workerlaunch.EnsureOperator(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	secret, err := workerlaunch.ReadOperator()
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	s := NewConfinedOperatorServer(runtime, nil, credential).WithBoardLinks(func() (string, error) {
		calls++
		return "http://127.0.0.1:1234/?t=one-use", nil
	})
	for _, token := range []string{"", "Bearer invalid", "Bearer " + secret} {
		req := httptest.NewRequest("POST", "/v1/operator/board/link", nil)
		req.Header.Set("Authorization", token)
		response := httptest.NewRecorder()
		s.operator.ServeHTTP(response, req)
		if token != "Bearer "+secret {
			if response.Code != http.StatusForbidden || calls != 0 {
				t.Fatalf("unauthenticated link issuance: %d calls=%d", response.Code, calls)
			}
		} else if response.Code != http.StatusOK || calls != 1 || !strings.Contains(response.Body.String(), "one-use") {
			t.Fatalf("authenticated link: %d calls=%d body=%s", response.Code, calls, response.Body)
		}
	}
}

func TestCompetingHostCannotCleanSocket(t *testing.T) {
	runtime, _ := apiRuntime(t)
	socket := filepath.Join(t.TempDir(), "stale.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	listener.Close()
	_, err = app.OpenWithOptions(t.Context(), runtime.ProjectRoot(), app.Options{RequireLifecycleOwner: true})
	if !errors.Is(err, app.ErrRuntimeOwned) {
		t.Fatalf("competing open: %v", err)
	}
	nonowner, err := app.Open(t.Context(), runtime.ProjectRoot())
	if err != nil {
		t.Fatal(err)
	}
	defer nonowner.Close()
	if err := NewOperatorServer(nonowner, nil).Serve(t.Context(), socket); !errors.Is(err, app.ErrRuntimeOwned) {
		t.Fatalf("nonowner listener: %v", err)
	}
	if info, err := os.Lstat(socket); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("stale socket modified: %v", err)
	}
}

type operatorSubmitSpy struct {
	control.Client
	called  bool
	command control.Command
}

func (s *operatorSubmitSpy) Submit(_ context.Context, command control.Command) (control.Receipt, error) {
	s.called = true
	s.command = command
	return control.Receipt{RequestID: command.RequestID, State: control.Completed}, nil
}

func TestConfinedOperatorAuthenticatesTypedMutation(t *testing.T) {
	runtime, _ := apiRuntime(t)
	t.Setenv("HOME", t.TempDir())
	credential, err := workerlaunch.EnsureOperator(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	secret, err := workerlaunch.ReadOperator()
	if err != nil {
		t.Fatal(err)
	}
	host := &operatorSubmitSpy{}
	server := NewConfinedOperatorServer(runtime, host, credential)
	body := `{"RequestID":"request","IdempotencyKey":"key","TargetID":"run:run","Operation":"run/pause"}`
	for _, bearer := range []string{"", "Bearer wrong", "Bearer " + secret} {
		host.called = false
		request := httptest.NewRequest("POST", "/v1/operator/submit", strings.NewReader(body))
		request.Header.Set("Authorization", bearer)
		response := httptest.NewRecorder()
		server.operator.ServeHTTP(response, request)
		if bearer == "Bearer "+secret {
			if response.Code != 200 || !host.called || host.command.ProjectID != runtime.ProjectID() || host.command.Operation.Name() != "run/pause" {
				t.Fatalf("authenticated command: %d %s", response.Code, response.Body)
			}
		} else if response.Code != 403 || host.called {
			t.Fatalf("unauthenticated command admitted: %d", response.Code)
		}
	}
}
