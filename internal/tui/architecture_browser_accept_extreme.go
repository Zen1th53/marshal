//go:build !governed

package tui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// startArchitectureReviewSession opens the review on the pending project
// contract when one waits for the owner (a first draft or a new revision),
// otherwise the model-drafted review.
func (w *Workspace) startArchitectureReviewSession(ctx context.Context, rt *app.Runtime, provider, goal string) (*app.ArchitectureReviewSession, error) {
	if strings.TrimSpace(goal) == "" {
		session, used, err := rt.StartArchitectureReviewFromContract(ctx, provider, w.sessionID, w.proposalLaunchID(), w.architectureReviewHooks())
		if used || err != nil {
			return session, err
		}
		// Nothing is accepted and nothing waits: Marshal drafts the
		// structure from the code itself and shows that, with no model.
		// The Marshal is asked to name the parts; the owner may accept the
		// structure as it is. A project it cannot draft (no source file
		// yet) keeps the summary request below.
		if draft, registered, err := w.registerStructureDraft(ctx); err != nil {
			if !errors.Is(err, archconform.ErrNoSource) {
				w.logTUIError("draft the architecture's structure from the code", err)
			}
		} else if registered {
			w.askMarshalToNameParts(draft)
			session, used, err := rt.StartArchitectureReviewFromContract(ctx, provider, w.sessionID, w.proposalLaunchID(), w.architectureReviewHooks())
			if used || err != nil {
				return session, err
			}
		}
	}
	if provider == "" {
		var err error
		_, provider, _, err = w.marshalService(ctx, "")
		if err != nil {
			return nil, err
		}
	}
	session, err := rt.StartArchitectureReviewForSession(ctx, provider, goal, w.sessionID, w.architectureReviewHooks())
	if errors.Is(err, projectcontext.ErrReviewPending) && w.store != nil {
		// A drafted review needs an accepted project contract, and none is
		// accepted or waiting: only the Marshal's summary can start it.
		if _, accepted := w.store.ReadAcceptedProjectContract(ctx, rt.ProjectContractBinding()); errors.Is(accepted, projectcontext.ErrReviewPending) {
			if w.askMarshalForProjectSummary() {
				return nil, fmt.Errorf("%w; it was asked to send it now, then open the architecture again", errArchitectureAwaitsSummary)
			}
			if w.manualChatFree(ctx) && w.sayPane() != "" {
				// Manual: nothing is typed into the owner's own chat.
				return nil, fmt.Errorf("%w; ask the Marshal in its chat to prepare the architecture, then open it again", errArchitectureAwaitsSummary)
			}
			return nil, fmt.Errorf("%w; open the Marshal chat so it can send it, then open the architecture again", errArchitectureAwaitsSummary)
		}
	}
	return session, err
}

func (w *Workspace) startManualContractReview(ctx context.Context, rt *app.Runtime, digest string) (*app.ArchitectureReviewSession, error) {
	ctx, err := w.marshalOperationOwnerContext(ctx)
	if err != nil {
		return nil, err
	}
	// The gate already names a validated launch. Avoid queueing the
	// renderer behind a planner tree scan holding proposalMCP.mu.
	// StartArchitectureReviewFromContract reads that launch from the
	// store again, and BeforeAccept still checks the live binding.
	w.gates.mu.Lock()
	pending := w.gates.contract
	w.gates.mu.Unlock()
	if pending == nil || pending.Launch == "" || pending.Digest != digest {
		pending, err = w.readPendingContract(ctx)
		if err != nil {
			return nil, err
		}
	}
	if pending == nil || pending.Digest != digest {
		return nil, model.ErrConflict
	}
	session, _, err := rt.StartArchitectureReviewFromContract(ctx, "", w.sessionID, pending.Launch, w.architectureReviewHooks())
	if err == nil && (session == nil || session.SourceContractDigest != digest) {
		if session != nil {
			_ = session.Close()
		}
		return nil, model.ErrConflict
	}
	return session, err
}

func (w *Workspace) architectureSessionCurrent(ctx context.Context, session *app.ArchitectureReviewSession) (bool, error) {
	if session.SourceContractDigest == "" {
		return true, nil
	}
	pending, found, err := w.pendingReviewContract(ctx, w.runtime)
	if err != nil {
		return false, err
	}
	if found {
		return pending.Digest == session.SourceContractDigest, nil
	}
	accepted, err := w.store.ReadAcceptedProjectContract(ctx, w.runtime.ProjectContractBinding())
	return err == nil && accepted.Digest == session.SourceContractDigest, err
}

