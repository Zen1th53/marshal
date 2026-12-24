package webboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecturereview"
)

// The Board passes the review's own reads and operations to its page, and to
// nobody else: with the session, from its own origin, for the review the page
// shows. What the review refuses comes back in the review's words, and its
// address and key never do.
func TestReviewDoor(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	review, err := architecturereview.New(architecturereview.Config{
		Context: t.Context(), Project: "tasklist", ArchitectureID: "architecture-tasklist",
		StateDir: filepath.Join(t.TempDir(), "review"),
		Proposal: json.RawMessage(`{"title":"tasklist","purpose":"tasks","components":[{"id":"api","name":"api","technology":"Go","responsibility":"answers","files":["api.go"]},{"id":"store","name":"store","technology":"Go","responsibility":"keeps","files":["store.go"]}],"connections":[{"id":"api-store","source":"api","target":"store","label":"reads","protocol":"call"}],"constraints":[]}`),
		Builders: func(context.Context) []architecturereview.BuilderOption {
			return []architecturereview.BuilderOption{{ID: "claude", Available: true}, {ID: "codex", Reason: "signed out"}}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(review.Handler(token))
	defer upstream.Close()
	address := upstream.URL + "/?token=" + token
	s := &Server{addr: "127.0.0.1:12345", port: "12345", token: "secret", sink: new(sinkLog).act}
	const home = "http://127.0.0.1:12345"
	ask := func(method, path, bearer, origin, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, home+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+bearer)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if strings.Contains(w.Body.String(), token) || strings.Contains(w.Body.String(), upstream.URL) {
			t.Fatalf("%s %s tells the address of the review: %s", method, path, w.Body)
		}
		return w
	}
	key := "?key=" + reviewKey(address)
	if w := ask("GET", "/api/architecture/review/builders"+key, "secret", "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("no review is open: %d", w.Code)
	}
	s.ConfigureArchitectureReview(func() (string, bool, bool) { return address, false, true }, nil)

	var state map[string]any
	raw, _ := review.State()
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	choose := func(builder string) string {
		out, _ := json.Marshal(map[string]any{"protocol_version": state["protocol_version"], "action": "builder", "component_id": "api", "builder": builder,
			"revision": state["revision"], "digest": state["digest"], "ui_digest": state["ui_digest"], "language": state["language"]})
		return string(out)
	}
	for _, tc := range []struct {
		name, method, path, bearer, origin, body string
		want                                     int
		says                                     string
	}{
		{"a read", "GET", "builders" + key, "secret", "", "", 200, `"supported":true`},
		{"a read of the workspace", "GET", "workspace" + key, "secret", home, "", 200, `"digest"`},
		{"a part without code", "GET", "codeview" + key + "&part=api", "secret", "", "", 200, `"kind":"empty"`},
		{"an unknown part", "GET", "codeview" + key + "&part=nobody", "secret", "", "", 404, "no such part"},
		{"an unknown address", "GET", "roomy" + key, "secret", "", "", 404, "Not found."},
		{"no session", "GET", "builders" + key, "wrong", "", "", 401, ""},
		{"a foreign page reads", "GET", "builders" + key, "secret", "http://example.com", "", 403, "own origin"},
		{"another review", "GET", "builders?key=0000000000000000", "secret", "", "", 409, "Another architecture review"},
		{"no session acts", "POST", "act" + key, "wrong", home, choose("claude"), 401, ""},
		{"a page without an origin acts", "POST", "act" + key, "secret", "", choose("claude"), 403, "own origin"},
		{"a foreign page acts", "POST", "act" + key, "secret", "http://example.com", choose("claude"), 403, "own origin"},
		{"another review is acted on", "POST", "act?key=0000000000000000", "secret", home, choose("claude"), 409, "Another architecture review"},
		{"what the review refuses", "POST", "act" + key, "secret", home, choose("codex"), 409, "codex is unavailable: signed out"},
		{"an operation", "POST", "act" + key, "secret", home, choose("claude"), 200, `"builders":{"api":"claude"}`},
	} {
		if w := ask(tc.method, "/api/architecture/review/"+tc.path, tc.bearer, tc.origin, tc.body); w.Code != tc.want || !strings.Contains(w.Body.String(), tc.says) {
			t.Errorf("%s: %d %s, want %d with %q", tc.name, w.Code, w.Body, tc.want, tc.says)
		}
	}
	s.sink = nil
	if w := ask("POST", "/api/architecture/review/act"+key, "secret", home, choose("auto")); w.Code != http.StatusForbidden {
		t.Errorf("a Board that takes no actions took one: %d %s", w.Code, w.Body)
	}
}
