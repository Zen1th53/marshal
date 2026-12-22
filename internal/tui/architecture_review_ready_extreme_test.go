//go:build !governed

package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
)

// reviewFixture is a Board whose architecture card is backed by a fake review. It
// records the requested digest and can delay the start.
type reviewFixture struct {
	w  *Workspace
	mu sync.Mutex
	// contract is the project contract waiting for the owner.
	contract *gateContract
	started  []string // digests a review was started for
	hold     chan struct{}
	fail     error
}

func newReviewFixture(t *testing.T, manual bool) *reviewFixture {
	t.Helper()
	name := "arch-ready-auto"
	if manual {
		name = "arch-ready-manual"
	}
	w, _ := receiptTestWorkspace(t, name)
	if manual {
		enableManualPlanningForTest(t, w)
	}
	w.theme = NewTheme(ThemeNoColor, true, false)
	w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	w.homeBoard = true
	if _, err := w.webBoardServer(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v2Cards.Delete(w) })
	f := &reviewFixture{w: w}
	origStart, origCurrent, origRetry := architectureContractReviewStart, architectureSessionIsCurrent, architecturePrepareRetry
	t.Cleanup(func() {
		architectureContractReviewStart, architectureSessionIsCurrent, architecturePrepareRetry = origStart, origCurrent, origRetry
	})
	// Registered last, so it runs first: no background try reads a seam
	// while it is being put back.
	t.Cleanup(w.Close)
	architecturePrepareRetry = 30 * time.Millisecond
	architectureContractReviewStart = func(_ *Workspace, ctx context.Context, _ *app.Runtime, digest string) (*app.ArchitectureReviewSession, error) {
		f.mu.Lock()
		f.started = append(f.started, digest)
		hold, fail := f.hold, f.fail
		f.fail = nil
		f.mu.Unlock()
		if hold != nil {
			select {
			case <-hold:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if fail != nil {
			return nil, fail
		}
		return &app.ArchitectureReviewSession{URL: "http://127.0.0.1:1/?token=review-of-" + digest, Done: make(chan struct{}), SourceContractDigest: digest}, nil
	}
	architectureSessionIsCurrent = func(_ *Workspace, _ context.Context, s *app.ArchitectureReviewSession) (bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.contract != nil && s.SourceContractDigest == f.contract.Digest, nil
	}
	w.gateContractSource = func(context.Context) (*gateContract, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.contract == nil {
			return nil, nil
		}
		c := *f.contract
		return &c, nil
	}
	return f
}

// submit is the Marshal submitting revision rev of the architecture.
func (f *reviewFixture) submit(t *testing.T, rev int64, digest string) {
	t.Helper()
	f.mu.Lock()
	f.contract = &gateContract{ID: "wordcount-architecture", Revision: rev, Digest: digest, Purpose: "Count words.", Submitted: time.Now()}
	f.mu.Unlock()
	f.w.refreshGates(t.Context())
}

// boardPane paints the Board and returns its text with the open card.
func boardPane(w *Workspace) string {
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: time.Now()}
	return strings.Join(w.paintHome(v, 200, 60), "\n")
}

// waitBoardPane paints the Board until ok accepts what it shows.
func waitBoardPane(t *testing.T, w *Workspace, what string, ok func(pane string) bool) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		pane := boardPane(w)
		if ok(pane) {
			return pane
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never came; the card:\n%s", what, pane)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f *reviewFixture) wait(t *testing.T, what string, ok func(pane string) bool) string {
	t.Helper()
	return waitBoardPane(t, f.w, what, ok)
}

func (f *reviewFixture) starts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.started...)
}

const (
	paneReady     = "Review link: http://"
	panePreparing = "The review is being prepared"
)

func assertBrowserOnlyArchitecture(t *testing.T, pane string) {
	t.Helper()
	if strings.Contains(pane, "Enter:") || !strings.Contains(pane, architectureWebBoardLine) {
		t.Fatalf("architecture card must direct acceptance to the browser:\n%s", pane)
	}
}

