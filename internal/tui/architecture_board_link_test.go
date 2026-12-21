package tui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/webboard"
)

const architectureReviewFixtureURL = "http://127.0.0.1:12345/?token=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func assertArchitectureBoardTarget(t *testing.T, target, reviewURL string) *url.URL {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil || u.Fragment != "architecture" || !webLink.MatchString(target) || strings.Contains(target, "token=") {
		t.Fatalf("browser target is not a Board link at #architecture: %q (%v)", target, err)
	}
	if reviewURL != "" {
		review, err := url.Parse(reviewURL)
		if err != nil || u.Port() == review.Port() {
			t.Fatalf("browser target %q has the review's port", target)
		}
	}
	return u
}

func requireArchitectureReviewURL(t *testing.T, w *Workspace) string {
	t.Helper()
	s := w.liveArchitectureReview(ownerGate{})
	if s == nil || s.URL == "" {
		t.Fatal("no live architecture review")
	}
	return s.URL
}

func assertNoArchitectureResultLink(t *testing.T, result webboard.Result) {
	t.Helper()
	raw, err := json.Marshal(result)
	if err != nil || strings.Contains(string(raw), `"link":`) || strings.Contains(string(raw), "token=") {
		t.Fatalf("Web action disclosed a review link: %s (%v)", raw, err)
	}
}

func TestArchitectureTerminalOpensBoard(t *testing.T) {
	for _, entry := range []string{"card a", "command", "view o"} {
		t.Run(entry, func(t *testing.T) {
			w, _ := receiptTestWorkspace(t, "architecture-board")
			m := w.marshalSession()
			review := &app.ArchitectureReviewSession{URL: architectureReviewFixtureURL, Done: make(chan struct{})}
			m.architectureStart = func(context.Context, string, string) (*app.ArchitectureReviewSession, error) {
				return review, nil
			}
			opened := make(chan string, 1)
			m.architectureBrowser = func(_ context.Context, link string) error {
				if w.liveArchitectureReview(ownerGate{}) != review {
					t.Error("the Board could not see the review when the browser opened")
				}
				opened <- link
				return nil
			}
			switch entry {
			case "card a":
				d := v2Decision{kind: decisionArchitecture, gate: ownerGate{kind: decisionArchitecture}}
				if !w.handleV2DecisionKey(runeKey('a'), d) {
					t.Fatal("the card did not take a")
				}
			case "command":
				if _, err := w.ExecuteCommand(t.Context(), "/marshal architecture"); err != nil {
					t.Fatal(err)
				}
			case "view o":
				w.arch.snap = archSnapshot{Loaded: true, Status: app.ArchitectureStatus{Exists: true}}
				if !w.handleArchKey(runeKey('o')) {
					t.Fatal("the Architecture view did not take o")
				}
			}
			select {
			case target := <-opened:
				assertArchitectureBoardTarget(t, target, review.URL)
			case <-time.After(5 * time.Second):
				t.Fatalf("browser did not open: %q", quitAnswer(w))
			}
		})
	}
}

func TestWebArchitectureReviewUsesLiveSessions(t *testing.T) {
	w := emptyBoardWorkspace(t)
	t.Cleanup(w.Close)
	check := func(want string, readOnly bool) {
		t.Helper()
		if u, ro, ok := w.webArchitectureReview(); u != want || ro != readOnly || ok != (want != "") {
			t.Fatalf("review = %q, %v, %v, want %q, %v", u, ro, ok, want, readOnly)
		}
	}
	check("", false)
	if w.marshal != nil {
		t.Fatal("reading the review created a Marshal session")
	}
	m := w.marshalSession()
	pendingDone, mapDone := make(chan struct{}), make(chan struct{})
	pending := &app.ArchitectureReviewSession{URL: architectureReviewFixtureURL, Done: pendingDone}
	accepted := &app.ArchitectureReviewSession{URL: strings.Replace(pending.URL, ":12345", ":12346", 1), Done: mapDone}
	w.webTeam.review = accepted
	check(accepted.URL, true)
	m.architecture = pending
	check(pending.URL, false)
	close(pendingDone)
	check(accepted.URL, true)
	close(mapDone)
	check("", false)
}

