package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/browser"
	"github.com/Zen1th53/marshal/internal/model"
)

type architectureDraftKey struct{}

// marshalArchitecture keeps generation and the HTTP view in the workspace's
// managed lifecycle. Command deadlines never cut off an owner-requested draft.
func (w *Workspace) marshalArchitecture(ctx context.Context, goal, occurrence string) (string, error) {
	return w.marshalArchitectureBound(ctx, goal, occurrence, "")
}

func (w *Workspace) marshalArchitectureBound(ctx context.Context, goal, occurrence, contractDigest string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	manual, err := w.manualMode(ctx)
	if err != nil {
		return "", err
	}
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	if rt == nil {
		return "", plainSentence("No project is open.\nOpen Marshal from an initialized project folder.", nil)
	}
	if draft, _ := ctx.Value(architectureDraftKey{}).(bool); !draft && contractDigest == "" && strings.TrimSpace(goal) == "" && architectureBrowserWanted(ctx, occurrence) {
		// A revision that waits for the owner's Accept is what the owner
		// opens: the same page, with Accept, as the Web Board's link. Only
		// with nothing pending does the accepted map open, read only.
		read := w.gateContractSource
		if read == nil {
			read = w.readPendingContract
		}
		if pending, err := read(ctx); err != nil {
			return "", err
		} else if pending != nil && pending.Digest != "" {
			contractDigest = pending.Digest
		} else if _, digest := rt.AcceptedArchitecture(ctx); digest != "" {
			return w.openAcceptedArchitecture(ctx, digest)
		}
	}
	if manual {
		if occurrence != "" {
			return "", app.ErrManualStageRequiresOwner
		}
		if contractDigest == "" {
			return w.manualPlanningCommand(ctx, "architecture", goal, nil)
		}
	}
	// Only the owner's terminal key or command opens the Web Board. The
	// Marshal's request and the Web Board's choice only prepare the review.
	wanted := architectureBrowserWanted(ctx, occurrence)
	m := w.marshalSession()
	m.mu.Lock()
	open := m.architectureBrowser
	if open == nil {
		open = openArchitectureBrowser
	}
	if m.architecture != nil {
		select {
		case <-m.architecture.Done:
			m.architecture = nil
		default:
			existing := m.architecture
			m.mu.Unlock()
			var current bool
			var err error
			if contractDigest != "" && existing.SourceContractDigest != contractDigest {
				// A review asked for by its project contract shows that
				// contract only: the review of an earlier revision is
				// replaced, whatever the store says about it.
			} else {
				current, err = architectureSessionIsCurrent(w, ctx, existing)
				if manual {
					current = current && existing.SourceContractDigest == contractDigest
				}
			}
			if err != nil {
				return "", err
			}
			m.mu.Lock()
			if m.architecture != existing {
				m.mu.Unlock()
				return w.marshalArchitectureBound(ctx, goal, occurrence, contractDigest)
			}
			if !current {
				stale := m.architecture
				m.mu.Unlock()
				// Close outside the session lock: an in-flight browser callback
				// may need that lock while shutdown waits for it to finish.
				if err := stale.Close(); err != nil {
					return "", err
				}
				// The closed review is no longer the one shown, whether or
				// not its own watcher has seen it end yet.
				m.mu.Lock()
				if m.architecture == stale {
					m.architecture = nil
				}
				m.mu.Unlock()
				return w.marshalArchitectureBound(ctx, goal, occurrence, contractDigest)
			}
			url := m.architecture.URL
			m.mu.Unlock()
			if strings.TrimSpace(goal) != "" {
				return "", errors.New("architecture already exists; submit a selected change request in its browser view")
			}
			if !wanted {
				w.resolveArchitectureProposal(occurrence, nil)
				for _, id := range w.clearDeferredArchitecture() {
					w.resolveArchitectureProposal(id, nil)
				}
				return architectureReadyNote(), nil
			}
			target, err := w.architectureBoardTarget(url)
			if err != nil {
				return "", err
			}
			if browserKeptClosed() || remoteBoardSession() {
				return w.webLinkReply(target, "Paste the copied link into your browser to review the architecture."), nil
			}
			if !w.startBackground(w.workers.context(), func(workerCtx context.Context) {
				err := openArchitectureBoardTarget(workerCtx, open, target)
				w.resolveArchitectureProposal(occurrence, err)
				for _, id := range w.clearDeferredArchitecture() {
					w.resolveArchitectureProposal(id, err)
				}
				if err != nil {
					w.RecordActivity(architectureFailedNote(target, err))
				}
				w.architectureOpenResult(target, err)
			}) {
				return "", errors.New("workspace is closing")
			}
			return "Architecture view: " + architectureShownURL(target) + " (opening in your browser)", nil
		}
	}
	if m.architectureStarting {
		if strings.TrimSpace(goal) != "" {
			m.mu.Unlock()
			return "", errors.New("an architecture draft is already being prepared; wait for its view before requesting changes")
		}
		if occurrence != "" {
			m.architectureOccurrences = append(m.architectureOccurrences, occurrence)
		}
		if wanted {
			m.architectureOpenWanted = true
		}
		m.mu.Unlock()
		return "Marshal is preparing the architecture diagram.", nil
	}
	m.architectureStarting = true
	if occurrence != "" {
		m.architectureOccurrences = append(m.architectureOccurrences, occurrence)
	}
	start := m.architectureStart
	m.mu.Unlock()
	// A review prepared for the card the owner looks at reports on the card,
	// not in Activity (architecture_terminal_accept.go).
	quiet := architecturePreparedQuietly(ctx)
	if !w.startBackground(w.workers.context(), func(workerCtx context.Context) {
		var provider string
		var session *app.ArchitectureReviewSession
		var err error
		if manual || contractDigest != "" {
			// The review of one named project contract is built from that
			// contract or not at all, in Auto as in Manual: it never falls
			// back to a model draft.
			session, err = w.startContractReview(workerCtx, rt, contractDigest)
		} else if start == nil {
			workerCtx, err = w.marshalOperationOwnerContext(workerCtx)
			if err == nil {
				session, err = w.startArchitectureReviewSession(workerCtx, rt, provider, goal)
			}
		} else {
			m.mu.Lock()
			provider = m.provider
			m.mu.Unlock()
			session, err = start(workerCtx, provider, goal)
		}
		// A review another MARSHAL process serves has no link here: its
		// key is never written where this process could read it, so the
		// error says to use that window's link.
		if err == nil && session == nil {
			err = errors.New("architecture review session was not created")
		}
		m.mu.Lock()
		m.architectureStarting = false
		// An owner's order that arrived while this review was prepared.
		wanted := wanted || m.architectureOpenWanted
		m.architectureOpenWanted = false
		occurrences := append([]string(nil), m.architectureOccurrences...)
		m.architectureOccurrences = nil
		if session != nil {
			m.architecture = session
			m.manualArchitectureGoal = model.GoalContract{}
		}
		m.mu.Unlock()
		// Publish the review before the browser can ask the Board for it.
		var target string
		if err == nil && wanted {
			target, err = w.architectureBoardTarget(session.URL)
			if err == nil {
				err = openArchitectureBoardTarget(workerCtx, open, target)
			}
		}
		// The card that waits for this review changes by itself.
		w.architecturePrepared(contractDigest, session, err)
		if errors.Is(err, model.ErrGoalNotFound) && strings.TrimSpace(goal) == "" && (len(occurrences) > 0 || w.hasDeferredArchitecture()) {
			// The Marshal asked to open the architecture before a confirmed
			// goal existed. Keep the request and offer it once the
			// requirements are confirmed instead of dropping it.
			w.holdArchitectureRequest(occurrences, "")
			w.mu.Lock()
			still := w.answer == architectureOpening
			w.mu.Unlock()
			if still {
				w.memoryAnswer("The architecture could not be opened yet: "+plainArchitectureError(err), true)
			}
			return
		}
		for _, id := range occurrences {
			w.resolveArchitectureProposal(id, err)
		}
		if session != nil {
			for _, id := range w.clearDeferredArchitecture() {
				w.resolveArchitectureProposal(id, err)
			}
		}
		if err != nil {
			if session == nil {
				if quiet && !wanted {
					// The card says why and tries again.
					return
				}
				// No page was made: say why, and the "Opening…" answer
				// gives way to it.
				w.RecordActivity("Architecture view failed: " + err.Error())
				w.logTUIError("Architecture view failed", err)
				w.mu.Lock()
				still := w.answer == architectureOpening
				w.mu.Unlock()
				if contractDigest != "" && wanted {
					w.memoryAnswer("The architecture review could not be prepared: "+architectureCause(err), true)
				} else if still {
					w.memoryAnswer("The architecture could not be opened: "+plainArchitectureError(err), true)
				}
				return
			}
			// The page is up but no browser opened: where its link is.
			w.RecordActivity(architectureFailedNote(target, err))
		} else if wanted {
			w.RecordActivity(architectureOpenedNote(target))
		} else if len(occurrences) > 0 {
			// The Marshal asked for it: the owner reads where it is.
			w.RecordActivity(architectureReadyNote())
		}
		if wanted {
			w.architectureOpenResult(target, err)
		}
		if session == nil {
			return
		}
		select {
		case <-workerCtx.Done():
		case <-session.Done:
		}
		_ = session.Close()
		m.mu.Lock()
		if m.architecture == session {
			m.architecture = nil
		}
		m.mu.Unlock()
	}) {
		m.mu.Lock()
		m.architectureStarting = false
		m.architectureOpenWanted = false
		m.architectureOccurrences = nil
		m.mu.Unlock()
		return "", errors.New("workspace is closing")
	}
	if !wanted {
		return "Marshal is preparing the architecture review. " + architectureReadyNote(), nil
	}
	if browserKeptClosed() {
		return "Marshal is preparing the architecture view. MARSHAL_WEB_OPEN=0 keeps the browser closed: use /marshal web copy when it is ready.", nil
	}
	return "Marshal is preparing a view-only architecture diagram; it opens in your browser when ready.", nil
}

