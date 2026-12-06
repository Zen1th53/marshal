package tui

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/model"
)

// The owner's Accept of the architecture, given on the Board's architecture
// card (o, then Enter, and Enter again a moment later). It is the browser's Accept, not a copy of it:
// the review page's own approve action runs in process
// (ArchitectureReviewSession.Accept), so the same checks refuse it, the same
// hooks record the owner's instruction for the pending project contract and
// apply it, and the same approval is saved. Only an owner key reaches it: no
// slash command, Marshal proposal or file does.

// architectureAccepting is the footer while the terminal Accept runs.
const architectureAccepting = "Accepting the architecture…"

// architectureNotShown answers Enter on an architecture card with no review
// open: there is nothing shown to accept.
const architectureNotShown = "No architecture review is open, so nothing here can be accepted yet: press a to open it, read it, then press Enter, and Enter again a moment later."

// architecturePreparing answers Enter on an architecture card whose review
// is still being prepared: nothing was accepted, and the card says when
// Enter accepts.
const architecturePreparing = "The architecture review is being prepared, so nothing was accepted yet. The card changes by itself when it is ready: then press Enter, and Enter again a moment later."

// errArchitectureNotShown refuses an Accept that was not armed on an open
// review.
var errArchitectureNotShown = errors.New("no architecture review was open when you pressed Enter, so nothing was accepted; press a to open it, then Enter, and Enter again a moment later")

// architectureSessionAccept runs the review's own Accept, bound to shown
// when the owner armed it on an open review; tests replace it.
var architectureSessionAccept = func(ctx context.Context, s *app.ArchitectureReviewSession, shown *app.ArchitectureView) (json.RawMessage, error) {
	return s.AcceptShown(ctx, shown)
}

// architectureSessionShown is what review s shows now; tests replace it.
var architectureSessionShown = func(s *app.ArchitectureReviewSession) (app.ArchitectureView, bool) {
	return s.Shown()
}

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

// armedArchitecture is the open review an Accept was armed on and what it
// showed then.
type armedArchitecture struct {
	session *app.ArchitectureReviewSession
	shown   app.ArchitectureView
}

// liveArchitectureReview is the live review for gate g, nil when none is
// open: only then can Enter on its card arm the Accept. It is read, never
// made, and cheap enough for every paint of the card.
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
	if s == nil || g.contractDigest != "" && s.SourceContractDigest != g.contractDigest {
		return nil
	}
	select {
	case <-s.Done:
		return nil
	default:
	}
	return s
}

// armArchitecture captures what the open review for gate g shows now, nil
// when none is open: the second Enter accepts exactly that, and a revision
// or builder change in between is refused rather than accepted unseen.
func (w *Workspace) armArchitecture(g ownerGate) *armedArchitecture {
	s := w.liveArchitectureReview(g)
	if s == nil {
		return nil
	}
	shown, ok := architectureSessionShown(s)
	if !ok {
		return nil
	}
	return &armedArchitecture{session: s, shown: shown}
}

// boardAccepts marks a workspace whose next saved Accept came from the
// Board, so browserAccepted names where the owner accepted.
var boardAccepts sync.Map

// noBrowserCtxKey marks a context whose architecture review is prepared
// without opening any browser.
type noBrowserCtxKey struct{}

func withoutBrowser(ctx context.Context) context.Context {
	return context.WithValue(ctx, noBrowserCtxKey{}, true)
}

// architectureBrowserWanted reports whether a review prepared under ctx for
// occurrence may open the browser: only for the owner's own key or command.
// The Marshal's request (an occurrence, or a proposal it made) only prepares
// the review; the owner opens it with a or accepts it with o.
func architectureBrowserWanted(ctx context.Context, occurrence string) bool {
	if occurrence != "" || isAutomaticProposalContext(ctx) {
		return false
	}
	off, _ := ctx.Value(noBrowserCtxKey{}).(bool)
	return !off
}

// acceptArchitectureHere runs the owner's Accept for gate g off the input
// loop and says how it went.
func (w *Workspace) acceptArchitectureHere(g ownerGate, armed *armedArchitecture) {
	w.memoryAnswer(architectureAccepting, false)
	if !w.startBackground(w.workers.context(), func(ctx context.Context) {
		err := w.acceptArchitectureSession(ctx, g, armed)
		if err != nil {
			boardAccepts.Delete(w)
			w.logTUIError("accept the architecture on the Board", err)
			w.memoryAnswer("The architecture was not accepted: "+architectureAcceptError(err), true)
			return
		}
		w.clearAnswer(architectureAccepting)
		w.memoryAnswer("Architecture accepted.", false)
	}) {
		w.memoryAnswer("The architecture was not accepted: Marshal is closing.", true)
	}
}

// architectureAcceptError is a refused Accept in plain words: the page's
// own refusals are already sentences for the owner.
func architectureAcceptError(err error) string {
	return plainArchitectureError(err)
}

// acceptArchitectureSession accepts the review of gate g the owner armed
// the Accept on, bound to what it showed then. It never prepares a review:
// with none armed (no review was open at the first Enter) it refuses, and a
// review that closed, was replaced or no longer shows the current project
// contract is refused as changed.
func (w *Workspace) acceptArchitectureSession(ctx context.Context, g ownerGate, armed *armedArchitecture) error {
	if armed == nil || armed.session == nil {
		return errArchitectureNotShown
	}
	session := w.marshalSession()
	session.mu.Lock()
	live := session.architecture
	session.mu.Unlock()
	if live != armed.session || g.contractDigest != "" && live.SourceContractDigest != g.contractDigest {
		// Another review replaced the one the owner armed on.
		return architecturereview.ErrChangedSinceShown
	}
	select {
	case <-live.Done:
		return architecturereview.ErrChangedSinceShown
	default:
	}
	if w.store != nil && w.runtime != nil {
		// The review may show a project contract a newer one replaced.
		if current, err := architectureSessionIsCurrent(w, ctx, live); err != nil {
			return err
		} else if !current {
			return architecturereview.ErrChangedSinceShown
		}
	}
	boardAccepts.Store(w, true)
	_, err := architectureSessionAccept(ctx, live, &armed.shown)
	return err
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
	w.gates.mu.Lock()
	if p := w.gates.prepare; p.digest == g.contractDigest {
		st.failed = p.failed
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
			failed = plainArchitectureError(err)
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
