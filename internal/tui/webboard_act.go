package tui

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The Web Board's owner actions (phase 2). The
// server (internal/webboard) checks the bearer token, the page's origin and
// the action token; this side presses the button on the Board's own input
// loop, through the handler the terminal key (or the click on that button)
// reaches: handleV2CardKey for a card's key, the owner card's own click
// handler for an owner card's button, sayToMarshal for a message. No command
// is built here, so the web can do only what the card on screen offers.
//
// Authority: an action is the owner's because only the owner holds the
// link, which goes to the footer only (never to Activity, the Marshal chat,
// MCP or a file the Marshal reads). Only the owner can accept a revision,
// including the signed choice on a failed architecture review.

// webActWait is how long an action waits for the input loop, and
// webCommandWait how long it then waits for a command the key started (the
// paused card's retry, reassign and resume run off the loop); test seams.
var (
	webActWait     = 10 * time.Second
	webCommandWait = 15 * time.Second
)

// webActed is what an action did on the loop: the result, and whether the
// key started a command off the loop that the page should wait for.
type webActed struct {
	res     webboard.Result
	started bool
	// output is set when the key started a command whose answer comes
	// later on the loop (Ctrl+X's /stop all runs on the priority lane).
	output bool
	seq    uint64 // the output sequence after the key
}

func (w *Workspace) auditWebContinue(ctx context.Context) error {
	w.mu.RLock()
	st, project, session := w.store, w.settingsProjectLocked(), w.sessionID
	w.mu.RUnlock()
	if st == nil || project == "" {
		return model.ErrUnavailable
	}
	return st.AuditWebContinue(ctx, project, session)
}

// webBoardAct is the server's Sink: it runs a on the input loop and waits
// for the answer. An action the loop did not reach in time never runs
// later: whichever side claims it first decides.
func (w *Workspace) webBoardAct(ctx context.Context, a webboard.Action) (result webboard.Result) {
	before := w.boardCommandFailure().sequence
	defer func() {
		if result.Status != "refused" && result.Status != "stale" {
			return
		}
		if result.Text == "" {
			result.Text = "The Board refused this action."
		}
		if result.Status == "stale" {
			w.refreshOwnerCardSoon()
		}
		// A terminal handler may already have published the same result.
		if failure := w.boardCommandFailure(); failure.sequence != before && failure.text == result.Text {
			result.FailureSequence = failure.sequence
		} else {
			result.FailureSequence = w.recordBoardCommandFailure(result.Text)
		}
	}()
	var claimed atomic.Bool
	done := make(chan webActed, 1)
	run := func() {
		if !claimed.CompareAndSwap(false, true) {
			return
		}
		if a.Kind == webboard.FirstUseRecheck {
			f := webboard.FromBoard(w.webBoardFrame())
			if a.Revision == "" || a.Revision != webboard.FirstUseBinding(f) || a.Card != webboard.CardID(f) {
				done <- webActed{res: staleCard("Setup changed. Check the current Board.")}
				return
			}
			go func() {
				switch err := w.recheckFirstUse(ctx); err {
				case nil:
					done <- webActed{res: webboard.Result{Status: "done", Text: "Checked the programs on PATH."}}
				case errFirstUseBusy:
					done <- webActed{res: w.webBusyResult(err.Error())}
				default:
					done <- webActed{res: refused(err.Error())}
				}
			}()
			return
		}
		if a.Kind == "cmd" && a.Command != nil && (a.Command.Op == "architecture/note.add" || a.Command.Op == "architecture/finding.status") {
			go func() { done <- webActed{res: w.webArchitectureNote(a)} }()
			return
		}
		if a.Kind == "cmd" && a.Command != nil && webboard.IsMemoryOp(a.Command.Op) {
			go func() { done <- webActed{res: w.webMemoryCommand(a)} }()
			return
		}
		if a.Kind == "cmd" && a.Command != nil && webWorkOp(a.Command.Op) {
			go func() { done <- webActed{res: w.webWorkCommand(a)} }()
			return
		}
		if a.Kind == "cmd" && a.Command != nil && webboard.IsTeamOp(a.Command.Op) {
			go func() { done <- webActed{res: w.webTeamCommand(a)} }()
			return
		}
		if a.Kind == "cmd" && a.Command != nil && a.Command.Op == "settings/set" {
			// Even an ordinary edit can wait for another writer to release
			// the admission lock during the commit-time authority check.
			go func() { done <- webActed{res: w.webSetting(a)} }()
			return
		}
		w.webActing.Store(true)
		r := w.webAct(a)
		w.webActing.Store(false)
		done <- r
	}
	wait, cancel := context.WithTimeout(ctx, webActWait)
	defer cancel()
	if !w.postUI(wait, run) {
		if claimed.CompareAndSwap(false, true) {
			return w.webBusyResult("The Board is busy; nothing was done. Try again.")
		}
	}
	var r webActed
	select {
	case r = <-done:
	case <-wait.Done():
		if claimed.CompareAndSwap(false, true) {
			return w.webBusyResult("The Board is busy; nothing was done. Try again.")
		}
		r = <-done
	}
	if !r.started {
		return r.res
	}
	return w.webCommandResult(ctx, r)
}

