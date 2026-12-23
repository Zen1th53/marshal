//go:build linux || darwin || freebsd

package api

import (
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

// A service that took the request and gave no answer may have acted on it, so
// it is not reported as a service that is not running.
func TestClientTellsALostAnswerFromNoService(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "marshal-api-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")

	_, err = NewClient(socket).CancelTask(t.Context(), "T01")
	if !errors.Is(err, ErrNotSent) || !errors.Is(err, ErrRuntimeNotRunning) || errors.Is(err, ErrNoAnswer) {
		t.Fatalf("no service: %v", err)
	}

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			conn.Close()
		}
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })

	client := NewClient(socket)
	_, err = client.CancelTask(t.Context(), "T01")
	if !errors.Is(err, ErrNoAnswer) || !errors.Is(err, ErrRuntimeNotRunning) || !errors.Is(err, model.ErrUnavailable) || errors.Is(err, ErrNotSent) {
		t.Fatalf("lost answer: %v", err)
	}
	if strings.Contains(err.Error(), "not running") {
		t.Fatalf("a service that was reached is called not running: %v", err)
	}

	before := requests.Load()
	_, _, err = client.ImportTasks(t.Context(), []model.Task{{Title: strings.Repeat("a", 3*maxRequestBody)}})
	if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "at most 1 MiB") || requests.Load() != before {
		t.Fatalf("large request: %v, sent %d", err, requests.Load()-before)
	}
}