func TestArchitectureCardLinkCachesUntilTheGateOrBoardChanges(t *testing.T) {
	// A desktop with a browser: since 0.9.2 a card on a machine with no
	// display (Linux CI) always links to the Board's Architecture, review
	// or not (architectureNoDisplay), so the link would outlive the review.
	// (displaySeams, inlined: its file builds on Linux only.)
	origOS, origEnv := v2GOOS, v2Getenv
	t.Cleanup(func() { v2GOOS, v2Getenv = origOS, origEnv })
	v2GOOS, v2Getenv = "darwin", func(string) string { return "" }
	w := emptyBoardWorkspace(t)
	t.Cleanup(w.Close)
	g := ownerGate{kind: decisionArchitecture, key: "architecture-1", contractDigest: "draft"}
	m := w.marshalSession()
	done := make(chan struct{})
	m.architecture = &app.ArchitectureReviewSession{URL: architectureReviewFixtureURL, Done: done, SourceContractDigest: g.contractDigest}
	if got := w.architectureCardLink(g); got != "" || w.webState().Running {
		t.Fatalf("painting without a Board server returned %q or started it", got)
	}
	srv, err := w.webBoardServer()
	if err != nil {
		t.Fatal(err)
	}
	first := w.architectureCardLink(g)
	u := assertArchitectureBoardTarget(t, first, architectureReviewFixtureURL)
	spend := func(want int) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+u.Host+"/api/session", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "http://"+u.Host)
		req.Header.Set("Authorization", "Bearer "+u.Query().Get("t"))
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != want {
			t.Fatalf("spending the card link returned %d, want %d", r.StatusCode, want)
		}
	}
	for range 50 {
		if got := w.architectureDecision(g, time.Now()).card.Link; got != first {
			t.Fatal("a repaint minted a new card link")
		}
	}
	spend(http.StatusOK)
	if got := w.architectureCardLink(g); got != first {
		t.Fatal("repainting a spent card link minted a new one")
	}
	// Since 0.9.2 the card has no copy key ("The terminal card opens
	// Architecture in the Web Board with o or Enter"; the link shown on the
	// card is copied by hand). The owner action that spends the card link
	// is that open: it takes a fresh Board link for the browser
	// (architectureBoardTarget, as o, Enter and /marshal architecture do),
	// and the card then shows another one.
	opened, err := w.architectureBoardTarget(architectureReviewFixtureURL)
	if err != nil || opened == first {
		t.Fatalf("opening the review did not take a fresh link: %q (%v)", opened, err)
	}
	assertArchitectureBoardTarget(t, opened, architectureReviewFixtureURL)
	second := w.architectureCardLink(g)
	if second == "" || second == first || second == opened {
		t.Fatal("the owner action did not invalidate the card link")
	}
	if again := w.architectureCardLink(g); again != second {
		t.Fatal("a repaint after the open minted yet another card link")
	}
	for _, note := range w.noteList() {
		if webLink.MatchString(note.Text) {
			t.Fatal("the link leaked to Activity")
		}
	}
	g.key = "architecture-2"
	third := w.architectureCardLink(g)
	if third == "" || third == second {
		t.Fatal("the card reused a link from a different gate")
	}
	g.contractDigest = "new-draft"
	m.mu.Lock()
	m.architecture = &app.ArchitectureReviewSession{URL: architectureReviewFixtureURL, Done: done, SourceContractDigest: g.contractDigest}
	m.mu.Unlock()
	if fourth := w.architectureCardLink(g); fourth == "" || fourth == third {
		t.Fatal("the card reused a link from a different digest")
	}
	srv.Close()
	if got := w.architectureCardLink(g); got != "" {
		t.Fatal("the card linked to a closed Board")
	}
	srv, err = w.webBoardServer()
	if err != nil {
		t.Fatal(err)
	}
	if got := assertArchitectureBoardTarget(t, w.architectureCardLink(g), architectureReviewFixtureURL); got.Host != srv.Addr() {
		t.Fatalf("the card did not use the restarted Board: %q", got.Host)
	}
	close(done)
	if got := w.architectureCardLink(g); got != "" {
		t.Fatal("the card showed a link after the review ended")
	}
}