func (w *Workspace) webBusyResult(text string) webboard.Result {
	receipt := marshal.RefusalReceipt{
		Code:         marshal.RefusalCodeCommandBusy,
		Blocker:      w.marshalSession().currentBlocker(),
		Effects:      marshal.EffectsNone,
		NextCommands: []string{"/marshal status"},
		Message:      text,
	}
	return webboard.Result{Status: "refused", Text: redaction.Diagnostic(text)}.WithRefusal(receipt)
}

// webCommandResult waits, off the loop, for the command a key started and
// answers with its result: "done" with the Board's answer, "refused" when
// it failed, or "started" when it is still running.
func (w *Workspace) webCommandResult(ctx context.Context, r webActed) webboard.Result {
	wait, cancel := context.WithTimeout(ctx, webCommandWait)
	defer cancel()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for w.commandBusy.Load() || (r.output && w.outputSeq.Load() == r.seq) {
		select {
		case <-wait.Done():
			return webboard.Result{Status: "started", Text: "Started: the Board is running it now. The Board will show any failure."}
		case <-tick.C:
		}
	}
	res := webboard.Result{Status: "done", Text: r.res.Text}
	if w.outputSeq.Load() != r.seq {
		w.mu.RLock()
		text, isErr := w.answer, w.answerIsError
		refusal := w.lastRefusal
		w.mu.RUnlock()
		res.Text = redaction.RedactBoardLinks(text)
		if isErr {
			res.Status = "refused"
		}
		if refusal != nil {
			res = res.WithRefusal(refusal.Clone())
		}
	}
	return res
}

// webAct is one action on the input loop: the page must have acted on the
// card the Board shows now.
func (w *Workspace) webAct(a webboard.Action) webActed {
	if a.Kind == "cmd" {
		if a.Command != nil && (a.Command.Op == "architecture/note.add" || a.Command.Op == "architecture/finding.status") {
			return webActed{res: w.webArchitectureNote(a)}
		}
		if a.Command != nil && webboard.IsMemoryOp(a.Command.Op) {
			return webActed{res: w.webMemoryCommand(a)}
		}
		if a.Command != nil && webWorkOp(a.Command.Op) {
			return webActed{res: w.webWorkCommand(a)}
		}
		if a.Command != nil && webboard.IsTeamOp(a.Command.Op) {
			return webActed{res: w.webTeamCommand(a)}
		}
		return webActed{res: w.webSetting(a)}
	}
	res, started, seq := w.webActNow(a)
	return webActed{res: res, started: started, output: started && (a.Choice == "pause/continue" || strings.HasPrefix(a.Choice, "pause/check-")), seq: seq}
}

// webActNow runs a on the loop; started is set when the key started a
// command off the loop, seq is the output sequence after the key.
func (w *Workspace) webActNow(a webboard.Action) (_ webboard.Result, started bool, seq uint64) {
	b := w.webBoardFrame()
	f := webboard.FromBoard(b)
	if webboard.CardID(f) != a.Card {
		return webboard.Result{Status: "stale", Text: "The Board changed since this page showed it; look again."}, false, 0
	}
	switch a.Kind {
	case "say":
		return w.webSay(a.Text), false, 0
	case "decide":
		switch a.Choice {
		case "card/primary":
			w.setWebInboxDecision("")
			return webboard.Result{Status: "done"}, false, 0
		case "card/open":
			keys := map[string]string{}
			for _, ref := range b.Inbox.Refs {
				keys[webInboxID(ref)] = w.inboxDecisionKey(ref)
			}
			for _, key := range b.Inbox.BesideRefs {
				keys[webInboxID(webBesideRef(key))] = key
			}
			if a.Value != "" {
				if key := keys[a.Value]; key != "" {
					now := boardNow()
					in := w.flowInputs()
					if _, ok := w.v2DecisionFrom(now, in.panel, in.v.board.Inbox, in.v.gates, key, in.architectureBlocks()); ok {
						w.setWebInboxDecision(key)
						return webboard.Result{Status: "done"}, false, 0
					}
				}
			}
			return staleCard("This Inbox item changed. Review the current Board."), false, 0
		}
		openReview := editionExtreme && (a.Choice == "architecture.open" || a.Choice == acceptWithoutDiagramChoice) && f.Decision != nil && f.Decision.Kind == decisionArchitecture
		fromYou := isFromYouChoice(a.Choice) && f.Decision != nil
		if (f.Paused != nil && !openReview && !fromYou) || a.Choice == "card/dismiss" {
			return w.webCardAction(f, a)
		}
		return w.webDecide(f, a), false, 0
	default:
		return refused("Unknown action."), false, 0
	}
}