func TestArchitectureCardPreparesItsReviewWithoutReopening(t *testing.T) {
	for _, mode := range []string{"auto", "manual"} {
		t.Run(mode, func(t *testing.T) {
			f := newReviewFixture(t, mode == "manual")
			w := f.w
			opened := make(chan string, 1)
			w.marshalSession().architectureBrowser = func(_ context.Context, url string) error { opened <- url; return nil }
			hold := make(chan struct{})
			f.hold = hold
			f.submit(t, 1, "sha256:rev1")
			// Focus reaches the card by succession: o was never pressed on it.
			w.boardUI.decisionFocus, w.boardUI.decisionKey, w.boardUI.decisionRev = focusDecision, "", "architecture:wordcount-architecture:1:sha256:rev1"
			pane := f.wait(t, "the start of the review", func(string) bool { started := f.starts(); return len(started) == 1 })
			assertBrowserOnlyArchitecture(t, pane)
			if !strings.Contains(pane, panePreparing) || !strings.Contains(pane, paneReady) {
				t.Fatalf("the card does not say its review is being prepared:\n%s", pane)
			}
			// Enter requests the browser while the review is being prepared.
			ev := KeyEvent{Type: KeyEnter, At: time.Now().Add(handCardSettles)}
			w.countKey(ev)
			w.handleBoardKey(ev)
			if w.v2PlanArmed() != "" || dvOutput(w) != architectureOpening {
				t.Fatalf("Enter before the review was ready: armed %q, answer %q", w.v2PlanArmed(), dvOutput(w))
			}
			if w.boardUI.decisionFocus != focusDecision {
				t.Fatal("Enter before the review was ready closed the card")
			}
			close(hold)
			// The same open card changes by itself.
			pane = f.wait(t, "the ready card", func(p string) bool { return strings.Contains(p, paneReady) && !strings.Contains(p, panePreparing) })
			assertBrowserOnlyArchitecture(t, pane)
			if !strings.Contains(pane, "#architecture") || strings.Contains(pane, "token=") {
				t.Fatalf("the ready card:\n%s", pane)
			}

			select {
			case link := <-opened:
				assertArchitectureBoardTarget(t, link, "")
			case <-time.After(3 * time.Second):
				t.Fatal("Enter did not open the prepared review")
			}
			if started := f.starts(); len(started) != 1 {
				t.Fatalf("the review was started %d times: %v", len(started), started)
			}
		})
	}
}

// A revision gets its own review link even while the prior review is open.
func TestArchitectureRevisionLinksToItsOwnReview(t *testing.T) {
	for _, mode := range []string{"auto", "manual"} {
		t.Run(mode, func(t *testing.T) {
			f := newReviewFixture(t, mode == "manual")
			w := f.w
			f.submit(t, 1, "sha256:rev1")
			w.runBoardAction(t.Context(), "home.decide")
			if w.boardUI.decisionFocus != focusDecision {
				t.Fatalf("Decide did not open the architecture card: %q", dvOutput(w))
			}
			f.wait(t, "the ready card of revision 1", func(p string) bool { return strings.Contains(p, paneReady) && !strings.Contains(p, panePreparing) })
			firstLink := w.architectureCardLink(w.ownerGates(nil)[0])

			w.closeDecisionFocus()
			m := w.marshalSession()
			m.mu.Lock()
			first := m.architecture
			m.mu.Unlock()
			if first == nil || first.SourceContractDigest != "sha256:rev1" {
				t.Fatalf("the review of revision 1 is not the open one: %+v", first)
			}

			// The Marshal submits revision 2 while that review is still open.
			f.submit(t, 2, "sha256:rev2")
			d, ok := w.v2DecisionNow(time.Now())
			if !ok || d.kind != decisionArchitecture || !(strings.Contains(d.card.Title, "rev 2") || strings.Contains(d.card.Title, "revision 2")) {
				t.Fatalf("no card for revision 2: %+v", d.card)
			}
			if d.card.Link == firstLink || d.card.Link != "" && !strings.HasSuffix(d.card.Link, "#architecture") {
				t.Fatalf("the card of revision 2 shows the link of another review: %q", d.card.Link)
			}
			w.runBoardAction(t.Context(), "home.decide")
			if w.boardUI.decisionFocus != focusDecision {
				t.Fatalf("Decide did not open the card of revision 2: %q", dvOutput(w))
			}
			pane := f.wait(t, "the ready card of revision 2", func(p string) bool { return strings.Contains(p, paneReady) && !strings.Contains(p, panePreparing) })
			assertBrowserOnlyArchitecture(t, pane)
			if !strings.Contains(pane, "#architecture") || strings.Contains(pane, "token=") || strings.Contains(pane, firstLink) {
				t.Fatalf("the card of revision 2 is not on its own review:\n%s", pane)
			}

			if started := f.starts(); strings.Join(started, " ") != "sha256:rev1 sha256:rev2" {
				t.Fatalf("started %v", started)
			}
			m.mu.Lock()
			now := m.architecture
			m.mu.Unlock()
			if now == nil || now == first || now.SourceContractDigest != "sha256:rev2" {
				t.Fatalf("the open review is not the one of revision 2: %+v", now)
			}
		})
	}
}

