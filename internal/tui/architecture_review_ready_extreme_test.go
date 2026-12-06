//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
)

// reviewFixture is a Board whose architecture card is backed by a review
// the test builds: which contract a review was asked for, which review an
// Accept reached, and a gate to hold a start back.
type reviewFixture struct {
	w  *Workspace
	mu sync.Mutex
	// contract is the project contract waiting for the owner.
	contract *gateContract
	started  []string // digests a review was started for
	accepted []string // digests of the reviews an Accept reached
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
	t.Cleanup(func() { v2Cards.Delete(w) })
	f := &reviewFixture{w: w}
	origStart, origCurrent, origShown, origAccept, origRetry := architectureContractReviewStart, architectureSessionIsCurrent, architectureSessionShown, architectureSessionAccept, architecturePrepareRetry
	t.Cleanup(func() {
		architectureContractReviewStart, architectureSessionIsCurrent, architectureSessionShown, architectureSessionAccept, architecturePrepareRetry = origStart, origCurrent, origShown, origAccept, origRetry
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
	architectureSessionShown = func(*app.ArchitectureReviewSession) (app.ArchitectureView, bool) {
		return app.ArchitectureView{}, true
	}
	architectureSessionAccept = func(_ context.Context, s *app.ArchitectureReviewSession, _ *app.ArchitectureView) (json.RawMessage, error) {
		f.mu.Lock()
		f.accepted = append(f.accepted, s.SourceContractDigest)
		f.mu.Unlock()
		return nil, nil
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

// boardEnterTwice is the owner's Accept on the open card: Enter, then Enter
// again a moment later, read from the terminal.
func boardEnterTwice(t *testing.T, w *Workspace) {
	t.Helper()
	at := time.Now()
	for _, when := range []time.Time{at, at.Add(2 * confirmPause)} {
		ev := KeyEvent{Type: KeyEnter, At: when}
		w.countKey(ev)
		if !w.handleBoardKey(ev) {
			t.Fatalf("the card did not take Enter: %q", dvOutput(w))
		}
	}
}

func (f *reviewFixture) pane() string { return boardPane(f.w) }

func (f *reviewFixture) wait(t *testing.T, what string, ok func(pane string) bool) string {
	t.Helper()
	return waitBoardPane(t, f.w, what, ok)
}

func (f *reviewFixture) counts() (started, accepted []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.started...), append([]string(nil), f.accepted...)
}

func (f *reviewFixture) enterTwice(t *testing.T) {
	t.Helper()
	boardEnterTwice(t, f.w)
}

func (f *reviewFixture) waitAccepted(t *testing.T, digest string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, accepted := f.counts(); len(accepted) > 0 && accepted[len(accepted)-1] == digest {
			return
		}
		if time.Now().After(deadline) {
			_, accepted := f.counts()
			t.Fatalf("the Accept never reached the review of %s: accepted %v, answer %q", digest, accepted, dvOutput(f.w))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

const (
	paneReady     = "Enter, then Enter again a moment later, accepts it here"
	panePreparing = "The review is being prepared"
)

// neverBoth fails when the card offers the Accept and denies it at once, as
// the first live card did ("press Enter, then Enter again" over "Enter:
// nothing here").
func neverBoth(t *testing.T, pane string) {
	t.Helper()
	if strings.Contains(pane, "Enter: nothing here") {
		t.Fatalf("an architecture card says Enter does nothing here:\n%s", pane)
	}
	offers := strings.Contains(pane, paneReady)
	waits := strings.Contains(pane, panePreparing) || strings.Contains(pane, "could not be prepared") || strings.Contains(pane, "no review is open yet")
	if offers == waits {
		t.Fatalf("the card must say exactly one of ready and not ready (ready %v, not ready %v):\n%s", offers, waits, pane)
	}
}

// The first live trial: the owner had the requirements card open, confirmed
// it, and the architecture card took its place. Nothing prepared a review
// for it, so Enter did nothing for a minute and a half, until the card was
// closed and opened again. The card now prepares its review whatever
// brought it into focus, says so while it does, and accepts on the same
// open card. Auto and Manual take the same path.
func TestArchitectureCardPreparesItsReviewAndAcceptsWithoutReopening(t *testing.T) {
	for _, mode := range []string{"auto", "manual"} {
		t.Run(mode, func(t *testing.T) {
			f := newReviewFixture(t, mode == "manual")
			w := f.w
			hold := make(chan struct{})
			f.hold = hold
			f.submit(t, 1, "sha256:rev1")
			// Focus reaches the card by succession: o was never pressed on it.
			w.boardUI.decisionFocus, w.boardUI.decisionKey, w.boardUI.decisionRev = focusDecision, "", "architecture:wordcount-architecture:1:sha256:rev1"
			pane := f.wait(t, "the start of the review", func(string) bool { started, _ := f.counts(); return len(started) == 1 })
			neverBoth(t, pane)
			if !strings.Contains(pane, panePreparing) || !strings.Contains(pane, "Review link: the review is being prepared") || !strings.Contains(pane, "Enter: not yet; the review is being prepared") {
				t.Fatalf("the card does not say its review is being prepared:\n%s", pane)
			}
			// Enter while it is being prepared accepts nothing and says why.
			ev := KeyEvent{Type: KeyEnter, At: time.Now()}
			w.countKey(ev)
			w.handleBoardKey(ev)
			if w.v2PlanArmed() != "" || dvOutput(w) != architecturePreparing {
				t.Fatalf("Enter before the review was ready: armed %q, answer %q", w.v2PlanArmed(), dvOutput(w))
			}
			if w.boardUI.decisionFocus != focusDecision {
				t.Fatal("Enter before the review was ready closed the card")
			}
			close(hold)
			// The same open card changes by itself.
			pane = f.wait(t, "the ready card", func(p string) bool { return strings.Contains(p, paneReady) })
			neverBoth(t, pane)
			if !strings.Contains(pane, "token=review-of-sha256:rev1") || !strings.Contains(pane, "Enter: accept here") {
				t.Fatalf("the ready card:\n%s", pane)
			}
			f.enterTwice(t)
			f.waitAccepted(t, "sha256:rev1")
			if started, _ := f.counts(); len(started) != 1 {
				t.Fatalf("the review was started %d times: %v", len(started), started)
			}
		})
	}
}

// The second live trial: architecture revision 2 could never be accepted
// from the terminal. The review of revision 1 was still open, so the card
// of revision 2 showed that review's link, prepared nothing and offered no
// Enter. o, Enter, Enter accepts a revision as it accepts the first.
func TestArchitectureRevisionIsAcceptedFromTheTerminal(t *testing.T) {
	for _, mode := range []string{"auto", "manual"} {
		t.Run(mode, func(t *testing.T) {
			f := newReviewFixture(t, mode == "manual")
			w := f.w
			f.submit(t, 1, "sha256:rev1")
			if !dvKey(w, 'o') || w.boardUI.decisionFocus != focusDecision {
				t.Fatalf("o did not open the architecture card: %q", dvOutput(w))
			}
			f.wait(t, "the ready card of revision 1", func(p string) bool { return strings.Contains(p, paneReady) })
			f.enterTwice(t)
			f.waitAccepted(t, "sha256:rev1")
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
			if !ok || d.kind != decisionArchitecture || !strings.Contains(d.card.Title, "rev 2") {
				t.Fatalf("no card for revision 2: %+v", d.card)
			}
			if d.link != "" || d.card.Link != "" {
				t.Fatalf("the card of revision 2 shows the link of another review: %q", d.card.Link)
			}
			if !dvKey(w, 'o') || w.boardUI.decisionFocus != focusDecision {
				t.Fatalf("o did not open the card of revision 2: %q", dvOutput(w))
			}
			pane := f.wait(t, "the ready card of revision 2", func(p string) bool { return strings.Contains(p, paneReady) })
			neverBoth(t, pane)
			if !strings.Contains(pane, "token=review-of-sha256:rev2") || strings.Contains(pane, "review-of-sha256:rev1") {
				t.Fatalf("the card of revision 2 is not on its own review:\n%s", pane)
			}
			f.enterTwice(t)
			f.waitAccepted(t, "sha256:rev2")
			started, accepted := f.counts()
			if strings.Join(started, " ") != "sha256:rev1 sha256:rev2" || strings.Join(accepted, " ") != "sha256:rev1 sha256:rev2" {
				t.Fatalf("started %v, accepted %v", started, accepted)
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
	f.submit(t, 1, "sha256:rev1")
	if !dvKey(w, 'o') {
		t.Fatalf("o did not open the architecture card: %q", dvOutput(w))
	}
	saw := false
	pane := f.wait(t, "the ready card after a failed try", func(p string) bool {
		if strings.Contains(p, "The review could not be prepared: the Marshal chat is not running.") {
			saw = true
			neverBoth(t, p)
		}
		return strings.Contains(p, paneReady)
	})
	neverBoth(t, pane)
	if !saw {
		t.Fatal("the card never said why the review could not be prepared")
	}
	if started, _ := f.counts(); len(started) != 2 {
		t.Fatalf("the review was started %d times, want a failed try and one more: %v", len(started), started)
	}
	for _, n := range w.noteList() {
		if strings.Contains(n.Text, "Architecture view failed") {
			t.Fatalf("a try made for the open card was reported in Activity: %q", n.Text)
		}
	}
	f.enterTwice(t)
	f.waitAccepted(t, "sha256:rev1")
}
