package architecturereview

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestHandlerRejectsHostileLayoutAndPath(t *testing.T) {
	r := builderReview(t, filepath.Join(t.TempDir(), "state"), nil, nil)
	token := "fixture-security-token-long-enough"
	payload := `</script><script>alert(1)</script>`
	for _, tc := range []struct {
		path        string
		status      int
		contentType string
	}{
		{"/?token=" + token + "&layout=" + url.QueryEscape(payload), http.StatusBadRequest, "application/json; charset=utf-8"},
		{"/?token=" + token + "&layout=roomy&layout=" + url.QueryEscape(payload), http.StatusBadRequest, "application/json; charset=utf-8"},
		{"/" + url.PathEscape(payload), http.StatusForbidden, "application/json; charset=utf-8"},
		{"/?token=" + token, http.StatusOK, "text/html; charset=utf-8"},
		{"/?token=" + token + "&layout=classic", http.StatusOK, "text/html; charset=utf-8"},
		{"/?token=" + token + "&layout=roomy", http.StatusOK, "text/html; charset=utf-8"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			q := httptest.NewRequest(http.MethodGet, "http://localhost"+tc.path, nil)
			q.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			r.Handler(token).ServeHTTP(w, q)
			if w.Code != tc.status || w.Header().Get("Content-Type") != tc.contentType {
				t.Fatalf("status=%d content-type=%q body=%s", w.Code, w.Header().Get("Content-Type"), w.Body)
			}
			if strings.Contains(w.Body.String(), payload) {
				t.Fatal("response contains unescaped payload")
			}
		})
	}
}

func TestHandlerEscapesRequestDerivedJSONError(t *testing.T) {
	r := builderReview(t, filepath.Join(t.TempDir(), "state"), nil, nil)
	payload := `<script>alert(1)</script>`
	r.config.History = func(_ context.Context, _ int64) (json.RawMessage, error) {
		return nil, fmt.Errorf("unknown path %s", payload)
	}
	token := "fixture-security-token-long-enough"
	q := httptest.NewRequest(http.MethodGet, "http://localhost/api/history", nil)
	q.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	r.Handler(token).ServeHTTP(w, q)
	if w.Code != http.StatusNotFound || w.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("unexpected response: %d %v", w.Code, w.Header())
	}
	if strings.Contains(w.Body.String(), payload) {
		t.Fatal("response contains unescaped payload")
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["error"] != "unknown path "+payload {
		t.Fatalf("escaped response changed JSON value: %v", body)
	}
}

func frameReview(t *testing.T, ancestors func() []string) *Review {
	t.Helper()
	view, err := GenericLayouts(proposalFixture())
	if err != nil {
		t.Fatal(err)
	}
	r, err := New(Config{Context: t.Context(), Project: "fixture", ArchitectureID: "architecture-fixture", StateDir: filepath.Join(t.TempDir(), "state"), Proposal: proposalFixture(), Layouts: view, FrameAncestors: ancestors})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestReviewPageFrameAncestors(t *testing.T) {
	token := "fixture-security-token-long-enough"
	serve := func(r *Review, path string) *httptest.ResponseRecorder {
		q := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555"+path, nil)
		q.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.Handler(token).ServeHTTP(w, q)
		return w
	}
	page := "/?token=" + token
	ancestorsOf := func(w *httptest.ResponseRecorder) string {
		csp := w.Header().Get("Content-Security-Policy")
		i := strings.Index(csp, "frame-ancestors ")
		if i < 0 {
			t.Fatalf("no frame-ancestors in %q", csp)
		}
		return csp[i+len("frame-ancestors "):]
	}
	none := frameReview(t, nil)
	w := serve(none, page)
	if w.Code != http.StatusOK || w.Header().Get("X-Frame-Options") != "DENY" || ancestorsOf(w) != "'none'" {
		t.Fatalf("no hook: %d xfo=%q csp=%q", w.Code, w.Header().Get("X-Frame-Options"), w.Header().Get("Content-Security-Policy"))
	}
	hooked := frameReview(t, func() []string { return []string{"http://127.0.0.1:4321", "http://localhost:4321"} })
	w = serve(hooked, page)
	if w.Code != http.StatusOK || w.Header().Get("X-Frame-Options") != "" || ancestorsOf(w) != "http://127.0.0.1:4321 http://localhost:4321" {
		t.Fatalf("hook: %d xfo=%q csp=%q", w.Code, w.Header().Get("X-Frame-Options"), w.Header().Get("Content-Security-Policy"))
	}
	for _, path := range []string{"/api/review", "/api/builders"} {
		if w = serve(hooked, path); w.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatalf("%s lost X-Frame-Options: %q", path, w.Header().Get("X-Frame-Options"))
		}
	}
	// A wrong token is an error response, not the page: still DENY.
	if w = serve(hooked, "/?token=wrong"); w.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("refused page response is frameable")
	}
	for _, bad := range []string{"https://x", "http://10.0.0.1:1", "http://127.0.0.1:1; script-src *", "http://127.0.0.1:1 *", "*", "http://127.0.0.1", "http://127.0.0.1:123456", "http://127.0.0.1:1/", "http://127.0.0.1:1\n", "", "null", "http://[::1]:1"} {
		r := frameReview(t, func() []string { return []string{bad} })
		w = serve(r, page)
		if ancestorsOf(w) != "'none'" || w.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatalf("origin %q accepted: xfo=%q csp=%q", bad, w.Header().Get("X-Frame-Options"), w.Header().Get("Content-Security-Policy"))
		}
	}
	// One bad entry is dropped; the good one stays.
	mixed := frameReview(t, func() []string { return []string{"*", "http://127.0.0.1:4321"} })
	if w = serve(mixed, page); ancestorsOf(w) != "http://127.0.0.1:4321" {
		t.Fatalf("mixed: %q", w.Header().Get("Content-Security-Policy"))
	}
	// More than four origins is refused as a whole.
	many := frameReview(t, func() []string {
		return []string{"http://127.0.0.1:1", "http://127.0.0.1:2", "http://127.0.0.1:3", "http://127.0.0.1:4", "http://127.0.0.1:5"}
	})
	if w = serve(many, page); ancestorsOf(w) != "'none'" || w.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("five origins: %q", w.Header().Get("Content-Security-Policy"))
	}
}

func TestReviewPostStillRefusesForeignOrigin(t *testing.T) {
	token := "fixture-security-token-long-enough"
	r := frameReview(t, func() []string { return []string{"http://127.0.0.1:4321"} })
	body := `{"protocol_version":1,"action":"approve"}`
	for _, origin := range []string{"http://127.0.0.1:4321", "http://localhost:4321", "null"} {
		q := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5555/api/review", strings.NewReader(body))
		q.Header.Set("Authorization", "Bearer "+token)
		q.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		r.Handler(token).ServeHTTP(w, q)
		if w.Code != http.StatusForbidden {
			t.Fatalf("Origin %q on POST /api/review: %d, want 403", origin, w.Code)
		}
	}
}
