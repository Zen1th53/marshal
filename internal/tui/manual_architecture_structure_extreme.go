//go:build !governed

package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/model"
)

// manualStructureArchitecture is a Manual "draft the architecture" order on
// a project with no accepted architecture: MARSHAL drafts the structure from
// the code with no model (seconds, not a hidden model turn of many minutes),
// registers it as the pending revision and prepares its review, so the
// Board's Accept names a revision that exists and opens. A revision already
// waiting is opened instead of drafting another. ok is false when this path
// does not apply (an architecture is accepted, or the project has no source
// file to draft parts from): the caller keeps its own path.
func (w *Workspace) manualStructureArchitecture(ctx context.Context) (session *app.ArchitectureReviewSession, reply string, ok bool, err error) {
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	if rt == nil || w.store == nil {
		return nil, "", false, nil
	}
	if _, digest := rt.AcceptedArchitecture(ctx); digest != "" {
		return nil, "", false, nil
	}
	started := time.Now()
	pending, err := w.readPendingContract(ctx)
	if err != nil {
		return nil, "", true, structureDraftFailure("The pending architecture could not be read", err, structureDraftReadNext)
	}
	var draft app.StructureDraft
	if pending == nil {
		draft, err = rt.RegisterProjectStructureDraft(ctx)
		if errors.Is(err, archconform.ErrNoSource) {
			return nil, "", false, nil
		}
		if err != nil {
			return nil, "", true, structureDraftFailure("Drafting the architecture from the code failed", err, structureDraftAgainNext)
		}
		if pending, err = w.readPendingContract(ctx); err != nil {
			return nil, "", true, structureDraftFailure("The drafted architecture was stored but could not be read back", err, structureDraftReadNext)
		}
		if pending == nil {
			return nil, "", true, plainSentence("The drafted architecture was not stored, so there is nothing to Accept. "+structureDraftAgainNext, nil)
		}
	}
	drafted := time.Since(started)
	// The review is prepared before the Board reads the stored revision, and
	// the try is recorded for its digest, so a failure keeps From you from
	// offering an Accept that cannot open (architectureAcceptPending).
	w.beginStructureReviewPrepare(pending.Digest)
	session, err = w.openStructureReview(rt, pending.Digest)
	w.architecturePrepared(pending.Digest, session, err)
	w.refreshGates(ctx)
	if err != nil {
		return nil, "", true, plainSentence(fmt.Sprintf("Revision %d of the architecture is stored, but its review could not be prepared: %s No Accept is offered until it opens. Press a on the Board to try again; if it fails again, restart Marshal from the project folder and press a.", pending.Revision, architectureCause(err)), err)
	}
	if draft.Registered {
		parts := fmt.Sprintf("%d parts, each a directory", draft.Parts)
		if draft.Parts == 1 {
			parts = "1 part, the project's directory"
		}
		reply = fmt.Sprintf("Drafted the architecture from the code in %s with no model: %s, with the dependencies their imports have; no part is described yet. Revision %d waits for your Accept: press a on the Board to open its review in the Web Board, then Accept.",
			structureDraftClock(drafted), parts, pending.Revision)
		w.auditArchitectureDraft(pending.Revision, draft.Parts, drafted)
	} else {
		reply = fmt.Sprintf("Revision %d of the architecture already waits for your Accept, so no new draft was made. Press a on the Board to open its review in the Web Board, then Accept.", pending.Revision)
	}
	return session, reply, true, nil
}

// The next step a failed Manual structure draft gives the owner in the chat.
const (
	structureDraftAgainNext = "Ask the chat again to draft the architecture, or type /marshal architecture on the Board; if it fails again, the details are in .marshal/logs/tui-errors.log."
	structureDraftReadNext  = "Marshal could not read its project state: restart Marshal from the project folder, then ask the chat again or type /marshal architecture on the Board."
)

// structureDraftFailure is a failed draft as the chat shows it: what failed,
// its cause in one line, and the owner's next step. The cause stays in the
// error chain for errors.Is and the log.
func structureDraftFailure(what string, err error, next string) error {
	return plainSentence(what+": "+architectureCause(err)+" "+next, err)
}

// beginStructureReviewPrepare records a try to prepare the review of digest,
// so architecturePrepared keeps its outcome for the Board.
func (w *Workspace) beginStructureReviewPrepare(digest string) {
	w.gates.mu.Lock()
	prev := w.gates.prepare
	next := archPrepare{digest: digest, running: true, at: time.Now()}
	if prev.digest == digest {
		next.failed = prev.failed
	}
	w.gates.prepare = next
	w.gates.mu.Unlock()
}

// openStructureReview prepares the review of the pending contract digest in
// the workspace's lifetime (not the order's: the review outlives the
// command) and makes it the session's live review.
func (w *Workspace) openStructureReview(rt *app.Runtime, digest string) (*app.ArchitectureReviewSession, error) {
	m := w.marshalSession()
	m.mu.Lock()
	existing := m.architecture
	m.mu.Unlock()
	if architectureReviewLive(existing) && existing.SourceContractDigest == digest {
		return existing, nil
	}
	if existing != nil {
		// The project-level review holds one lease: an earlier review is
		// closed before the new one takes it.
		if err := existing.Close(); err != nil {
			return nil, err
		}
		m.mu.Lock()
		if m.architecture == existing {
			m.architecture = nil
		}
		m.mu.Unlock()
	}
	viewCtx := w.workers.context()
	session, err := w.startContractReview(viewCtx, rt, digest)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, errors.New("architecture review session was not created")
	}
	m.mu.Lock()
	m.architecture = session
	m.manualArchitectureGoal = model.GoalContract{}
	m.mu.Unlock()
	w.architectureReviewChanged()
	if !w.startBackground(viewCtx, func(ctx context.Context) {
		select {
		case <-ctx.Done():
		case <-session.Done:
		}
		_ = session.Close()
		m.mu.Lock()
		if m.architecture == session {
			m.architecture = nil
		}
		m.mu.Unlock()
	}) {
		_ = session.Close()
		return nil, errors.New("workspace is closing")
	}
	return session, nil
}
