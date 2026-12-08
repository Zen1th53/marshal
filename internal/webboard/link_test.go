package webboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// spend posts link's secret to /api/session as the owner's page does.
func spend(t *testing.T, s *Server, secret string) *http.Response {
	t.Helper()
	q, err := http.NewRequest(http.MethodPost, "http://"+s.Addr()+"/api/session", nil)
	if err != nil {
		t.Fatal(err)
	}
	q.Header.Set("Origin", "http://"+s.Addr())
	if secret != "" {
		q.Header.Set("Authorization", "Bearer "+secret)
	}
	r, err := noRedirect.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Body.Close() })
	return r
}

func linkSecret(t *testing.T, s *Server) string {
	t.Helper()
	link, err := s.Link()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("t")
}

// The link's secret is not the API secret: a process that read the link
// (the footer, the browser opener's argv, the history) cannot call the API
// with it.
func TestLinkSecretIsNotAnAPISecret(t *testing.T) {
	s := startTest(t, nil)
	secret := linkSecret(t, s)
	for _, path := range []string{"/api/board", "/api/events"} {
		if r := get(t, s, "GET", path, "", secret); r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s with the link secret: %d", path, r.StatusCode)
		}
	}
	if r := get(t, s, "POST", "/api/act", "", secret); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/api/act with the link secret: %d", r.StatusCode)
	}
}

// A replay revokes access. Only a fresh terminal link restores it.
// Each Link is a fresh one, so two opens (two tabs) each have their own.
func TestLinkReplayRefusedUntilOwnerRecovers(t *testing.T) {
	s := startTest(t, nil)
	secret := linkSecret(t, s)
	second := linkSecret(t, s)
	if second == secret {
		t.Fatal("two opens got the same link")
	}
	r := spend(t, s, secret)
	var got struct {
		Session string `json:"session"`
	}
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil || r.StatusCode != http.StatusOK || got.Session == "" {
		t.Fatalf("spend: %d %v %+v", r.StatusCode, err, got)
	}
	checkHeaders(t, "spend", r)
	if r := get(t, s, "GET", "/api/board", "", got.Session); r.StatusCode != http.StatusOK {
		t.Fatalf("the page's API secret: %d", r.StatusCode)
	}
	// A second tab opened from its own link joins without shutting the
	// first out.
	if r := spend(t, s, second); r.StatusCode != http.StatusOK {
		t.Fatalf("the second tab's link: %d", r.StatusCode)
	}
	if r := get(t, s, "GET", "/api/board", "", got.Session); r.StatusCode != http.StatusOK {
		t.Fatalf("a second tab shut the first out: %d", r.StatusCode)
	}
	_, stream := openStream(t, s, got.Session)
	if _, ok := nextBoard(t, stream, frameWait*3); !ok {
		t.Fatal("no initial board event")
	}
	fresh := linkSecret(t, s)
	if fresh == secret {
		t.Fatal("a spent link was handed out again")
	}
	r = spend(t, s, secret)
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a spent link was accepted again: %d", r.StatusCode)
	}
	var refusal Result
	if err := json.NewDecoder(r.Body).Decode(&refusal); err != nil || refusal.Code != "link-already-used" ||
		!strings.Contains(refusal.Text, "already used") || !strings.Contains(refusal.Text, "Press w in the terminal") {
		t.Fatalf("refusal %+v %v", refusal, err)
	}
	for _, path := range []string{"/api/board", "/api/events", "/api/memory", "/api/memory/record", "/api/report", "/api/architecture/review", "/api/details"} {
		if r := get(t, s, "GET", path, "", got.Session); r.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s still accepted the revoked bearer: %d", path, r.StatusCode)
		}
	}
	if r := get(t, s, "POST", "/api/act", "", got.Session); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("the revoked session could still send actions: %d", r.StatusCode)
	}
	select {
	case event := <-stream:
		if event.event != "link-reused" || !strings.Contains(event.data, "Press w") {
			t.Fatalf("existing stream sent event %q, want link-reused", event.event)
		}
	case <-time.After(frameWait * 3):
		t.Fatal("existing stream did not report revocation")
	}
	select {
	case event, ok := <-stream:
		if ok {
			t.Fatalf("revoked stream stayed open: %+v", event)
		}
	case <-time.After(frameWait * 3):
		t.Fatal("revoked stream did not close")
	}
	oldSession := got.Session
	// The owner opens a fresh link and is in again.
	if r := spend(t, s, fresh); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("pre-replay unused link remained valid: %d", r.StatusCode)
	}
	r = spend(t, s, linkSecret(t, s))
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("fresh link: %d %v", r.StatusCode, err)
	}
	if r := get(t, s, "GET", "/api/board", "", got.Session); r.StatusCode != http.StatusOK {
		t.Fatalf("the fresh page's API secret: %d", r.StatusCode)
	}
	if r := get(t, s, "GET", "/api/board", "", oldSession); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("recovery kept the previous credential valid: %d", r.StatusCode)
	}
	if r := spend(t, s, secret); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("known spent link: %d", r.StatusCode)
	}
	if r := get(t, s, "GET", "/api/board", "", got.Session); r.StatusCode != http.StatusOK {
		t.Fatalf("a replay from an earlier session revoked the fresh bearer: %d", r.StatusCode)
	}

}