func (w *Workspace) openAcceptedArchitecture(ctx context.Context, digest string) (string, error) {
	m := w.marshalSession()
	m.mu.Lock()
	old := m.architecture
	if old != nil && (m.manualArchitectureGoal.ID != "" || old.SourceContractDigest == digest) {
		// The finished goal's view or the now-accepted review may still
		// hold the lease needed for the read-only map.
		m.architecture, m.manualArchitecture = nil, nil
		m.manualArchitectureGoal = model.GoalContract{}
	} else {
		old = nil
	}
	open := m.architectureBrowser
	m.mu.Unlock()
	if err := old.Close(); err != nil {
		return "", err
	}
	if err := webTeamParts.openReview(w.workers.context(), w, digest); err != nil {
		return "", err
	}
	if open == nil {
		open = openArchitectureBrowser
	}
	w.webTeam.mu.Lock()
	accepted := w.webTeam.review
	w.webTeam.mu.Unlock()
	if !architectureReviewLive(accepted) {
		return "", plainSentence("The accepted map closed before it could open. Try /marshal architecture again.", nil)
	}
	if draft := w.liveArchitectureReview(ownerGate{}); draft != nil {
		// The Board stays on the pending review. Open the accepted inspection
		// in its own tab, leaving the pending review and its requests intact.
		if err := open(ctx, accepted.URL); errors.Is(err, errBrowserKeptClosed) {
			return architectureAcceptedKeptClosed + w.withdrawnAfterOpen(ctx), nil
		} else if err != nil {
			w.logTUIError("open accepted architecture", errors.New("browser could not open the accepted map"))
			return "", plainSentence("Your browser could not open the accepted map. Try /marshal architecture again.", nil)
		}
		return "Opened the accepted architecture in your browser, read only." + w.withdrawnAfterOpen(ctx), nil
	}
	target, err := w.architectureBoardTarget(accepted.URL)
	if err != nil {
		return "", err
	}
	if err := openArchitectureBoardTarget(ctx, open, target); errors.Is(err, errBrowserKeptClosed) {
		return w.webLinkReply(target, architectureAcceptedKeptClosed+w.withdrawnAfterOpen(ctx)), nil
	} else if err != nil {
		return w.webLinkReply(target, "Could not open your browser."), nil
	}
	return "Opened the accepted architecture in the Web Board, read only." + w.withdrawnAfterOpen(ctx), nil
}

