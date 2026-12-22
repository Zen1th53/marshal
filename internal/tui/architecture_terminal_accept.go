package tui

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
)

// architectureSessionIsCurrent reports whether review s still shows the
// project contract in force; tests replace it.
var architectureSessionIsCurrent = func(w *Workspace, ctx context.Context, s *app.ArchitectureReviewSession) (bool, error) {
	return w.architectureSessionCurrent(ctx, s)
}

// architectureContractReviewStart is a test's seam for the review of the
// pending project contract with digest; nil builds it from that contract,
// with no model turn (startContractReview).
var architectureContractReviewStart func(w *Workspace, ctx context.Context, rt *app.Runtime, digest string) (*app.ArchitectureReviewSession, error)

// startContractReview builds the review of the pending project contract
// with digest, the same way in Auto and in Manual.
func (w *Workspace) startContractReview(ctx context.Context, rt *app.Runtime, digest string) (*app.ArchitectureReviewSession, error) {
	if start := architectureContractReviewStart; start != nil {
		return start(w, ctx, rt, digest)
	}
	return w.startManualContractReview(ctx, rt, digest)
}

// liveArchitectureReview is the live review for gate g, nil when none is
// open. It is read, never made, and cheap enough for every paint of the card.
func (w *Workspace) liveArchitectureReview(g ownerGate) *app.ArchitectureReviewSession {
	w.mu.RLock()
	m := w.marshal
	w.mu.RUnlock()
	if m == nil {
		return nil
	}
	m.mu.Lock()
	s := m.architecture
	m.mu.Unlock()
	if !architectureReviewLive(s) || g.contractDigest != "" && s.SourceContractDigest != g.contractDigest {
		return nil
	}
	return s
}

// noBrowserCtxKey marks a context whose architecture review is prepared
// without opening any browser.
type noBrowserCtxKey struct{}

func withoutBrowser(ctx context.Context) context.Context {
	return context.WithValue(ctx, noBrowserCtxKey{}, true)
}

// architectureBrowserWanted reports whether a review prepared under ctx for
// occurrence may open the browser: only for the owner's own key or command.
// The Marshal's request (an occurrence, or a proposal it made) only prepares
// the review; the owner opens it in the Web Board.
func architectureBrowserWanted(ctx context.Context, occurrence string) bool {
	if occurrence != "" || isAutomaticProposalContext(ctx) {
		return false
	}
	off, _ := ctx.Value(noBrowserCtxKey{}).(bool)
	return !off
}

// The review behind an architecture card. A card for a submitted project
// contract (a first architecture or a revision) is accepted on the review
// built from exactly that contract. That review needs no model turn, so the
// Board prepares it by itself, without a browser, whenever the owner has
// the card open and no such review is up: when o opened the card, when the
// card took the focus from the one before it (the requirements), when a
// revision replaced the contract while an earlier review was still open,
// and again after a try that failed. The card says which of the three it
// is (ready, being prepared, could not be prepared) and changes by itself.

// architecturePrepareRetry is how long a failed preparation rests before
// the open card tries again, and architecturePrepareStale how long a try
// may run before another may start; tests shorten the first.
var architecturePrepareRetry = 3 * time.Second

const architecturePrepareStale = time.Minute

// archPrepare is the preparation of the review for one project contract.
type archPrepare struct {
	digest  string    // the contract the review is built from
	running bool      // a try is under way
	failed  string    // why the last try made no review, in plain words
	at      time.Time // when the last try began
}

// archReviewState is what the card says about its review.
type archReviewState struct {
	// contract is set for the card of a submitted project contract: its
	// review is prepared here.
	contract bool
	ready    bool
	failed   string
}

// quietPrepareCtxKey marks a context whose review is prepared for the card
// the owner has open: a failure is shown on that card, not in Activity.
type quietPrepareCtxKey struct{}

func architecturePreparedQuietly(ctx context.Context) bool {
	quiet, _ := ctx.Value(quietPrepareCtxKey{}).(bool)
	return quiet
}