func TestReplayRefusesReportAlreadyBeingBuilt(t *testing.T) {
	s := startTest(t, nil)
	started, resume := make(chan struct{}), make(chan struct{})
	s.ConfigureReport(func(ctx context.Context) (ReportView, error) {
		close(started)
		select {
		case <-resume:
			return ReportView{ID: "MR-ABCDEFGH", FileName: "marshal-report-MR-ABCDEFGH.md", Text: "private report"}, nil
		case <-ctx.Done():
			return ReportView{}, ctx.Err()
		}
	})
	secret := linkSecret(t, s)
	var session struct{ Session string }
	if err := json.NewDecoder(spend(t, s, secret).Body).Decode(&session); err != nil || session.Session == "" {
		t.Fatalf("spend: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	q, err := http.NewRequestWithContext(ctx, "GET", "http://"+s.Addr()+"/api/report", nil)
	if err != nil {
		t.Fatal(err)
	}
	q.Header.Set("Authorization", "Bearer "+session.Session)
	done := make(chan int, 1)
	go func() {
		r, err := noRedirect.Do(q)
		if err != nil {
			done <- 0
			return
		}
		defer r.Body.Close()
		done <- r.StatusCode
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("report build did not start")
	}
	if r := spend(t, s, secret); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replay: %d", r.StatusCode)
	}
	close(resume)
	if status := <-done; status != http.StatusUnauthorized {
		t.Fatalf("in-flight report was not refused: %d", status)
	}
}

// /api/session takes only POST from the Board's own origin with a known link.
func TestSessionRefusals(t *testing.T) {
	s := startTest(t, nil)
	secret := linkSecret(t, s)
	for _, bad := range []string{"", "x", strings.Repeat("A", len(secret)), secret[:len(secret)-1], s.token} {
		if r := spend(t, s, bad); r.StatusCode != http.StatusUnauthorized {
			t.Errorf("spend %q: %d", bad, r.StatusCode)
		}
	}
	if r := get(t, s, "GET", "/api/session", "", secret); r.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/session: %d", r.StatusCode)
	}
	q, _ := http.NewRequest(http.MethodPost, "http://"+s.Addr()+"/api/session", nil)
	q.Header.Set("Origin", "http://evil.example")
	q.Header.Set("Authorization", "Bearer "+secret)
	r, err := noRedirect.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Errorf("foreign origin: %d", r.StatusCode)
	}
	// None of the refusals spent the link.
	if r := spend(t, s, secret); r.StatusCode != http.StatusOK {
		t.Fatalf("the link was spent by a refusal: %d", r.StatusCode)
	}
}