// withdrawnAfterOpen is what the reply that opens the accepted map adds
// when the last proposed revision was withdrawn: that nothing waits for
// the owner's Accept, and why. "" otherwise.
func (w *Workspace) withdrawnAfterOpen(ctx context.Context) string {
	if w.runtime == nil {
		return ""
	}
	status, err := w.runtime.ArchitectureReviewStatus(ctx)
	if err != nil || !status.Withdrawn || status.Accepted {
		return ""
	}
	return " " + withdrawnReplyNote(status)
}

func withdrawnReplyNote(status app.ArchitectureStatus) string {
	rev := status.ProposedRevision()
	if strings.HasPrefix(status.WithdrawnNote, fmt.Sprintf("Revision %d was withdrawn when its run was closed", rev)) {
		return fmt.Sprintf("Revision %d was withdrawn when its run was closed; nothing is waiting for your Accept.", rev)
	}
	return fmt.Sprintf("Revision %d was withdrawn; nothing is waiting for your Accept.", rev)
}

// architectureReadyNote says where a review prepared without a browser is:
// the owner accepts it on the Board or opens it in the browser.
const architectureAcceptHint = "Press w on the Board to open the Web Board, then select Accept under Architecture."

func architectureReadyNote() string {
	return "The architecture is ready. " + archOpenHint()
}