// projectSummaryRequest asks the Marshal for the project contract the
// architecture view is built from. It grants and accepts nothing.
const projectSummaryRequest = marshalNotePrefix + "The owner asked to see the architecture, but no project summary is waiting. Read every marshal_project_contract_inventory page, then submit a compound baseline of the whole project with marshal_project_contract_submit: use top-level areas/planes and components[].parent for known sub-blocks; give every component a non-empty responsibility and paths no other component lists; never write dependencies or import connections, MARSHAL extracts them from the code; give every connection you state in contract.connections a carries that says what flows over it, with non-empty protocol and access (R/W/X combination); and cover every goal success criterion and confirmed requirement in at least one component's covers list (copy the full text of goal criteria, confirmed goal scope/constraints/do-not-do, and filled confirmed requirements card lines without their captions). Include sourced lifecycles in contract.logic where the behavior is known. A lifecycle source and every entry of source_anchors name code that exists: write path#Symbol (path#Type.Method for a method) or a file path, never a line number. If it is refused, the error says what to fix."

// askMarshalForProjectSummary sends projectSummaryRequest when a Marshal chat
// is open, and reports whether it did. In Manual it is never typed into the
// provider's own terminal (ownerNoticeToMarshal).
func (w *Workspace) askMarshalForProjectSummary() bool {
	if w.sayPane() == "" && !w.nativeChatShown() {
		return false
	}
	return w.ownerNoticeToMarshal(w.workers.context(), projectSummaryRequest)
}

// browserAcceptNudge wakes an idle Marshal after a recorded browser Accept.
// It is not an acceptance and carries no binding: the instruction itself is
// only in the inbox, and no chat text accepts anything.
const browserAcceptNudge = marshalNotePrefix + "The owner accepted the architecture. Read " + marshalInboxFile + " now."

// wakeMarshalAfterAccept sends the nudge through the same path the ask card
// uses for its answer, only when a Marshal chat is open; otherwise the inbox
// note waits for the Marshal's next turn. When nothing is left for the Marshal
// to do and the run goes on, the inbox note is enough.
func (w *Workspace) wakeMarshalAfterAccept(settled bool) {
	if w.sayPane() == "" && !w.nativeChatShown() {
		return
	}
	goesOn := func() bool { return settled && w.runGoesOn() }
	if !w.ownerNoticeUnless(w.workers.context(), browserAcceptNudge, goesOn) && w.manualChatFree(w.workers.context()) {
		w.RecordActivity(manualNotTypedNote("Your Accept of the architecture"))
	}
}

// browserContractChanged refuses an Accept of a page built from a contract
// the Marshal has since replaced.
var browserContractChanged = errors.New("The Marshal sent a newer project summary. Open the architecture again from your terminal, then press Accept.")

