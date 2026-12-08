package webboard

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func TestPageIDsAreUnique(t *testing.T) {
	page, err := pageFS.ReadFile("page/index.html")
	if err != nil {
		t.Fatal(err)
	}
	// RawToken accepts the page's HTML void elements without matching end tags.
	html := xml.NewDecoder(bytes.NewReader(page))
	html.Strict = false
	html.Entity = xml.HTMLEntity
	seen := map[string]int{}
	for {
		line, _ := html.InputPos()
		token, err := html.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		tag, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		for _, attr := range tag.Attr {
			if attr.Name.Space != "" || !strings.EqualFold(attr.Name.Local, "id") {
				continue
			}
			if first, exists := seen[attr.Value]; exists {
				t.Errorf("index.html:%d: duplicate id %q (first at line %d)", line, attr.Value, first)
			} else {
				seen[attr.Value] = line
			}
		}
	}
}

func TestArchitectureEndpointAuthorization(t *testing.T) {
	s := &Server{addr: "127.0.0.1:12345", port: "12345", token: "secret"}
	called := false
	s.ConfigureArchitecture(func(context.Context) (architectureworkspace.Snapshot, error) {
		called = true
		return architectureworkspace.Snapshot{Title: "accepted"}, nil
	})
	for _, tc := range []struct {
		token, origin string
		want          int
	}{{"", "", 401}, {"wrong", "", 401}, {"secret", "http://example.com", 403}, {"secret", "", 200}} {
		req := httptest.NewRequest("GET", "http://127.0.0.1:12345/api/architecture", nil)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		response := httptest.NewRecorder()
		s.Handler().ServeHTTP(response, req)
		if response.Code != tc.want {
			t.Fatalf("%+v: %d", tc, response.Code)
		}
		if response.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
			t.Fatal("missing CSP")
		}
		if tc.want != http.StatusOK && called {
			t.Fatal("unauthenticated source read")
		}
	}
	if !called {
		t.Fatal("source never read")
	}
}
func TestArchitecturePageInteractions(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	if out, err := exec.Command(node, "testdata/architecture.cjs").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestArchitectureWorkspaceAvailability(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source ArchitectureSource
		want   int
	}{
		{"unconfigured", nil, http.StatusServiceUnavailable},
		{"nothing accepted", func(context.Context) (architectureworkspace.Snapshot, error) {
			return architectureworkspace.Snapshot{}, projectcontext.ErrReviewPending
		}, http.StatusNoContent},
		{"failed read", func(context.Context) (architectureworkspace.Snapshot, error) {
			return architectureworkspace.Snapshot{}, errors.New("private database error")
		}, http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{addr: "127.0.0.1:12345", port: "12345", token: "secret"}
			if tc.source != nil {
				s.ConfigureArchitecture(tc.source)
			}
			req := httptest.NewRequest("GET", "http://127.0.0.1:12345/api/architecture", nil)
			req.Header.Set("Authorization", "Bearer secret")
			res := httptest.NewRecorder()
			s.Handler().ServeHTTP(res, req)
			if res.Code != tc.want {
				t.Errorf("status = %d, want %d", res.Code, tc.want)
			}
			if strings.Contains(res.Body.String(), "private database error") {
				t.Error("response exposes the internal error")
			}
		})
	}
}

// A plain wheel over a diagram must chain to the page once the diagram hits its
// scroll end, so the diagram box may not contain overscroll.
func TestArchitectureScrollChainsToPage(t *testing.T) {
	css, err := pageFS.ReadFile("page/app.css")
	if err != nil {
		t.Fatal(err)
	}
	rules := regexp.MustCompile(`(?m)^\.aw-scroll\s*\{[^}]*\}`).FindAllString(string(css), -1)
	if len(rules) == 0 {
		t.Fatal(".aw-scroll rule missing")
	}
	for _, rule := range rules {
		if strings.Contains(rule, "overscroll-behavior") {
			t.Fatalf("diagram box traps page scrolling: %s", rule)
		}
	}
	if !strings.Contains(strings.Join(rules, ""), "touch-action:none") {
		t.Fatal("pointer drag needs touch-action:none on .aw-scroll")
	}
}

