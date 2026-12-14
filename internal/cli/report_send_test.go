package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// The owner's command against a local endpoint that answers 202, then 429,
// then is stopped: the key loses only its value, the home path keeps its file
// name, each counts once, and neither reaches the endpoint.
func TestReportSendOwnerMessage(t *testing.T) {
	if !bugreport.PublicSharing {
		t.Skip("the governed build never sends")
	}
	home := t.TempDir()
	root := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("MARSHAL_MCP_TOKEN", "")
	tmux.SetBinaryMissing(true)
	t.Cleanup(tmux.ResetBinaryPath)
	dir := t.TempDir()
	previous := bugReportDir
	bugReportDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { bugReportDir = previous })
	restoreReportSeams(t)
	reportIsTerminal = func(*command) bool { return true }

	var mu sync.Mutex
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(data))
		n := len(bodies)
		mu.Unlock()
		if r.URL.Path != "/v1/problem-reports" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if n == 1 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"too many reports"}`))
	}))
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", server.URL)
	t.Setenv("MARSHAL_UPDATE_API", server.URL)

	const key = "sk-FAKEp67abcdef0123456789XYZ"
	homePath := home + "/notes/x.go"
	message := "The Board froze after merge. log: OPENAI_API_KEY=" + key + " path " + homePath
	const want = "Summary: The Board froze after merge. log: OPENAI_API_KEY=[REDACTED] path ~/…/x.go\n"
	run := func() string {
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), root, []string{"report", "--send", "--no-report", "--message", message}, strings.NewReader("y\n"), &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit %d: %s %s", code, stdout.String(), stderr.String())
		}
		out := stdout.String()
		t.Logf("transcript:\n%s", out)
		if !strings.Contains(out, want) || !strings.Contains(out, "Scrubbing: 1 secret removed, 1 path removed, 0 names removed.") {
			t.Fatalf("preview:\n%s", out)
		}
		if strings.Contains(out, key) || strings.Contains(out, home) {
			t.Fatalf("preview leaks:\n%s", out)
		}
		return out
	}

	if out := run(); !strings.Contains(out, "Sent — MR-") {
		t.Fatalf("want sent:\n%s", out)
	}
	if out := run(); !strings.Contains(out, "The server refused: ") || !strings.Contains(out, "try again in 30s") {
		t.Fatalf("want refused:\n%s", out)
	}
	server.Close()
	if out := run(); !strings.Contains(out, "Saved on this computer, not sent (offline) — MR-") {
		t.Fatalf("want saved:\n%s", out)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, b := range bodies {
		t.Logf("endpoint received: %s", b)
		if strings.Contains(b, key) || strings.Contains(b, home) || !strings.Contains(b, `"summary":"The Board froze after merge. log: OPENAI_API_KEY=[REDACTED] path ~/…/x.go"`) {
			t.Fatalf("body: %s", b)
		}
	}
}

// A short credential in an explicit Authorization header: only "abc123"
// goes, in the preview and in the body the endpoint receives, and the
// summary and contact keep their spacing.
func TestReportSendShortAuthorization(t *testing.T) {
	if !bugreport.PublicSharing {
		t.Skip("the governed build never sends")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("MARSHAL_MCP_TOKEN", "")
	tmux.SetBinaryMissing(true)
	t.Cleanup(tmux.ResetBinaryPath)
	dir := t.TempDir()
	previous := bugReportDir
	bugReportDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { bugReportDir = previous })
	restoreReportSeams(t)
	reportIsTerminal = func(*command) bool { return true }

	var mu sync.Mutex
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		mu.Lock()
		body = string(data)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", server.URL)
	t.Setenv("MARSHAL_UPDATE_API", server.URL)

	// Any scheme: Bearer, and the reviewer's "Token".
	for _, scheme := range []string{"Bearer", "Token"} {
		var stdout, stderr bytes.Buffer
		args := []string{"report", "--send", "--no-report", "--message", "The  Board   froze. Authorization: " + scheme + " abc123", "--contact", "me  at   Authorization: " + scheme + " abc123"}
		if code := Execute(context.Background(), t.TempDir(), args, strings.NewReader("y\n"), &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s %s", code, stdout.String(), stderr.String())
		}
		out := stdout.String()
		t.Logf("transcript:\n%s", out)
		if !strings.Contains(out, "Summary: The  Board   froze. Authorization: "+scheme+" [REDACTED]\n") || !strings.Contains(out, "Sent — MR-") || strings.Contains(out, "abc123") {
			t.Fatalf("preview:\n%s", out)
		}
		mu.Lock()
		got := body
		mu.Unlock()
		t.Logf("endpoint received: %s", got)
		if strings.Contains(got, "abc123") ||
			!strings.Contains(got, `"summary":"The  Board   froze. Authorization: `+scheme+` [REDACTED]"`) ||
			!strings.Contains(got, `"contact":"me  at   Authorization: `+scheme+` [REDACTED]"`) {
			t.Fatalf("body: %s", got)
		}
	}
}
