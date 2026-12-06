package tui

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/architecturereview"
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
		if current, err := w.architectureSessionCurrent(ctx, live); err != nil {
			return err
		} else if !current {
			return architecturereview.ErrChangedSinceShown
		}
	}
	boardAccepts.Store(w, true)
	_, err := architectureSessionAccept(ctx, live, &armed.shown)
	return err
}
