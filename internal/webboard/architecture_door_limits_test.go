package webboard

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One request of the page is one request to the review: the body as it was, the
// answer as it was, asked again the next time. A review that has gone is said
// plainly.
func TestReviewDoorPassesOneRequestUnchanged(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	type seen struct{ method, address, bearer, origin, body string }
	var asked []seen
	answer := `{"error":"first <b>answer</b>"}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		raw, _ := io.ReadAll(q.Body)
		asked = append(asked, seen{q.Method, q.URL.String(), q.Header.Get("Authorization"), q.Header.Get("X-Marshal-Board-Origin"), string(raw)})
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, answer)
	}))
	defer upstream.Close()
	address := upstream.URL + "/?token=" + key
	const home = "http://127.0.0.1:12345"
	s := &Server{addr: "127.0.0.1:12345", port: "12345", token: "secret", sink: new(sinkLog).act}
	live := true
	s.ConfigureArchitectureReview(func() (string, bool, bool) { return address, false, live }, nil)
	ask := func(method, path, bearer, body string) *httptest.ResponseRecorder {
		q := httptest.NewRequest(method, home+reviewDoorPath+path+"?revision=3&token=other&key="+reviewKey(address), strings.NewReader(body))
		q.Header.Set("Authorization", "Bearer "+bearer)
		q.Header.Set("Origin", home)
		q.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, q)
		return w
	}

	body := `{"action":"accept",  "digest":"x"}`
	if w := ask("POST", "act", "secret", body); w.Code != http.StatusConflict || w.Body.String() != answer || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("the answer was changed: %d %q %v", w.Code, w.Body, w.Header())
	}
	want := seen{"POST", "/api/review", "Bearer " + key, home, body}
	if len(asked) != 1 || asked[0] != want {
		t.Fatalf("the review was asked %+v, want once %+v", asked, want)
	}
	answer = `{"second":true}`
	if w := ask("GET", "history", "secret", ""); w.Body.String() != answer || len(asked) != 2 || asked[1].address != "/api/history?revision=3" {
		t.Fatalf("a read gave %q after %+v", w.Body, asked)
	}

	// The review's own key opens nothing on the Board, nor does no key.
	for _, bearer := range []string{key, ""} {
		if w := ask("POST", "act", bearer, body); w.Code != http.StatusUnauthorized {
			t.Errorf("bearer %q: %d %s", bearer, w.Code, w.Body)
		}
	}
	// A name the review does not have, a closed review and one that is gone.
	if w := ask("GET", "nobody", "secret", ""); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "Not found.") {
		t.Errorf("unknown name: %d %s", w.Code, w.Body)
	}
	live = false
	if w := ask("POST", "act", "secret", body); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "No architecture review is open.") {
		t.Errorf("closed review: %d %s", w.Code, w.Body)
	}
	if len(asked) != 2 {
		t.Errorf("a refused request reached the review: %+v", asked[2:])
	}
	live = true
	upstream.Close()
	if w := ask("POST", "act", "secret", body); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "The review did not answer.") {
		t.Errorf("a review that is gone: %d %s", w.Code, w.Body)
	}
}

// The way to the review is for the page alone: no other package of Marshal, so
// no tool of an agent or a worker, names it, and the servers of the agents'
// tools do not have the Board in them.
func TestReviewDoorIsForThePageAlone(t *testing.T) {
	files := 0
	for _, root := range []string{"..", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files++
			dir := filepath.Base(filepath.Dir(path))
			if dir != "webboard" && strings.Contains(string(raw), "api/architecture/review") {
				t.Errorf("%s names the page's way to the review", path)
			}
			if (dir == "mcp" || strings.HasSuffix(dir, "mcp")) && strings.Contains(string(raw), `internal/webboard"`) {
				t.Errorf("%s: a tool server of the agents has the Board", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 500 {
		t.Fatalf("only %d files were read", files)
	}
}
