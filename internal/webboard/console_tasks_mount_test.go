package webboard

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestConsoleTasksAssets(t *testing.T) {
	s := Server{port: "8080"}
	handler := s.Handler()
	for _, name := range []string{"console-tasks.js", "console-tasks-adapter.js", "console-tasks.css"} {
		want, err := pageFS.ReadFile("page/" + name)
		if err != nil {
			t.Fatal(err)
		}
		mime := "text/javascript; charset=utf-8"
		if strings.HasSuffix(name, ".css") {
			mime = "text/css; charset=utf-8"
		}
		req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
		req.Host = "localhost:" + s.port
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != mime || !bytes.Equal(w.Body.Bytes(), want) {
			t.Errorf("%s returned %d %q (%d bytes)", name, w.Code, w.Header().Get("Content-Type"), w.Body.Len())
		}
	}
}

func TestConsoleTasksMount(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	// Send the page a real, redacted details response including a diff handle.
	s := Server{token: "fixture"}
	s.ConfigureDetails(DetailsSource{
		Scope: func(context.Context) string { return "RUN-1" },
		Details: func(context.Context) RunDetails {
			return RunDetails{Run: "RUN-1", Scope: "RUN-1", Tasks: []TaskEvidence{
				{Task: "T1", Title: "Parser", Verdict: "return", Reviewer: "peer", DiffSubject: "T1",
					Reasons: []string{"Check input for reader@example.com"}, Checks: []string{"lint — skipped", "tests — not run"}},
				{Task: "T2", Title: "Writer", Checks: []string{"format — failed"}},
			}}
		},
	})
	req := httptest.NewRequest(http.MethodGet, "/api/details?run=RUN-1", nil)
	req.Header.Set("Authorization", "Bearer fixture")
	w := httptest.NewRecorder()
	s.serveDetails(w, req)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "reader@example.com") {
		t.Fatalf("unexpected task details response (status %d)", w.Code)
	}
	cmd := exec.Command(node, "testdata/console-tasks-mount.cjs")
	cmd.Stdin = w.Body
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("console tasks mount: %v\n%s", err, out)
	}
}
