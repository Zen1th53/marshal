package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// architectureReviewHooks connect the browser's Accept to this workspace.
func (w *Workspace) architectureReviewHooks() app.ArchitectureReviewHooks {
	return app.ArchitectureReviewHooks{
		BeforeAccept: w.beforeBrowserAccept(), AcceptBlocked: w.browserAcceptBlocked(), AcceptedFrom: w.browserAcceptedFrom,
		Forward: w.forwardArchitectureRequest, Exchanged: w.architectureExchanged, ChatAnswersDrafts: editionExtreme,
		KnownSecrets:  func() []string { return w.GetUIState().KnownSecrets },
		BuilderLimits: w.architectureBuilderLimits, Changed: w.architectureReviewChanged,
		FrameAncestors: w.webBoardOrigins,
	}
}

func (w *Workspace) architectureReviewChanged() {
	w.wakeArch()
	w.requestRepaint()
}

func (w *Workspace) architectureBuilderLimits() map[string]string {
	now := time.Now()
	return webboard.LimitLabels(buildV2Limits(w.v2MarshalInput(now)), now)
}

// browserAccepted runs after the owner's browser Accept was saved. It tells
// the Marshal, in its inbox, that the architecture (and the pending project
// contract, when one was bound inside the Accept) is accepted, closes the
// Architecture view and moves the run on without any key.
func (w *Workspace) browserAccepted(state json.RawMessage) {
	w.browserAcceptedFrom(state, architecturereview.AcceptSource{})
}

func architectureAcceptPlace(source architecturereview.AcceptSource) string {
	switch {
	case source.Board:
		return "on the Board"
	case source.WebOrigin != "":
		return "on the Web Board at " + source.WebOrigin
	case source.Chat:
		return "in the chat"
	default:
		return "in the browser"
	}
}

func (w *Workspace) browserAcceptedFrom(state json.RawMessage, source architecturereview.AcceptSource) {
	manual, err := w.manualMode(context.Background())
	if err != nil {
		return
	}
	var decoded struct {
		Revision     json.Number       `json:"revision"`
		Builders     map[string]string `json:"builders"`
		Architecture struct {
			Source struct {
				Revision int64 `json:"revision"`
			} `json:"source_contract"`
		} `json:"architecture"`
	}
	_ = json.Unmarshal(state, &decoded)
	n, _ := decoded.Revision.Int64()
	if c := decoded.Architecture.Source.Revision; c > 0 {
		// One number for one proposal: the project contract's revision,
		// as the ask and the review page name it (a withdrawn revision's
		// number is used again by the next proposal).
		n = c
	}

	w.browserContractMu.Lock()
	binding := w.browserContract
	w.browserContract = nil
	w.browserContractMu.Unlock()

	if manual && (binding == nil || binding.Ref == "") {
		w.manualBrowserAccepted(state, source)
		return
	}
	w.finishArchitectureAcceptance(manual, n, decoded.Builders, binding, architectureAcceptPlace(source))
}