// A review that cannot be prepared says why on the card, in plain words and
// not in Activity, and the open card tries again by itself.
func TestArchitectureCardSaysWhyItsReviewIsNotReadyAndTriesAgain(t *testing.T) {
	f := newReviewFixture(t, false)
	w := f.w
	f.fail = errors.New("the Marshal chat is not running")
	firstTry := make(chan struct{})
	f.hold = firstTry
	f.submit(t, 1, "sha256:rev1")
	// Since v0.9.4 ("One screen, few keys") Decide is a Ctrl+K action.
	w.runBoardAction(t.Context(), "home.decide")
	if w.boardUI.decisionFocus != focusDecision {
		t.Fatalf("Decide did not open the architecture card: %q", dvOutput(w))
	}
	close(firstTry)
	saw := false
	pane := f.wait(t, "the ready card after a failed try", func(p string) bool {
		if strings.Contains(p, "The review could not be prepared: the Marshal chat is not running.") {
			saw = true
			assertBrowserOnlyArchitecture(t, p)
		}
		return strings.Contains(p, paneReady) && w.architectureGateLink(w.ownerGates(nil)[0]) != ""
	})
	assertBrowserOnlyArchitecture(t, pane)
	if !saw {
		t.Fatal("the card never said why the review could not be prepared")
	}
	if started := f.starts(); len(started) != 2 {
		t.Fatalf("the review was started %d times, want a failed try and one more: %v", len(started), started)
	}
	for _, n := range w.noteList() {
		if strings.Contains(n.Text, "Architecture view failed") {
			t.Fatalf("a try made for the open card was reported in Activity: %q", n.Text)
		}
	}

}

func submitBrowserArchitectureAccept(t *testing.T, link string) (int, map[string]json.RawMessage) {
	t.Helper()
	target, err := url.Parse(link)
	if err != nil {
		t.Fatal("invalid review link")
	}
	token := target.Query().Get("token")
	target.RawQuery = ""
	call := func(method, path string, body []byte) (int, map[string]json.RawMessage) {
		t.Helper()
		target.Path = path
		req, err := http.NewRequestWithContext(t.Context(), method, target.String(), bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var data map[string]json.RawMessage
		if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, data
	}
	status, state := call(http.MethodGet, "/api/review", nil)
	if status != http.StatusOK {
		t.Fatalf("read architecture review: status %d", status)
	}
	status, design := call(http.MethodGet, "/api/design", nil)
	if status != http.StatusOK {
		t.Fatalf("read design review: status %d", status)
	}
	payload := map[string]json.RawMessage{"action": json.RawMessage(`"approve"`)}
	for _, key := range []string{"protocol_version", "revision", "digest", "builders_digest", "language", "ui_digest"} {
		if value := state[key]; value != nil {
			payload[key] = value
		}
	}
	if digest := design["digest"]; digest != nil {
		payload["design_digest"] = digest
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return call(http.MethodPost, "/api/review", raw)
}