func TestFindingStatusPayload(t *testing.T) {
	for _, status := range []string{"open", "planned", "fixing", "fixed", "verified"} {
		p := SettingPayload{Value: status, Text: "checks/api.log"}
		if !validFindingStatusPayload(p) {
			t.Fatalf("refused %s", status)
		}
	}
	for _, p := range []SettingPayload{{Value: "verified"}, {Value: "fixed"}, {Value: "works"}, {Value: "planned", Key: "unexpected"}} {
		if validFindingStatusPayload(p) {
			t.Fatalf("accepted %+v", p)
		}
	}
}

func TestArchitectureHistoricalEndpoint(t *testing.T) {
	s := &Server{addr: "127.0.0.1:12345", port: "12345", token: "secret"}
	liveCalls, historyCalls := 0, 0
	s.ConfigureArchitecture(func(context.Context) (architectureworkspace.Snapshot, error) {
		liveCalls++
		return architectureworkspace.Snapshot{}, nil
	}, func(_ context.Context, kind string, revision int64) (architectureworkspace.Snapshot, error) {
		historyCalls++
		if kind != "THEN" || revision != 2 {
			t.Fatal("wrong revision")
		}
		return architectureworkspace.Snapshot{ReadOnly: true, Selected: &architectureworkspace.SetRef{Kind: kind, Revision: revision}}, nil
	})
	for _, query := range []string{"?kind=THEN&revision=2", "?kind=bad&revision=2", "?kind=NOW&revision=0", "?kind=NOW&revision=broken"} {
		req := httptest.NewRequest("GET", "http://127.0.0.1:12345/api/architecture"+query, nil)
		req.Header.Set("Authorization", "Bearer secret")
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, req)
		want := 400
		if query == "?kind=THEN&revision=2" {
			want = 200
		}
		if res.Code != want {
			t.Fatalf("%s: %d", query, res.Code)
		}
	}
	if liveCalls != 0 || historyCalls != 1 {
		t.Fatal("history ran live producers")
	}
}

const testReviewAddress = "http://127.0.0.1:41234/?token=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestArchitectureReviewEndpoint(t *testing.T) {
	s := &Server{addr: "127.0.0.1:12345", port: "12345", token: "secret"}
	get := func(token, origin, method string, sites ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:12345/api/architecture/review", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		for _, site := range sites {
			req.Header.Add("Sec-Fetch-Site", site)
		}
		response := httptest.NewRecorder()
		s.Handler().ServeHTTP(response, req)
		return response
	}
	if r := get("secret", "", "GET"); r.Code != 404 {
		t.Fatalf("no source: %d", r.Code)
	}
	live, readOnly := testReviewAddress, false
	s.ConfigureArchitectureReview(func() (string, bool, bool) { return live, readOnly, true }, nil)
	for _, tc := range []struct {
		token, origin, method string
		want                  int
	}{{"", "", "GET", 401}, {"wrong", "", "GET", 401}, {"secret", "http://example.com", "GET", 403}, {"secret", "null", "GET", 403}, {"secret", "", "POST", 405}, {"secret", "http://127.0.0.1:12345", "GET", 200}, {"secret", "", "GET", 200}} {
		r := get(tc.token, tc.origin, tc.method)
		if r.Code != tc.want {
			t.Fatalf("%+v: %d %s", tc, r.Code, r.Body)
		}
		if r.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
			t.Fatalf("%+v: missing CSP", tc)
		}
	}
	var body map[string]any
	if err := json.Unmarshal(get("secret", "", "GET").Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["url"] != testReviewAddress || body["readOnly"] != false || body["key"] != reviewKey(testReviewAddress) || len(body) != 3 {
		t.Fatalf("body %v", body)
	}
	for _, sites := range [][]string{{"same-site"}, {"cross-site"}, {"none"}, {""}, {"same-origin", "cross-site"}} {
		if r := get("secret", "http://127.0.0.1:12345", "GET", sites...); r.Code != 403 || strings.Contains(r.Body.String(), "token=") {
			t.Fatalf("Sec-Fetch-Site %q: %d %s", sites, r.Code, r.Body)
		}
	}
	for _, tc := range []struct {
		port string
		want int
	}{{"00", 404}, {"01", 200}, {"65535", 200}, {"65536", 404}, {"99999", 404}} {
		live = strings.Replace(testReviewAddress, ":41234/", ":"+tc.port+"/", 1)
		if r := get("secret", "", "GET", "same-origin"); r.Code != tc.want {
			t.Fatalf("port %s: %d, want %d", tc.port, r.Code, tc.want)
		}
	}
	live = testReviewAddress
	readOnly = true
	if err := json.Unmarshal(get("secret", "", "GET").Body.Bytes(), &body); err != nil || body["readOnly"] != true {
		t.Fatalf("read-only body %v %v", body, err)
	}
	// No live review, a foreign host, a wrong scheme, a short key, a trailing
	// newline or a widened address are all "none open".
	for _, bad := range []string{"", "http://localhost:41234/?token=" + testReviewAddress[len(testReviewAddress)-64:], "https://127.0.0.1:41234/?token=" + testReviewAddress[len(testReviewAddress)-64:], "http://10.0.0.1:41234/?token=" + testReviewAddress[len(testReviewAddress)-64:], testReviewAddress[:len(testReviewAddress)-1], testReviewAddress + "\n", testReviewAddress + "&x=1", "http://127.0.0.1:41234/x?token=" + testReviewAddress[len(testReviewAddress)-64:], "http://127.0.0.1:1/?token=" + testReviewAddress[len(testReviewAddress)-64:], "http://127.0.0.1:41234@evil.example/?token=" + testReviewAddress[len(testReviewAddress)-64:]} {
		live = bad
		if r := get("secret", "", "GET"); r.Code != 404 {
			t.Fatalf("address %q: %d", bad, r.Code)
		}
	}
	s.ConfigureArchitectureReview(func() (string, bool, bool) { return testReviewAddress, false, false }, nil)
	if r := get("secret", "", "GET"); r.Code != 404 {
		t.Fatalf("ok=false: %d", r.Code)
	}
}

