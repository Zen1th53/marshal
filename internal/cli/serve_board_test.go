package cli

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/project"
)

func TestServeHostsBoardWithoutTUI(t *testing.T) {
	root := initProject(t)
	home, err := os.MkdirTemp("", "board-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	_, stderr, code := runCLI(t, root, "board")
	if code == 0 || !strings.Contains(stderr, "start `marshal serve`") {
		t.Fatalf("missing host: code=%d stderr=%s", code, stderr)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- (command{root: root, stdout: io.Discard, stderr: io.Discard}).daemon(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("serve did not shut down")
		}
	})
	layout, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	client, err := api.NewOperatorClient(layout.RuntimeDir)
	if err != nil {
		t.Fatal(err)
	}
	ready, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	for {
		link, err := client.OperatorBoardLink(ready)
		if err == nil {
			if !strings.HasPrefix(link, "http://127.0.0.1:") || !strings.Contains(link, "/?t=") {
				t.Fatalf("invalid Board link: %q", link)
			}
			break
		}
		select {
		case err := <-done:
			// Return the result to the cleanup that joins the host.
			done <- err
			t.Fatalf("serve exited before readiness: %v", err)
		case <-ready.Done():
			t.Fatalf("Board unavailable: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	stdout, stderr, code := runCLI(t, root, "board")
	if code != 0 || !strings.HasPrefix(stdout, "http://127.0.0.1:") {
		t.Fatalf("Board command: code=%d stderr=%s", code, stderr)
	}
}
