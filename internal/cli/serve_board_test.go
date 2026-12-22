package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/browser"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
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
		_, err := client.OperatorVersion(ready)
		if err == nil {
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
	t.Setenv("MARSHAL_WEB_OPEN", "0")
	stdout, stderr, code := runCLI(t, root, "board")
	if code != 0 || strings.Contains(stderr, "?t=") || !strings.Contains(stdout, "?t=") || len(strings.Fields(stdout)) != 1 {
		t.Fatalf("Board command: code=%d stderr=%s", code, stderr)
	}
	link := strings.TrimSpace(stdout)
	raw, diagnostic, status := runCLI(t, root, "--json", "board")
	var reply map[string]string
	if status != 0 || json.Unmarshal([]byte(raw), &reply) != nil || len(reply) != 1 || !strings.Contains(reply["URL"], "?t=") || reply["URL"] == link || strings.Contains(diagnostic, "?t=") {
		t.Fatal("expected a fresh private JSON URL alone")
	}
	checkBoardOpen(t, root)
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + u.Host
	for _, want := range []int{http.StatusOK, http.StatusGone} {
		q, err := http.NewRequestWithContext(ready, "POST", origin+"/api/session", nil)
		if err != nil {
			t.Fatal(err)
		}
		q.Header.Set("Authorization", "Bearer "+u.Query().Get("t"))
		q.Header.Set("Origin", origin)
		r, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != want {
			t.Fatalf("Board session: %d, want %d", r.StatusCode, want)
		}
	}
	if reused, err := client.OperatorBoardLinkReused(ready); err != nil || !reused {
		t.Fatalf("host did not report link reuse: %v, %v", reused, err)
	}

}

// checkBoardOpen runs marshal board --open against the running host. The link
// goes to the browser alone, and is printed only when nothing was opened.
func checkBoardOpen(t *testing.T, root string) {
	t.Helper()
	openBrowser, canOpen, linkNote := boardOpenBrowser, boardCanOpen, boardLinkNote
	t.Cleanup(func() { boardOpenBrowser, boardCanOpen, boardLinkNote = openBrowser, canOpen, linkNote })
	boardLinkNote = func(context.Context, string) string { return "Fixture note." }
	var opened []string
	result := error(nil)
	boardOpenBrowser = func(_ context.Context, link string) error { opened = append(opened, link); return result }
	boardCanOpen = func() bool { return true }

	stdout, stderr, code := runCLI(t, root, "board", "--open")
	if code != 0 || len(opened) != 1 || !strings.Contains(opened[0], "?t=") || strings.Contains(stdout+stderr, "?t=") || !strings.Contains(stdout, "opening in your browser") {
		t.Fatalf("board --open: code %d, %d opened", code, len(opened))
	}
	if stdout, _, code = runCLI(t, root, "--json", "board", "--open"); code != 0 || strings.Contains(stdout, "?t=") || !strings.Contains(stdout, `"Opened": true`) {
		t.Fatalf("board --open --json: code %d", code)
	}
	opened = nil
	printsLink := func(name, reason string) {
		t.Helper()
		stdout, stderr, code := runCLI(t, root, "board", "--open")
		if code != 0 || len(strings.Fields(stdout)) != 1 || !strings.Contains(stdout, "?t=") || strings.Contains(stderr, "?t=") || !strings.Contains(stderr, reason) {
			t.Fatalf("%s: code %d, stderr %q", name, code, stderr)
		}
	}
	// The note goes with a printed link only, and never into the output.
	if strings.Contains(stderr, "Fixture note") {
		t.Fatalf("board --open: stderr %q", stderr)
	}
	for _, args := range [][]string{{"board"}, {"--json", "board"}} {
		stdout, stderr, code = runCLI(t, root, args...)
		if code != 0 || !strings.Contains(stdout, "?t=") || strings.Contains(stdout, "note") || strings.Count(stderr, "Fixture note.\n") != 1 || strings.Contains(stderr, "?t=") || len(opened) != 0 {
			t.Fatalf("%q: code %d, stderr %q", args, code, stderr)
		}
	}
	result = errors.New("open browser: exit status 3")
	printsLink("failed browser", "could not be opened")
	opened = nil
	boardCanOpen = func() bool { return false }
	printsLink("no display", "no display")
	if len(opened) != 0 {
		t.Fatal("a browser was opened with no display")
	}
	// The real opener, kept closed by MARSHAL_WEB_OPEN=0.
	boardOpenBrowser, boardCanOpen = openBrowser, func() bool { return true }
	t.Setenv("MARSHAL_WEB_OPEN", "0")
	printsLink("off switch", "disabled")
	for _, extra := range []string{"--nope", "word"} {
		if _, stderr, code := runCLI(t, root, "board", extra); code == 0 || !strings.Contains(stderr, "marshal board [--open]") {
			t.Fatalf("board %s: code %d, stderr %q", extra, code, stderr)
		}
	}
}

// marshal architecture serve opens nothing under MARSHAL_WEB_OPEN=0.
func TestArchitectureServeOpenerHonoursOffSwitch(t *testing.T) {
	t.Setenv("MARSHAL_WEB_OPEN", "0")
	if err := architectureOpenBrowser(t.Context(), "http://127.0.0.1:1/?token=fixture"); !errors.Is(err, browser.ErrKeptClosed) {
		t.Fatalf("error %v", err)
	}
}

func TestServeDoesNotPrintRunningWhenOperatorSocketBindFails(t *testing.T) {
	root := initProject(t)
	home, err := os.MkdirTemp("/tmp", "mh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)

	layout, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	operatorSocket, err := workerlaunch.OperatorSocket(layout.RuntimeDir)
	if err != nil {
		t.Fatal(err)
	}
	// Occupy the operator socket path with a regular file so ServeOperator
	// fails before binding.
	if err := os.WriteFile(operatorSocket, []byte("blocker"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(operatorSocket) })

	var stderr bytes.Buffer
	err = (command{root: root, stdout: io.Discard, stderr: &stderr}).daemon(t.Context())
	if err == nil {
		t.Fatal("expected daemon to fail when operator socket path is blocked")
	}
	if strings.Contains(stderr.String(), "Marshal host is running") {
		t.Fatalf("daemon printed running banner despite bind failure:\nstderr=%s\nerr=%v", stderr.String(), err)
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestServeBindsWithLongHomeAndPrintsRunningAfterBind(t *testing.T) {
	root := initProject(t)
	longHome := filepath.Join(t.TempDir(), strings.Repeat("long-home-segment-", 5), "home")
	if err := os.MkdirAll(longHome, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", longHome)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var stderr lockedBuffer
	done := make(chan error, 1)
	go func() { done <- (command{root: root, stdout: io.Discard, stderr: &stderr}).daemon(ctx) }()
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
		if _, err := client.OperatorVersion(ready); err == nil {
			break
		}
		select {
		case err := <-done:
			done <- err
			t.Fatalf("serve exited before readiness with long HOME: %v (stderr=%s)", err, stderr.String())
		case <-ready.Done():
			t.Fatalf("operator endpoint unavailable with long HOME: %v", ready.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(stderr.String(), "Marshal host is running") {
		if time.Now().After(deadline) {
			t.Fatalf("expected running banner after bind, got stderr=%q", stderr.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