func refused(text string) webboard.Result {
	return webboard.Result{Status: "refused", Text: redaction.Diagnostic(text)}
}

func refusedErr(err error) webboard.Result {
	if receipt, ok := marshal.RefusalOf(err); ok {
		return webboard.Result{Status: "refused", Text: RedactContent(receipt.Summary(), nil)}.WithRefusal(receipt)
	}
	return refused(RedactContent(err.Error(), nil))
}

// clickOwnerRef runs an owner card button's click action, the handler a
// click on that button reaches in the terminal (handleBoardMouse).
func (w *Workspace) clickOwnerRef(ref string) bool {
	h, ok := v2OwnerHit(boardHit{}, ref)
	if !ok {
		return false
	}
	switch h.kind {
	case hitGuard:
		w.clickGuard(h.action)
	case hitAsk:
		i, err := strconv.Atoi(h.id)
		if err != nil {
			return false
		}
		w.answerAsk(i)
	case hitRequirements:
		w.clickRequirements(h.id)
	case hitChange:
		w.clickChange(h.id)
	case hitNext:
		if h.id == "q" {
			return false
		}
		w.clickNext(h.id)
	default:
		return false
	}
	return true
}

const (
	webKeyRetry   = "r"
	webKeyStopAll = "ctrl+x" // Legacy key requests are refused.
)

// webScreenKeys offers the bound retry shortcut when appropriate.
func (w *Workspace) webScreenKeys() []vm.Key {
	var keys []vm.Key
	if id := w.webRetryShown(); id != "" && w.runtime != nil {
		keys = append(keys, vm.Key{Key: webKeyRetry, Label: "retry " + cleanBoard(id)})
	}
	return keys
}

// noteWebRetry records, on the input loop, the task r would retry now, so
// the page's frame (built off the loop) can offer it without reading the
// Board's keyboard state from another goroutine. The paint calls it.
func (w *Workspace) noteWebRetry() {
	s, ok := webBoards.Load(w)
	if !ok {
		return
	}
	id, why := retryTarget(w)
	if why != "" {
		id = ""
	}
	st := s.(*webBoardState)
	st.mu.Lock()
	st.retry = id
	st.mu.Unlock()
}

func (w *Workspace) webRetryShown() string {
	s, ok := webBoards.Load(w)
	if !ok {
		return ""
	}
	st := s.(*webBoardState)
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.retry
}