// beforeBrowserAccept records the owner's instruction for the pending project
// contract inside the browser Accept. The acceptance is refused and nothing is
// saved when no instruction can be bound.
func (w *Workspace) beforeBrowserAccept() func(context.Context, json.RawMessage) error {
	return func(ctx context.Context, state json.RawMessage) error {
		var sel struct {
			ID           string `json:"architecture_id"`
			Revision     int64  `json:"revision"`
			Digest       string `json:"digest"`
			Architecture struct {
				Source *struct {
					ID       string `json:"id"`
					Revision int64  `json:"revision"`
					Digest   string `json:"digest"`
				} `json:"source_contract"`
				Constraints []string `json:"constraints"`
			} `json:"architecture"`
		}
		if err := json.Unmarshal(state, &sel); err != nil {
			return errors.New("The Marshal's project summary is not ready yet. Try again in a moment.")
		}
		src := sel.Architecture.Source
		ref := fmt.Sprintf("browser:%x", sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s\x00%d", sel.ID, sel.Revision, sel.Digest, time.Now().UnixNano()))))
		var binding app.OperatorInstructionBinding
		if src != nil {
			c, err := w.readPendingContract(ctx)
			if err != nil {
				return errors.New("The Marshal's project summary is not ready yet. Try again in a moment.")
			}
			if c == nil || c.ID != src.ID || c.Revision != src.Revision || c.Digest != src.Digest {
				// A withdrawn revision says so plainly; only a page behind
				// a newer summary is told to open the architecture again.
				if note, nerr := w.runtime.WithdrawnReviewNote(ctx, src.ID, src.Revision, src.Digest); nerr == nil && note != "" {
					return errors.New(note)
				}
				return browserContractChanged
			}
			binding, err = w.recordBrowserContract(ctx, c, ref, sel.Architecture.Constraints)
			if err != nil {
				return err
			}
		} else {
			session, err := w.boundMarshalArchitectureBinding()
			if err != nil {
				return err
			}
			binding, _, err = w.recordProjectContractInstruction(ctx, session, ref, store.BrowserAcceptanceInstruction, time.Now().UTC())
			if err != nil {
				return errors.New("The Marshal's project summary is not ready yet. Try again in a moment.")
			}
		}
		if binding.Ref != "" {
			w.browserContractMu.Lock()
			b := binding
			w.browserContract = &b
			w.browserContractMu.Unlock()
		}
		return nil
	}
}

// browserAcceptBlocked reports why Accept is not yet available: the Marshal has
// not prepared the project summary (no pending or accepted project contract).
// A transient read error never blocks Accept; BeforeAccept still enforces.
func (w *Workspace) browserAcceptBlocked() func() string {
	const notReady = "The Marshal is still preparing the project summary."
	var mu sync.Mutex
	var at time.Time
	var cached string
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		if !at.IsZero() && time.Since(at) < 5*time.Second {
			return cached
		}
		// Rendering holds the review lock. A gate already on the Board is
		// enough for this hint; BeforeAccept revalidates the live launch.
		w.gates.mu.Lock()
		pending := w.gates.contract != nil
		w.gates.mu.Unlock()
		if pending {
			return ""
		}
		ctx, cancel := context.WithTimeout(w.workers.context(), 2*time.Second)
		defer cancel()
		reason := notReady
		if c, err := w.readPendingContract(ctx); err != nil || c != nil {
			reason = ""
		} else if _, err := w.store.ReadAcceptedProjectContract(ctx, w.runtime.ProjectContractBinding()); err == nil {
			reason = ""
		}
		cached, at = reason, time.Now()
		return reason
	}
}

// recordBrowserContract binds both browser actions to the live launch and
// exact pending digest. With no diagram the store derives rule standing
// from current memory instead of trusting any client-provided rules.
func (w *Workspace) recordBrowserContract(ctx context.Context, c *gateContract, ref string, shown ...[]string) (app.OperatorInstructionBinding, error) {
	session := w.sessionID
	var err error
	if c.Launch != app.SyncLaunch && c.Launch != app.StructureLaunch {
		session, err = w.boundMarshalArchitectureBinding()
		if err != nil {
			return app.OperatorInstructionBinding{}, err
		}
	}
	i, err := w.store.RecordProjectContractBrowserAcceptance(ctx, w.runtime.ProjectContractBinding(), session, c.Launch, ref, c.Digest, time.Now().UTC(), shown...)
	if errors.Is(err, projectcontext.ErrChanged) {
		return app.OperatorInstructionBinding{}, browserContractChanged
	}
	if err != nil {
		return app.OperatorInstructionBinding{}, err
	}
	return app.OperatorInstructionBinding{Kind: "project-contract", Ref: i.Ref, ID: i.ContractID, Revision: i.Revision, Digest: i.ContractDigest}, nil
}

// Only the signed Web Board decision for a failed review reaches here.
// Record an owner instruction, never an approval of a fabricated drawing.
func (w *Workspace) acceptWithoutDiagram(g ownerGate) error {
	ctx := w.workers.context()
	manual, err := w.manualMode(ctx)
	if err != nil {
		return err
	}
	c, err := w.readPendingContract(ctx)
	if err != nil {
		return err
	}
	if c == nil || c.Digest != g.contractDigest || w.architectureReviewState(g).failed == "" {
		return browserContractChanged
	}
	ref := fmt.Sprintf("browser:%x", sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d", g.key, time.Now().UnixNano()))))
	binding, err := w.recordBrowserContract(ctx, c, ref)
	if err != nil {
		return err
	}
	// As in the iframe, the instruction is durable before we acknowledge
	// the click. Applying the contract and notifying chat can take seconds.
	w.startBackground(ctx, func(context.Context) {
		w.finishArchitectureAcceptance(manual, c.Revision, nil, &binding, "on the Web Board without the diagram")
	})
	return nil
}

// architectureSubmitted reports whether an architecture is accepted or waits
// for the owner.
func (w *Workspace) architectureSubmitted() bool {
	if w.store == nil || w.runtime == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(w.workers.context(), 2*time.Second)
	defer cancel()
	if pending, err := w.readPendingContract(ctx); err != nil || pending != nil {
		return err == nil
	}
	_, err := w.store.ReadAcceptedProjectContract(ctx, w.runtime.ProjectContractBinding())
	return err == nil
}
