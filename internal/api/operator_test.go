package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func TestOperatorRefusesSameAccountMutation(t *testing.T) {
	runtime, _ := apiRuntime(t)
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	s := NewConfinedOperatorServer(runtime, host, nil)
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
	}, func() bool { return true })
	for _, token := range []string{"", "Bearer invalid", "Bearer " + secret} {
		req := httptest.NewRequest("POST", "/v1/operator/board/link", nil)
		req.Header.Set("Authorization", token)
		response := httptest.NewRecorder()
		s.operator.ServeHTTP(response, req)
		if token == "Bearer "+secret {
			if response.Code != http.StatusOK || calls != 1 {
				t.Fatalf("proven operator link: %d calls=%d", response.Code, calls)
			}
		} else if response.Code != http.StatusForbidden || calls != 0 {
			t.Fatalf("unauthenticated link: %d calls=%d", response.Code, calls)
		}
	}
	for _, token := range []string{"", "Bearer " + secret} {
		req := httptest.NewRequest("GET", operatorBoardStatusPath, nil)
		req.Header.Set("Authorization", token)
		response := httptest.NewRecorder()
		s.operator.ServeHTTP(response, req)
		if token != "" {
			if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"LinkReused":true`) {
				t.Fatalf("operator replay status: %d %s", response.Code, response.Body)
			}
		} else if response.Code != http.StatusForbidden {
			t.Fatalf("unauthenticated replay status: %d", response.Code)
		}
	}
	if calls != 1 {
		t.Fatalf("checking status minted a link: %d", calls)
	}

}

func TestCompetingHostCannotCleanSocket(t *testing.T) {
	runtime, _ := apiRuntime(t)
	socket := filepath.Join(tmuxshim.SocketDir(t), "stale.sock")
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
	if err := NewConfinedOperatorServer(nonowner, nil, nil).Serve(t.Context(), socket); !errors.Is(err, app.ErrRuntimeOwned) {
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
	trusted bool
}

func (s *operatorSubmitSpy) Submit(ctx context.Context, command control.Command) (control.Receipt, error) {
	s.called = true
	principal, ok := auth.LocalFromContext(ctx)
	s.trusted = ok && principal.ProjectID() == command.ProjectID
	s.command = command
	return control.Receipt{RequestID: command.RequestID, State: control.Completed}, nil
}

func TestConfinedOperatorRefusesUnprovenExclusion(t *testing.T) {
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
	// An absent proof must fail closed even with the account secret.
	_ = credential
	server := NewConfinedOperatorServer(runtime, host, &workerlaunch.Credential{})
	body := `{"RequestID":"request","IdempotencyKey":"key","TargetID":"run:run","Operation":"run/pause"}`
	for _, bearer := range []string{"", "Bearer wrong", "Bearer " + secret} {
		host.called = false
		request := httptest.NewRequest("POST", "/v1/operator/submit", strings.NewReader(body))
		request.Header.Set("Authorization", bearer)
		response := httptest.NewRecorder()
		server.operator.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden || host.called {
			t.Fatalf("unproven exclusion admitted mutation: %d", response.Code)
		}
	}
}

func TestOperatorEventAdmissionReleasesCapacity(t *testing.T) {
	runtime, _ := apiRuntime(t)
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	server := httptest.NewServer(NewConfinedOperatorServer(runtime, host, nil).operator)
	defer server.Close()
	client := server.Client()
	var responses []*http.Response
	defer func() {
		for _, response := range responses {
			response.Body.Close()
		}
	}()
	for i := 0; i < 16; i++ {
		response, err := client.Get(server.URL + "/v1/operator/events")
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("stream %d: %d", i, response.StatusCode)
		}
		responses = append(responses, response)
	}
	response, err := client.Get(server.URL + "/v1/operator/events")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("excess stream: %d", response.StatusCode)
	}
	responses[0].Body.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		response, err = client.Get(server.URL + "/v1/operator/events")
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("disconnect did not release stream capacity")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestOperatorEventStreamExpires(t *testing.T) {
	runtime, _ := apiRuntime(t)
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	s := NewConfinedOperatorServer(runtime, host, nil)
	s.operatorStreamLifetime = 30 * time.Millisecond
	server := httptest.NewServer(s.operator)
	defer server.Close()
	client := server.Client()
	client.Timeout = 3 * time.Second
	response, err := client.Get(server.URL + "/v1/operator/events")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if _, err := io.ReadAll(response.Body); err != nil {
		t.Fatalf("stream did not expire cleanly: %v", err)
	}
}

// Simulate a peer that stops draining an event after the handler starts writing.
type blockedEventWriter struct {
	*httptest.ResponseRecorder
	deadline time.Time
	wrote    bool
}

func (w *blockedEventWriter) SetWriteDeadline(deadline time.Time) error {
	if !deadline.IsZero() {
		w.deadline = deadline
	}
	return nil
}

func (w *blockedEventWriter) Write([]byte) (int, error) {
	w.wrote = true
	// Bound the test itself even if a regression sets a much later deadline.
	delay := time.Until(w.deadline)
	if delay > time.Second {
		delay = time.Second
	}
	if delay > 0 {
		time.Sleep(delay)
	}
	return 0, os.ErrDeadlineExceeded
}

func TestOperatorBlockedEventWriteHonorsStreamLifetime(t *testing.T) {
	runtime, _ := apiRuntime(t)
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	s := NewConfinedOperatorServer(runtime, host, nil)
	s.operatorStreamLifetime = 40 * time.Millisecond
	w := &blockedEventWriter{ResponseRecorder: httptest.NewRecorder()}
	started := time.Now()
	s.operator.ServeHTTP(w, httptest.NewRequest("GET", "/v1/operator/events", nil))
	if !w.wrote {
		t.Fatal("test did not exercise a blocked event write")
	}
	if w.deadline.After(started.Add(500 * time.Millisecond)) {
		t.Fatalf("write deadline exceeds stream lifetime: %s", w.deadline.Sub(started))
	}
}

func TestProvenOperatorBindsHostAuthority(t *testing.T) {
	runtime, _ := apiRuntime(t)
	home, err := os.MkdirTemp("", "op-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("HOME", home)
	credential, err := workerlaunch.EnsureOperator(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !credential.MutationsEnabled() {
		t.Fatalf("exclusion: %s", credential.ExclusionReason())
	}
	secret, err := workerlaunch.ReadOperator()
	if err != nil {
		t.Fatal(err)
	}
	spy := &operatorSubmitSpy{}
	server := NewConfinedOperatorServer(runtime, spy, credential)
	for _, identity := range []string{"forged-project", runtime.ProjectIdentity()} {
		spy.called = false
		spy.trusted = false
		raw, _ := json.Marshal(OperatorCommand{RequestID: "request", IdempotencyKey: "request", ProjectID: identity, TargetID: "run", Operation: "marshal/close", ExpectedRevision: 1})
		request := httptest.NewRequest("POST", "/v1/operator/submit", bytes.NewReader(raw))
		request.Header.Set("Authorization", "Bearer "+secret)
		response := httptest.NewRecorder()
		server.operator.ServeHTTP(response, request)
		if identity == runtime.ProjectIdentity() {
			if response.Code != http.StatusOK || !spy.called || !spy.trusted || spy.command.ProjectID != identity {
				t.Fatalf("host authority not bound: %d %+v", response.Code, spy)
			}
		} else if response.Code != http.StatusForbidden || spy.called {
			t.Fatalf("forged project admitted: %d", response.Code)
		}
	}
}