func TestBoardLinkReplayRevokesBoardAndClosesReview(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "architecture-lockout")
	manualTestModel(t, w)
	enableManualPlanningForTest(t, w)
	w.marshalSession().architectureBrowser = func(context.Context, string) error { return nil }
	for _, command := range []string{"/goal create Document the interface", "/marshal architecture"} {
		if _, err := w.ExecuteCommand(t.Context(), command); err != nil {
			t.Fatal(err)
		}
	}
	review := w.liveArchitectureReview(ownerGate{})
	if review == nil {
		t.Fatal("no live review")
	}
	link, err := w.webBoardLink()
	if err != nil {
		t.Fatal(err)
	}
	board, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + board.Host
	request := func(method, path, bearer string, want int, body any) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, origin+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("Authorization", "Bearer "+bearer)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s %s returned %d, want %d", method, path, res.StatusCode, want)
		}
		if body != nil {
			if err := json.NewDecoder(res.Body).Decode(body); err != nil {
				t.Fatal(err)
			}
		}
	}
	var session struct{ Session string }
	secret := board.Query().Get("t")
	request(http.MethodPost, "/api/session", secret, 200, &session)
	var live struct{ URL string }
	request(http.MethodGet, "/api/architecture/review", session.Session, 200, &live)
	if live.URL != review.URL {
		t.Fatal("the authenticated Board did not return the live review")
	}
	manualReviewRequest(t, live.URL, false, nil)
	// v0.9.0: a spent or revoked one-use link answers 410 Gone with a
	// plain reason (webboard server "link-already-used").
	request(http.MethodPost, "/api/session", secret, http.StatusGone, nil)
	request(http.MethodGet, "/api/board", session.Session, 401, nil)
	request(http.MethodGet, "/api/architecture/review", session.Session, 401, nil)
	fresh, err := w.webBoardLink()
	if err != nil {
		t.Fatal(err)
	}
	recovery, err := url.Parse(fresh)
	if err != nil {
		t.Fatal(err)
	}
	request(http.MethodPost, "/api/session", recovery.Query().Get("t"), 200, nil)
	request(http.MethodGet, "/api/architecture/review", session.Session, 401, nil)
	select {
	case <-review.Done:
	default:
		t.Fatal("link replay did not close the live review")
	}
	u, err := url.Parse(live.URL)
	if err != nil {
		t.Fatal(err)
	}
	post, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+u.Host+"/api/review", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	post.Header.Set("Authorization", "Bearer "+u.Query().Get("token"))
	if res, err := http.DefaultClient.Do(post); err == nil {
		res.Body.Close()
		t.Fatalf("the revoked review listener still answered: %s", res.Status)
	}
}

func TestHostedArchitectureFragmentStaysInBrowserHandoff(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "hosted-architecture-handoff")
	w.UseHostBoard(func(context.Context) (string, error) { return "http://127.0.0.1:4242/?t=fresh", nil })
	m := w.marshalSession()
	review := &app.ArchitectureReviewSession{URL: architectureReviewFixtureURL, Done: make(chan struct{})}
	m.architecture = review
	target, err := w.architectureBoardTarget(review.URL)
	if err != nil || !strings.Contains(target, architectureHandoffFragment) {
		t.Fatal("the browser handoff is missing")
	}
	m.architectureBrowser = func(_ context.Context, link string) error { return errors.New(link) }
	if failure := openArchitectureBoardTarget(t.Context(), m.architectureBrowser, target); failure == nil || strings.Contains(failure.Error(), target) {
		t.Fatal("the opener error returned a hosted review address")
	}
	w.openManualReviewBrowser(t.Context(), m, review.URL)
	if !strings.Contains(w.ownerLinkAnswer(quitAnswer(w)), target) {
		t.Fatal("lost the hosted review destination")
	}
	notes := w.noteList()
	if len(notes) == 0 || !strings.Contains(notes[0].Text, "could not be opened") {
		t.Fatal("a failed browser handoff did not record Activity")
	}
	for _, msg := range []string{notes[0].Text, quitAnswer(w), architectureOpenedNote(target)} {
		if strings.Contains(msg, architectureHandoffFragment) || strings.Contains(msg, "token=") {
			t.Fatal("the hosted review address escaped the browser handoff")
		}
	}
	old := webLinkCopy
	t.Cleanup(func() { webLinkCopy = old })
	webLinkCopy = func(*Workspace, string) (bool, error) {
		t.Fatal("the hosted handoff reached the terminal clipboard writer")
		return false, nil
	}
	before := quitAnswer(w)
	if w.handleV2DecisionKey(runeKey('c'), v2Decision{kind: decisionArchitecture}) || quitAnswer(w) != before {
		t.Fatal("the retired copy key acted on the hosted review")
	}
}

type hostBoardTestSubscription struct {
	events chan control.Event
}

func (s hostBoardTestSubscription) Events() <-chan control.Event { return s.events }
func (s hostBoardTestSubscription) Close()                       {}

type hostBoardDisconnectClient struct {
	control.Client
	subscribed chan chan control.Event
}