// architectureReviewState is the state of the review behind gate g.
func (w *Workspace) architectureReviewState(g ownerGate) archReviewState {
	st := archReviewState{contract: g.contractDigest != "", ready: w.liveArchitectureReview(g) != nil}
	if st.ready || !st.contract {
		return st
	}
	if w.attachedWindow() {
		r := w.attached.review(g.contractDigest)
		st.ready, st.failed = r.Ready, r.Failed
		return st
	}
	w.gates.mu.Lock()
	if p := w.gates.prepare; p.digest == g.contractDigest {
		st.failed = p.failed
		if p.running && p.failed == "" && time.Since(p.at) >= 25*time.Second {
			st.failed = "The review server has not started after 25 seconds."
		}
	}
	w.gates.mu.Unlock()
	return st
}

// architectureGateLink is the private address of the review gate g is
// accepted on, "" while none is up: never the link of the review of an
// earlier revision.
func (w *Workspace) architectureGateLink(g ownerGate) string {
	if s := w.liveArchitectureReview(g); s != nil {
		return s.URL
	}
	return ""
}

// ensureArchitectureReview prepares the review of gate g in the background
// when none is up, without a browser. It returns at once and is safe on
// every paint of the open card: one try runs at a time, and a failed one
// rests architecturePrepareRetry unless now is set (the owner's own key).
// A card with no project contract behind it (the Marshal's request to open
// a drafted architecture) is never prepared here: that takes a model turn
// and the owner's a.
func (w *Workspace) ensureArchitectureReview(g ownerGate, now bool) {
	if w.attachedWindow() {
		return // the host prepares it
	}
	if g.kind != decisionArchitecture || g.contractDigest == "" || w.liveArchitectureReview(g) != nil {
		return
	}
	w.gates.mu.Lock()
	p := w.gates.prepare
	if p.digest == g.contractDigest {
		age := time.Since(p.at)
		if p.running && age < architecturePrepareStale || !p.running && !now && age < architecturePrepareRetry {
			w.gates.mu.Unlock()
			return
		}
	}
	next := archPrepare{digest: g.contractDigest, running: true, at: time.Now()}
	if p.digest == g.contractDigest {
		next.failed = p.failed
	}
	w.gates.prepare = next
	w.gates.mu.Unlock()
	digest := g.contractDigest
	if !w.startBackground(w.workers.context(), func(ctx context.Context) {
		ctx = context.WithValue(withoutBrowser(ctx), quietPrepareCtxKey{}, true)
		if _, err := w.marshalArchitectureBound(ctx, "", "", digest); err != nil {
			// Nothing was started: this try is over.
			w.architecturePrepared(digest, nil, err)
			return
		}
		// A review that was up already ends this try; a start, made here
		// or under way for another request, reports when it ends.
		if s := w.liveArchitectureReview(g); s != nil {
			w.architecturePrepared(digest, s, nil)
		}
	}) {
		w.architecturePrepared(digest, nil, errors.New("Marshal is closing"))
	}
}

// architecturePrepared ends a try to prepare a review: digest names the
// project contract it was built from ("" for a review bound to none). The
// card repaints; a failure is kept for it in plain words and logged once;
// and while the card stays open it tries again after
// architecturePrepareRetry.
func (w *Workspace) architecturePrepared(digest string, session *app.ArchitectureReviewSession, err error) {
	w.gates.mu.Lock()
	p := &w.gates.prepare
	waiting := p.digest != ""
	was := p.failed
	p.running = false
	failed := ""
	if digest != "" && p.digest == digest {
		switch {
		case err == nil || session != nil:
		case errors.Is(err, model.ErrConflict):
			// The contract was replaced or settled while its review was
			// being built; the card follows the one in force.
			failed = "the architecture changed while its review was being prepared."
		default:
			failed = architectureCause(err)
		}
		p.failed = failed
	}
	w.gates.mu.Unlock()
	if failed != "" && failed != was {
		w.logTUIError("prepare the architecture review", err)
	}
	if errors.Is(err, model.ErrConflict) {
		// The card may still name a contract another one replaced.
		w.refreshGatesSoon()
	}
	w.requestRepaint()
	if !waiting || session != nil {
		return
	}
	// The open card's next paint tries again when no review came up.
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		t := time.NewTimer(architecturePrepareRetry)
		defer t.Stop()
		select {
		case <-ctx.Done():
		case <-t.C:
			w.requestRepaint()
		}
	})
}