func (w *Workspace) finishArchitectureAcceptance(manual bool, n int64, builders map[string]string, binding *app.OperatorInstructionBinding, where string) {
	var b strings.Builder
	if !manual {
		fmt.Fprintf(&b, "The owner accepted architecture rev %d %s.\n", n, where)
	}
	if !manual && len(builders) == 0 {
		b.WriteString("Builders: Auto for every part.\n")
	} else if !manual {
		ids := make([]string, 0, len(builders))
		for id := range builders {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		parts := make([]string, 0, len(ids))
		for _, id := range ids {
			parts = append(parts, id+"="+builders[id])
		}
		fmt.Fprintf(&b, "Builders: %s.\n", strings.Join(parts, ", "))
	}
	settled := true
	if binding != nil && binding.Ref != "" {
		// The owner's Accept applies the contract itself: the Marshal is
		// never asked to decide what only the owner accepts.
		ctx, cancel := context.WithTimeout(w.workers.context(), 30*time.Second)
		applied, applyErr := w.applyOwnerAcceptedContract(ctx)
		cancel()
		settled = applied
		fmt.Fprintf(&b, "Recorded owner instruction for the project contract. instruction_ref=%s; contract_id=%s; revision=%d; digest=%s. ", binding.Ref, binding.ID, binding.Revision, binding.Digest)
		switch {
		case applied:
			b.WriteString("MARSHAL applied it: it is the accepted architecture now. No decision is needed from you.\n")
		case architectureMemoryChanged(applyErr):
			w.RecordActivity(ArchitectureMemoryChangedLine)
			b.WriteString("MARSHAL did not apply it: a memory record the owner confirmed or retired since this revision was drafted changes its rules. MARSHAL offered the owner the updated revision built on the current memory. Do not resubmit; wait for the owner's decision.\n")
		case applyErr != nil:
			w.logTUIError("apply the owner's architecture Accept", applyErr)
			w.RecordActivity("Your Accept is saved, but the architecture could not be applied yet: " + architectureCause(applyErr) + " MARSHAL tries again when the Marshal sends the summary again or Marshal restarts.")
			b.WriteString("MARSHAL could not apply it yet. Read marshal_project_contract_receipt; resubmit the identical contract if it is not accepted. No decision is needed from you.\n")
		default:
			b.WriteString("MARSHAL applies it as soon as that exact draft is submitted. No decision is needed from you.\n")
		}
	}
	if !manual && editionExtreme {
		b.WriteString("Continue work on the confirmed goal. Delivery checks the current accepted architecture.\n")
	} else if !manual {
		b.WriteString("Continue: plan and launch now.\n")
	}
	message := b.String()

	view, err := openMarshalInbox(w.runtime.ProjectRoot())
	if err == nil {
		err = view.write(message)
	}
	if err != nil {
		w.RecordActivity("Could not tell the Marshal that the architecture was accepted; tell it in the chat.")
	} else {
		// The inbox is read on the Marshal's next turn; wake an idle one.
		w.wakeMarshalAfterAccept(settled)
	}
	if !manual {
		for _, id := range w.clearDeferredArchitecture() {
			w.resolveArchitectureProposal(id, nil)
		}
	}
	w.clearAnswer(architectureOpening)
	w.clearAnswer(architectureOpened)
	w.RecordActivity(fmt.Sprintf("Architecture accepted %s (rev %d).", where, n))
	if !manual {
		w.planning.Store(true)
	}
	if w.archView.Load() {
		w.closeArchView()
	}
	w.wakeArch()
	w.refreshGatesSoon()
	w.requestRepaint()
}

// ArchitectureMemoryChangedLine is the one line the owner reads when an Accept
// could not apply because a memory record they confirmed changed the
// revision's rules; the updated revision is offered at once.
const ArchitectureMemoryChangedLine = "A memory record you confirmed changed the project rules: review the updated architecture on the Web Board"

// openArchitectureReview opens the architecture in the browser. Opening a page
// is not a decision, so it neither arms nor confirms.
func (w *Workspace) openArchitectureReview() {
	w.openArchitectureGate(ownerGate{})
}

func (w *Workspace) openArchitectureGate(g ownerGate) {
	w.openArchitectureFrom(w.workers.context(), g.contractDigest)
}

func (w *Workspace) openArchitectureFrom(ctx context.Context, digest string) {
	// The answer is set first: the page may open before marshalArchitecture
	// returns, and its clear must find this text to remove.
	w.memoryAnswer(architectureOpening, false)
	if w.attachedWindow() && w.sessionID == hostSession {
		w.startBackground(ctx, func(ctx context.Context) {
			answer, err, handled := w.cmd.inHost(ctx, "/marshal architecture")
			if !handled {
				w.openArchitectureHere(ctx, digest)
				return
			}
			if err != nil {
				answer = plainCommandError("/marshal architecture", err)
			}
			w.mu.Lock()
			still := w.answer == architectureOpening
			w.mu.Unlock()
			if err != nil || still { // else it is the link for a browser that did not open
				w.memoryAnswer(answer, err != nil)
			}
		})
		return
	}
	w.openArchitectureHere(ctx, digest)
}

func (w *Workspace) openArchitectureHere(ctx context.Context, digest string) {
	response, err := w.marshalArchitectureBound(ctx, "", "", digest)
	if err != nil {
		w.logTUIError("open architecture", err)
		var plain *plainSentenceError
		if errors.As(err, &plain) {
			w.memoryAnswer(plain.text, true)
			return
		}
		w.memoryAnswer("The architecture could not be opened: "+plainArchitectureError(err), true)
	} else if isWebLinkReply(response) || strings.HasPrefix(response, "Opened the accepted") || strings.HasPrefix(response, "Could not open") {
		w.memoryAnswer(response, false)
	}
}

// architectureOpening is the footer answer while the browser opens; it is
// replaced once the page has opened (architectureOpened) or could not open
// (architectureNoBrowser), and cleared once the owner accepted it, so it
// never outlives what it describes.
const architectureOpening = "Opening the architecture in your browser…"

// architectureOpened is the footer answer once the browser was asked to open
// the page; it stays until the owner accepts or does something else.
var architectureOpened = "The architecture is open in your browser. No page? Use /marshal web copy."

// architectureNoBrowser is the footer answer when no browser could be opened.
var architectureNoBrowser = "Your browser could not be opened. Use /marshal web copy."

// architectureKeptClosed is the footer answer when MARSHAL_WEB_OPEN=0 kept
// the browser closed.
var architectureKeptClosed = "The architecture is ready. MARSHAL_WEB_OPEN=0 keeps the browser closed: use /marshal web copy."

// architectureShownURL is the Board's address without its key or fragment.
func architectureShownURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "the Web Board"
	}
	return u.Scheme + "://" + u.Host + "/"
}