func TestFrameCarriesReviewKeyNeverItsAddress(t *testing.T) {
	s := startTest(t, nil)
	frame := func() ([]byte, uint64) {
		t.Helper()
		body, seq, err := s.frame(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return body, seq
	}
	body, _ := frame()
	if strings.Contains(string(body), `"review":{`) {
		t.Fatalf("frame without a review has one: %s", body)
	}
	other := strings.Replace(testReviewAddress, "41234", "41235", 1)
	live := testReviewAddress
	s.ConfigureArchitectureReview(func() (string, bool, bool) { return live, true, true }, nil)
	body, seq := frame()
	text := string(body)
	if !strings.Contains(text, `"review":{"key":"`+reviewKey(testReviewAddress)+`","readOnly":true}`) {
		t.Fatalf("frame has no review key: %s", text)
	}
	if strings.Contains(text, "token=") || strings.Contains(text, "41234") || strings.Contains(text, testReviewAddress[len(testReviewAddress)-64:]) {
		t.Fatalf("frame carries the review address: %s", text)
	}
	if reviewKey(testReviewAddress) == reviewKey(other) || len(reviewKey(other)) != 16 {
		t.Fatal("review keys do not tell reviews apart")
	}
	live = other
	s.invalidateFrame()
	s.frameMu.Lock()
	s.lastBuilt = time.Time{}
	s.frameMu.Unlock()
	body, next := frame()
	if next == seq || !strings.Contains(string(body), reviewKey(other)) {
		t.Fatalf("a changed review kept the sequence %d: %s", seq, body)
	}
}

func TestContentSecurityPolicyFramesOnlyLoopbackAndStaysUnframeable(t *testing.T) {
	for _, want := range []string{"frame-src http://127.0.0.1:*;", "frame-ancestors 'none'", "default-src 'self'", "script-src 'self'"} {
		if !strings.Contains(contentSecurityPolicy, want) {
			t.Fatalf("CSP lacks %q: %s", want, contentSecurityPolicy)
		}
	}
	if strings.Count(contentSecurityPolicy, "frame-src") != 1 || strings.Contains(contentSecurityPolicy, "frame-src *") {
		t.Fatalf("CSP widened: %s", contentSecurityPolicy)
	}
}