func (w *Workspace) resolveArchitectureProposal(id string, err error) {
	if id == "" || w.store == nil {
		return
	}
	status := "applied"
	if err != nil {
		status = "rejected"
	}
	ctx := context.Background()
	if err := w.store.ResolveMarshalProposal(ctx, w.projectID, id, status); err == nil && strings.HasPrefix(id, "mcp:") {
		w.reconcileArchitectureMCP(ctx, id)
	}
}

var launchArchitectureBrowser = browser.OpenApp

// errBrowserKeptClosed: MARSHAL_WEB_OPEN=0 keeps every browser tab closed,
// so the architecture view is offered by its link instead.
var errBrowserKeptClosed = errors.New("MARSHAL_WEB_OPEN=0 keeps the browser closed")

// architectureAcceptedKeptClosed answers an open of the accepted map that
// MARSHAL_WEB_OPEN=0 kept out of the browser.
const architectureAcceptedKeptClosed = "The accepted architecture is ready in the Web Board, read only. MARSHAL_WEB_OPEN=0 keeps the browser closed: /marshal web copy copies the Board's link."

// browserKeptClosed reports MARSHAL_WEB_OPEN=0.
func browserKeptClosed() bool {
	return strings.TrimSpace(v2Getenv("MARSHAL_WEB_OPEN")) == "0"
}

// openArchitectureBrowser opens url in the user's desktop browser.
func openArchitectureBrowser(ctx context.Context, url string) error {
	if browserKeptClosed() {
		return errBrowserKeptClosed
	}
	return launchArchitectureBrowser(ctx, url)
}

func (w *Workspace) boundMarshalArchitectureSource() string {
	source, _ := w.boundMarshalArchitectureBinding()
	return source
}

// boundMarshalChatSession is the provider conversation ID of the live
// Marshal chat, or "" while none was captured.
func (w *Workspace) boundMarshalChatSession() string {
	w.tmuxMu.Lock()
	active := w.tmuxActiveWins["marshal-chat"]
	if active != nil && active.role == "marshal-chat" && active.state != "done" && active.state != "failed" {
		session := active.sessionID
		w.tmuxMu.Unlock()
		return session
	}
	w.tmuxMu.Unlock()
	session, _ := w.nativeMarshalChatSession()
	return session
}

