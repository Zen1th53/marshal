package tui

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/architecturereview"
)

// The owner's Accept of the architecture, given on the Board's architecture
// card (o, then Enter twice). It is the browser's Accept, not a copy of it:
// the review page's own approve action runs in process
// (ArchitectureReviewSession.Accept), so the same checks refuse it, the same
// hooks record the owner's instruction for the pending project contract and
// apply it, and the same approval is saved. Only an owner key reaches it: no
// slash command, Marshal proposal or file does.

// architectureAccepting is the footer while the terminal Accept runs.
const architectureAccepting = "Accepting the architecture…"

// architectureAcceptWait bounds how long the terminal Accept waits for the
// review to be ready when none was open yet.
var architectureAcceptWait = 60 * time.Second

// architectureSessionAccept runs the review's own Accept, bound to shown
// when the owner armed it on an open review; tests replace it.
var architectureSessionAccept = func(ctx context.Context, s *app.ArchitectureReviewSession, shown *app.ArchitectureView) (json.RawMessage, error) {
	return s.AcceptShown(ctx, shown)
}

// armedArchitecture is the open review an Accept was armed on and what it
// showed then.
type armedArchitecture struct {
	session *app.ArchitectureReviewSession
	shown   app.ArchitectureView
}

// armArchitecture captures what the open review for gate g shows now, nil
// when none is open: the second Enter accepts exactly that, and a revision
// or builder change in between is refused rather than accepted unseen.
func (w *Workspace) armArchitecture(g ownerGate) *armedArchitecture {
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
	shown, ok := s.Shown()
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
	if errors.Is(err, context.DeadlineExceeded) {
		return "the review did not get ready in time; press a to open it, or try again."
	}
	return plainArchitectureError(err)
}

// acceptArchitectureSession accepts the review of gate g, preparing it
// first (without a browser) when none is open. armed, when the Accept was
// armed on an open review, binds it to what that review showed then.
func (w *Workspace) acceptArchitectureSession(ctx context.Context, g ownerGate, armed *armedArchitecture) error {
	session, err := w.architectureSessionFor(ctx, g)
	if err != nil {
		return err
	}
	var shown *app.ArchitectureView
	if armed != nil {
		if session != armed.session {
			// Another review replaced the one the owner armed on.
			return architecturereview.ErrChangedSinceShown
		}
		shown = &armed.shown
	}
	boardAccepts.Store(w, true)
	_, err = architectureSessionAccept(ctx, session, shown)
	return err
}

// architectureSessionFor is the open review for gate g: the live one when it
// shows g's contract, otherwise one prepared now without a browser.
func (w *Workspace) architectureSessionFor(ctx context.Context, g ownerGate) (*app.ArchitectureReviewSession, error) {
	ctx, cancel := context.WithTimeout(ctx, architectureAcceptWait)
	defer cancel()
	asked := false
	for {
		m := w.marshalSession()
		m.mu.Lock()
		s, starting := m.architecture, m.architectureStarting
		m.mu.Unlock()
		if s != nil {
			select {
			case <-s.Done:
				s = nil
			default:
			}
		}
		match := s != nil && (g.contractDigest == "" || s.SourceContractDigest == g.contractDigest)
		if !starting {
			switch {
			case match && asked:
				return s, nil
			case match:
				// The live review may still show an older revision;
				// preparing it again closes a stale one.
				if w.store == nil || w.runtime == nil {
					return s, nil
				}
				if current, err := w.architectureSessionCurrent(ctx, s); err == nil && current {
					return s, nil
				}
			case asked:
				return nil, errors.New("the architecture review could not be prepared; press a to open it and see why")
			}
			if manual, err := w.manualMode(ctx); err != nil {
				return nil, err
			} else if manual && g.contractDigest == "" {
				// Manual drafts its architecture only on the owner's order:
				// an Accept never starts that turn.
				return nil, errors.New("no architecture review is open; press a to open it first")
			}
			asked = true
			if _, err := w.marshalArchitectureBound(withoutBrowser(ctx), "", "", g.contractDigest); err != nil {
				return nil, err
			}
			continue
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}