// architectureOpenedNote and architectureFailedNote are the Activity lines for
// an open that worked or failed: the address without its key, and where the
// full link is.
func architectureOpenedNote(raw string) string {
	return "Architecture view opened in your browser: " + architectureShownURL(raw) + "."
}

func architectureFailedNote(raw string, err error) string {
	if errors.Is(err, errBrowserKeptClosed) {
		return "Architecture view is ready; MARSHAL_WEB_OPEN=0 keeps the browser closed. Use /marshal web copy (" + architectureShownURL(raw) + ")."
	}
	return "Architecture view: your browser could not be opened. Use /marshal web copy (" + architectureShownURL(raw) + ")."
}

// architectureOpenResult replaces the "Opening…" answer, while it is still
// shown, with what happened.
func (w *Workspace) architectureOpenResult(target string, err error) {
	text, isError := architectureOpened, false
	if errors.Is(err, errBrowserKeptClosed) {
		text = architectureKeptClosed
	} else if err != nil {
		text, isError = architectureNoBrowser, true
	}
	w.mu.Lock()
	still := w.answer == architectureOpening || strings.HasPrefix(w.answer, "Marshal is preparing the architecture") || strings.HasPrefix(w.answer, "Marshal is preparing a view-only architecture") || strings.HasPrefix(w.answer, "Architecture view: ")
	w.mu.Unlock()
	if still {
		if err != nil && target != "" {
			text = w.webLinkReply(target, text)
		}
		w.memoryAnswer(text, isError)
	}
}

// clearAnswer removes the footer answer only while it is still text, so a
// newer answer to something else is never wiped.
func (w *Workspace) clearAnswer(text string) {
	w.mu.Lock()
	cleared := w.answer == text
	if cleared {
		w.answer, w.answerIsError = "", false
		if w.state.LastOutput == text {
			w.state.LastOutput, w.state.LastOutputIsError = "", false
		}
	}
	w.mu.Unlock()
	if cleared {
		w.outputSeq.Add(1)
		w.requestRepaint()
	}
}

// errArchitectureAwaitsSummary: no architecture can be drawn yet, because no
// project contract is accepted and the Marshal has not sent one to review.
var errArchitectureAwaitsSummary = errors.New("the Marshal has not sent the project summary yet")

// plainArchitectureError turns an open error into plain English.
func plainArchitectureError(err error) string {
	if errors.Is(err, os.ErrNotExist) {
		return "the Marshal has not drafted it yet"
	}
	if errors.Is(err, model.ErrGoalNotFound) {
		return "there is no confirmed goal. Save or confirm a goal, then run /marshal architecture draft."
	}
	if errors.Is(err, errArchitectureAwaitsSummary) {
		return err.Error() + "."
	}
	if errors.Is(err, app.ErrArchitectureDraftTimeout) {
		return err.Error()
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "try again in a moment"
	}
	var modeErr *auth.StateFolderModeError
	if errors.As(err, &modeErr) {
		return modeErr.Error()
	}
	// Any other error is a real cause (a summary that cannot be drawn, a
	// broken file): the footer names it, shortened, so the owner does not
	// keep retrying something that waiting will never fix.
	return architectureCause(err)
}

// maxArchitectureCause bounds the cause the footer shows; the whole error
// is in Activity and the log.
const maxArchitectureCause = 160

// architectureCause is err's first line, at most maxArchitectureCause
// characters, ending in a full stop.
func architectureCause(err error) string {
	cause := firstLine(err.Error())
	if cause == "" {
		return "try again in a moment"
	}
	if r := []rune(cause); len(r) > maxArchitectureCause {
		return strings.TrimSpace(string(r[:maxArchitectureCause-1])) + "…"
	}
	if !strings.HasSuffix(cause, ".") {
		cause += "."
	}
	return cause
}

func (w *Workspace) manualBrowserAccepted(_ json.RawMessage, source architecturereview.AcceptSource) {
	// Accepted: the Board's card for it goes away.
	m := w.marshalSession()
	m.mu.Lock()
	m.manualArchitecture = nil
	m.mu.Unlock()
	w.RecordActivity("Architecture accepted " + architectureAcceptPlace(source) + ".")
	w.wakeArch()
	w.requestRepaint()
}