// boundMarshalArchitectureBinding names the live Marshal chat an owner
// instruction is bound to, or says why there is none.
//
// The chat's provider conversation ID is learned from the provider's own
// history file, which a launch may never write where MARSHAL reads it (or not
// yet). Such a chat is still the bound Marshal when it holds the live MCP
// launch its proposals are admitted under: that launch, the one a pending
// project contract belongs to, then names it. A chat with neither is not
// bound, and nothing from it is trusted.
func (w *Workspace) boundMarshalArchitectureBinding() (string, error) {
	w.tmuxMu.Lock()
	active := w.tmuxActiveWins["marshal-chat"]
	var state, session, launch string
	chat := active != nil && active.role == "marshal-chat"
	if chat {
		state, session, launch = active.state, active.sessionID, active.mcpLaunchID
	}
	w.tmuxMu.Unlock()
	if !chat || state == "done" || state == "failed" {
		if nativeSession, live := w.nativeMarshalChatSession(); live {
			if nativeSession != "" {
				return nativeSession, nil
			}
			if nativeLaunch := w.nativeProposalLaunchID(); nativeLaunch != "" {
				return "launch:" + nativeLaunch, nil
			}
			chat, state = true, "working"
		}
	}
	switch {
	case !chat:
		return "", errors.New("The Marshal chat is not running. Open it in your terminal, then press Accept again.")
	case state == "done" || state == "failed":
		return "", errors.New("The Marshal chat has ended. Start it again in your terminal, then press Accept again.")
	case session != "":
		return session, nil
	case w.chatLaunchBound(launch):
		return "launch:" + launch, nil
	case state == "mcp-unavailable":
		return "", errors.New("The Marshal chat is open but its MARSHAL connection is unavailable. " + chatMCPRepairInstructions + " Then press Accept again.")
	}
	return "", errors.New("The Marshal chat is open, but MARSHAL has neither its conversation ID nor a live proposal connection for it, so the Accept cannot reach it. " + chatMCPRepairInstructions + " Then press Accept again.")
}

func (w *Workspace) openManualArchitecture(turn context.Context, m *marshalSession, service *app.MarshalService, goal model.GoalContract) (*app.ArchitectureReviewSession, error) {
	viewCtx, cancel := context.WithCancel(w.workers.context())
	m.mu.Lock()
	existing := m.architecture
	m.architecture = nil
	m.mu.Unlock()
	if existing != nil {
		if err := existing.Close(); err != nil {
			cancel()
			return nil, err
		}
	}
	// The review outlives the command. A stop during its initial turn still
	// cancels the launch.
	stop := context.AfterFunc(turn, cancel)
	owner, err := w.manualOwner(viewCtx)
	if err != nil {
		stop()
		cancel()
		return nil, err
	}
	session, err := w.runtime.ManualArchitecture(owner, service, goal, app.ArchitectureReviewHooks{
		AcceptedFrom:   w.manualBrowserAccepted,
		Changed:        w.architectureReviewChanged,
		KnownSecrets:   func() []string { return w.GetUIState().KnownSecrets },
		FrameAncestors: w.webBoardOrigins,
		// Issue #559: a request on the Manual page reaches the Marshal chat
		// and its inbox like any other page's.
		Forward: w.forwardArchitectureRequest, Exchanged: w.architectureExchanged, ChatAnswersDrafts: editionExtreme,
	})
	stop()
	if err != nil {
		cancel()
		return nil, err
	}
	m.mu.Lock()
	m.architecture = session
	m.manualArchitectureGoal = goal
	m.manualArchitecture = session
	m.mu.Unlock()
	w.architectureReviewChanged()
	if !w.startBackground(viewCtx, func(ctx context.Context) {
		defer cancel()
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
		cancel()
		_ = session.Close()
		return nil, errors.New("workspace is closing")
	}
	return session, nil
}

func (w *Workspace) openManualReviewBrowser(ctx context.Context, m *marshalSession, reviewURL string) {
	if !architectureBrowserWanted(ctx, "") {
		w.RecordActivity(architectureReadyNote())
		return
	}
	m.mu.Lock()
	open := m.architectureBrowser
	m.mu.Unlock()
	if open == nil {
		open = openArchitectureBrowser
	}
	target, err := w.architectureBoardTarget(reviewURL)
	if err == nil {
		err = openArchitectureBoardTarget(ctx, open, target)
	}
	if err != nil {
		w.RecordActivity(architectureFailedNote(target, err))
		if target != "" {
			w.memoryAnswer(w.webLinkReply(target, "Open this link to review the architecture."), false)
		}
	}
}
