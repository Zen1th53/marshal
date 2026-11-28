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