func (c hostBoardDisconnectClient) Subscribe(ctx context.Context, _ control.Cursor) (control.Subscription, error) {
	events := make(chan control.Event)
	select {
	case c.subscribed <- events:
		return hostBoardTestSubscription{events}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestHostedBoardDisconnectClearsReviewOrigin(t *testing.T) {
	w := emptyBoardWorkspace(t)
	t.Cleanup(w.Close)
	linkErr := false
	w.UseHostBoard(func(context.Context) (string, error) {
		if linkErr {
			return "", errors.New("host unavailable")
		}
		return "http://127.0.0.1:4242/?t=fresh", nil
	})
	client := hostBoardDisconnectClient{subscribed: make(chan chan control.Event)}
	w.AttachExecutionClient(client)
	subscription := func() chan control.Event {
		t.Helper()
		select {
		case events := <-client.subscribed:
			return events
		case <-time.After(5 * time.Second):
			t.Fatal("the host event subscription did not start")
			return nil
		}
	}
	first := subscription()
	refresh := func() {
		t.Helper()
		if _, err := w.webBoardLink(); err != nil || len(w.webBoardOrigins()) != 1 {
			t.Fatalf("the host origin was not established: %v", err)
		}
	}
	refresh()
	close(first)
	second := subscription()
	defer close(second)
	if len(w.webBoardOrigins()) != 0 || w.webState().Running {
		t.Fatal("a disconnected host was still trusted")
	}
	refresh()
	linkErr = true
	if _, err := w.webBoardLink(); err == nil || len(w.webBoardOrigins()) != 0 {
		t.Fatal("a failed host link request kept the old origin")
	}
}

func TestArchitectureBoardOriginsAndHostedFallback(t *testing.T) {
	local := emptyBoardWorkspace(t)
	t.Cleanup(local.Close)
	if got := local.webBoardOrigins(); len(got) != 0 || local.webState().Running || local.webBoardIsRemote() {
		t.Fatalf("origins before Board starts: %v", got)
	}
	srv, err := local.webBoardServer()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"http://" + srv.Addr(), "http://" + strings.Replace(srv.Addr(), "127.0.0.1:", "localhost:", 1)}
	if got := local.webBoardOrigins(); !slices.Equal(got, want) {
		t.Fatalf("local origins = %v, want %v", got, want)
	}

	remote := emptyBoardWorkspace(t)
	t.Cleanup(remote.Close)
	const host = "127.0.0.1:4242"
	const link = "http://" + host + "/?t=one-use"
	remote.UseHostBoard(func(context.Context) (string, error) { return link, nil })
	if !remote.webBoardIsRemote() || len(remote.webBoardOrigins()) != 0 {
		t.Fatal("the host origin is known before a link is fetched")
	}
	target, err := remote.architectureBoardTarget(architectureReviewFixtureURL)
	data, ok := strings.CutPrefix(target, link+"#architecture/r=")
	encoded, decodeErr := base64.RawURLEncoding.DecodeString(data)
	if err != nil || !ok || decodeErr != nil || string(encoded) != architectureReviewFixtureURL {
		t.Fatalf("hosted fallback = %q, %v, decode: %v", target, err, decodeErr)
	}
	if got := remote.webBoardOrigins(); !slices.Equal(got, []string{"http://" + host}) {
		t.Fatalf("hosted origins: %v", got)
	}
	remote.marshalSession().architecture = &app.ArchitectureReviewSession{URL: architectureReviewFixtureURL, Done: make(chan struct{})}
	if got := remote.architectureCardLink(ownerGate{}); got != "" {
		t.Fatalf("the card minted a hosted link: %q", got)
	}
}

func TestWebArchitectureOpenPreparesWithoutBrowser(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "architecture-web-open")
	m := w.marshalSession()
	m.architectureStart = func(context.Context, string, string) (*app.ArchitectureReviewSession, error) {
		return &app.ArchitectureReviewSession{URL: architectureReviewFixtureURL, Done: make(chan struct{})}, nil
	}
	m.architectureBrowser = func(context.Context, string) error {
		t.Error("the Web choice launched a browser")
		return nil
	}
	result := w.webDecideNow(v2Decision{}, &webboard.Decision{}, webboard.Choice{ID: "architecture.open"}, webboard.Action{})
	if result.Status != "started" || result.Text != "Preparing the review; it shows in the Architecture section." {
		t.Fatalf("Web choice returned %+v", result)
	}
	assertNoArchitectureResultLink(t, result)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if u, _, ok := w.webArchitectureReview(); ok && u == architectureReviewFixtureURL {
			return
		}
	}
	t.Fatal("the Web choice did not prepare the review")
}
