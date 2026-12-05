package webboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
)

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