// webCardAction admits a named action against the exact card shown.
func (w *Workspace) webCardAction(f webboard.Frame, a webboard.Action) (webboard.Result, bool, uint64) {
	finalContinue := a.Choice == "pause/continue" && f.Paused != nil && f.Paused.Kind == pauseFinalCheck
	revision := webboard.CardID(f)
	if finalContinue {
		revision = f.Paused.Binding
	}
	if a.Revision != revision {
		return staleCard("The card changed. Review the current From you action."), false, 0
	}
	if a.Value != "" || a.Text != "" || a.Reason != "" {
		return refused("This action does not take text."), false, 0
	}
	if a.Choice == "card/dismiss" {
		if f.Decision == nil {
			return refused("No decision is open."), false, 0
		}
		if f.Decision.Kind == decisionProviderHomes {
			return w.keepProviderHomesFromWeb(f.Decision.Revision), false, 0
		}
		if w.inboxView.Confirming() {
			w.inboxView.Cancel()
			w.requestRepaint()
		} else if w.v2PlanArmed() != "" {
			s := w.v2CardState()
			s.mu.Lock()
			s.planArmed = ""
			s.mu.Unlock()
			w.memoryAnswer("Reply not sent.", false)
			return webboard.Result{Status: "done", Text: "Reply not sent."}, false, 0
		} else if d, ok := w.v2WebDecisionNow(boardNow(), f.Inbox.Inspecting); ok {
			w.dismissV2Card(d.key)
			w.setWebInboxDecision("")
		}
		return webboard.Result{Status: "done", Text: "Decision set aside. It remains in the inbox."}, false, 0
	}
	if f.Paused == nil {
		return refused("No paused card is open."), false, 0
	}
	index := slices.IndexFunc(f.Paused.Actions, func(k webboard.Key) bool { return webboard.PauseOp(k.Key) == a.Choice })
	if index < 0 {
		return refused("That action is not on the card. Refresh the page."), false, 0
	}
	if a.Choice == "pause/stop" {
		if f.Paused.Kind != "safety" && f.Paused.Kind != pauseRework {
			return refused("Use Stop in the toolbar."), false, 0
		}
		if !a.Confirmed {
			if f.Paused.Kind == pauseRework {
				return refused("Confirm that you want to stop."), false, 0
			}
			return refused("Confirm the safety decision to stop at this limit."), false, 0
		}
	}
	if w.commandBusy.Load() {
		return w.webBusyResult("A command is running. Wait for it to finish."), false, 0
	}
	z, ok := w.v2PauseNow(boardNow())
	if !ok {
		return staleCard("The paused card closed. Refresh the page."), false, 0
	}
	if f.Paused.Kind == pauseRework && (z.card.Kind != pauseRework || f.Paused.Revision != z.enter.binding) {
		return staleCard("The rework pause changed. Refresh the page."), false, 0
	}
	if a.Choice == "pause/change" {
		return webboard.Result{Status: "done", Text: "Tell the Marshal what to change."}, false, 0
	}
	if a.Choice == "pause/drop-task" {
		shown := f.Paused.Actions[index]
		current := slices.Contains(z.card.Actions, vm.Key{Key: shown.Key, Label: shown.Label})
		if z.dropTask == "" || f.Paused.Binding != z.card.Binding || !current {
			return staleCard("The rework pause changed. Refresh the page."), false, 0
		}
		if !a.Confirmed {
			return refused("Confirm that you want to drop the task and revise the plan."), false, 0
		}
		text, err := w.dropPausedTask(w.workers.context(), z)
		if err != nil {
			return refusedErr(err), false, 0
		}
		return webboard.Result{Status: "done", Text: text}, false, 0
	}
	if a.Choice == "pause/accept-na" {
		if f.Paused.Binding == "" || f.Paused.Binding != z.card.Binding {
			return staleCard("The architecture review changed. Refresh the page."), false, 0
		}
		if err := w.acceptArchitectureNA(w.workers.context(), z, "web"); err != nil {
			return refusedErr(err), false, 0
		}
		return webboard.Result{Status: "done", Text: architectureNAAccepted}, false, 0
	}
	if z.cause == pauseSafety && (f.Paused.Binding == "" || f.Paused.Binding != z.card.Binding) {
		return staleCard("The safety decision changed. Refresh the page."), false, 0
	}
	if finalContinue && (z.cause != pauseFinalCheck || f.Paused.Binding != z.card.Binding) {
		return staleCard("The final-check pause changed. Refresh the page."), false, 0
	}
	if strings.HasPrefix(a.Choice, "pause/check-") {
		if z.cause != pauseFinalCheck || z.checkers[f.Paused.Actions[index].Key] == "" || f.Paused.Binding != z.card.Binding || f.Paused.Revision != z.enter.binding {
			return staleCard("The final checker changed. Refresh the page."), false, 0
		}
		if err := w.marshalSession().busyErrorIfBusy("paused_enter"); err != nil {
			return refusedErr(err), false, 0
		}
	}
	if (a.Choice == "pause/continue" || a.Choice == "pause/keep") && (f.Paused.Binding != z.card.Binding || f.Paused.Revision != z.enter.binding) {
		return staleCard("The paused card changed. Refresh the page."), false, 0
	}
	if a.Choice == "pause/continue" && z.card.Kind != pauseRework && z.enter.action == marshal.PauseUsePlan && !z.card.AmendedPlanReady {
		return webboard.Result{Status: "done", Text: "Tell the Marshal what to change."}, false, 0
	}
	if finalContinue && z.enter.action != marshal.PauseResume {
		return refused(firstSet(z.enter.next, z.card.Cause)), false, 0
	}
	if a.Choice == "pause/continue" && z.cause != pauseSafety && !z.wait {
		if err := w.marshalSession().busyErrorIfBusy("paused_enter"); err != nil {
			return refusedErr(err), false, 0
		}
	}
	before := w.outputSeq.Load()
	w.runPauseAction(a.Choice, z)
	seq := w.outputSeq.Load()
	res := webboard.Result{Status: "done"}
	if seq != before {
		w.mu.RLock()
		res.Text = redaction.RedactBoardLinks(w.answer)
		bad, receipt := w.answerIsError, w.lastRefusal
		w.mu.RUnlock()
		if bad && a.Choice != "pause/details" {
			res.Status = "refused"
			if receipt != nil {
				res = res.WithRefusal(receipt.Clone())
			}
		}
	}
	started := w.commandBusy.Load()
	if finalContinue && !started && res.Text == "" {
		return refused("The Board could not start Continue. Refresh the page and try again."), false, seq
	}
	if res.Status == "done" {
		w.RecordActivity("From the web: " + f.Paused.Actions[index].Label + " (" + f.Paused.Title + ").")
	}
	return res, started, seq
}
