package tui

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The keys of the Board v2 cards. The decision card takes keys first, as it
// sits over the Board; the paused card takes them when no decision is shown.
// Every key runs an operation the Board already has: opening the review in
// the browser (openArchitectureReview), the plan gate's armed reply
// (sendGate), the inbox's own decision keys (handleBoardInboxKey), the stop
// commands the inbox's stop entry runs (actOnStop), the quota card's
// auto-resume (armQuotaResume) and the classic owner cards' own key
// handlers (handleV2OwnerKey). Enter on the displayed architecture summary
// runs the same acceptance as the browser (acceptArchitectureHere).

// handleV2CardKey is a key while a Board v2 card is shown; it reports
// whether a card took it.
func (w *Workspace) handleV2CardKey(event KeyEvent) bool {
	now := time.Now()
	if d, ok := w.v2DecisionNow(now); ok {
		return w.handleV2DecisionKey(event, d)
	}
	if z, ok := w.v2PauseNow(now); ok {
		return w.handleV2PauseKey(event, z)
	}
	return false
}

// handleV2DecisionKey is the decision card's keys.
func (w *Workspace) handleV2DecisionKey(event KeyEvent, d v2Decision) bool {
	if ownerCardKind(d.kind) {
		return w.handleV2OwnerKey(event, d)
	}
	ctx := w.workers.context()
	s := w.v2CardState()
	if d.kind == decisionArchitecture {
		if w.confirmArchitectureRequest(event, d) {
			return true
		}
	}
	if d.kind == decisionPlan {
		if armed := w.v2PlanArmed(); armed != "" {
			s.mu.Lock()
			arm := s.planArm
			s.planArmed, s.planArm = "", keyArm{}
			s.mu.Unlock()
			switch {
			case armed == d.key && w.deliberateConfirm(arm, event):
				w.sendGate(ctx, d.gate)
			case armed == d.key && w.tooSoonEnter(arm, event):
				w.memoryAnswer(tooSoonNote("the reply was not sent", "Press Enter, then Enter again a moment later."), false)
			default:
				w.memoryAnswer("Reply not sent.", false)
			}
			return true
		}
	}
	if d.kind == decisionInbox && w.inboxView.Confirming() {
		return w.handleBoardInboxKey(ctx, event)
	}
	if event.Type == KeyEsc {
		// "later": the card steps aside while it waits and the next
		// decision shows; the inbox still lists this one.
		w.dismissV2Card(d.key)
		return true
	}
	switch d.kind {
	case decisionArchitecture:
		switch {
		case event.Type == KeyEnter:
			shown := w.boardUI.architectureShown
			if shown == nil || w.boardUI.decisionKey != d.key {
				w.memoryAnswer(architectureNotShown, false)
				return true
			}
			if req := shown.session.RequestControl(); req.BlocksAccept {
				w.memoryAnswer(architecturereview.RequestUIStrings(req.Language)["accept_open_request"], false)
				return true
			}
			w.acceptArchitectureHere(d.gate, shown)
			return true
		case isRune(event, 'a'):
			w.openArchitectureGate(d.gate)
			return true
		case isRune(event, 'c'):
			reviewURL := w.architectureGateLink(d.gate)
			if reviewURL == "" && !d.gate.autoReview {
				w.copyCardLink("")
				return true
			}
			if w.webBoardIsRemote() && !d.gate.autoReview {
				w.memoryAnswer("Press a to open the hosted architecture review in your browser.", false)
				return true
			}
			target, err := w.architectureBoardTarget(reviewURL)
			if err != nil {
				w.memoryAnswer("The review link could not be made: "+plainArchitectureError(err), true)
				return true
			}
			w.copyCardLink(target)
			return true
		case isRune(event, 'x') && d.feedback.Withdraw:
			w.armArchitectureRequest(event, d, "withdraw")
			return true
		case isRune(event, 'r') && d.feedback.Retry:
			w.armArchitectureRequest(event, d, "retry")
			return true
		case isRune(event, 'k'):
			w.openSay()
			w.memoryAnswer("Say what to change in the architecture; the Marshal reads it in the chat.", false)
			return true
		}
	case decisionPlan:
		switch {
		case event.Type == KeyEnter:
			if d.gate.sent {
				w.armGate(d.gate) // says it was sent already
				return true
			}
			s.mu.Lock()
			s.planArmed, s.planArm = d.key, w.armKey(event)
			s.mu.Unlock()
			w.memoryAnswer(sendReplyAsk(d.gate.reply), false)
			return true
		case isRune(event, '7'):
			if !w.switchBodyView(event) {
				w.setOutput("That view has nothing to read in this session.", false)
			}
			return true
		case isRune(event, 'k'):
			w.openSay()
			return true
		}
	case decisionDelivery:
		if event.Type == KeyEnter || isRune(event, 'y') {
			if err := w.confirmDeliveryCard(ctx, d.key, "operator delivery card"); err != nil {
				w.memoryAnswer("Delivery decision failed: "+err.Error(), true)
			}
			return true
		}
	case decisionInbox:
		if isRune(event, 'y') || isRune(event, 'n') {
			item, ok := w.inboxItemFor(d.key)
			if !ok || !item.PlanReviewChoice() {
				return false
			}
			allow := event.Rune == 'y'
			action := 'd'
			if allow {
				action = 'a'
			}
			decision := inbox.Decision{RequestKey: item.Request.Key(), Canonical: item.Canonical, Blast: inbox.Blast(item), Action: action, Allow: allow}
			if err := w.decideInbox(ctx, decision); err != nil {
				w.memoryAnswer("Plan decision failed: "+err.Error(), true)
			}
			return true
		}
		if event.Type == KeyEnter || isRune(event, 'a') || isRune(event, 'd') {
			return w.handleBoardInboxKey(ctx, event)
		}
	}
	return false
}

func (w *Workspace) confirmDeliveryCard(ctx context.Context, key, source string) error {
	item, ok := w.inboxItemFor(key)
	if !ok || !item.OwnerDelivery() {
		return app.ErrOwnerDeliveryRequired
	}
	control := w.controlSource()
	if control == nil {
		return errNoRuntime
	}
	a, _ := control.Authority.(*runtimeControlAuthority)
	if a == nil || a.localControl == nil || a.runtime == nil {
		return errNoRuntime
	}
	if err := a.runtime.ConfirmOwnerDelivery(a.localControl.Context(ctx), item.Request, source); err != nil {
		return err
	}
	w.requestRepaint()
	return nil
}

type armedArchitectureRequest struct {
	key, action, id, language string
	session                   *app.ArchitectureReviewSession
	arm                       keyArm
}

func (w *Workspace) armArchitectureRequest(event KeyEvent, d v2Decision, action string) {
	req := d.feedback
	session := w.liveArchitectureReview(d.gate)
	s := w.v2CardState()
	s.mu.Lock()
	s.archRequestArmed = &armedArchitectureRequest{key: d.key, action: action, id: req.ID, language: req.Language, session: session, arm: w.armKey(event)}
	s.mu.Unlock()
	words := architecturereview.RequestUIStrings(req.Language)
	prompt := words["request_confirm_"+action]
	if action == "retry" && req.Reopens {
		prompt = words["reopen_prompt"] + " " + prompt
	}
	w.memoryAnswer(prompt, false)
}

func (w *Workspace) confirmArchitectureRequest(event KeyEvent, d v2Decision) bool {
	s := w.v2CardState()
	s.mu.Lock()
	armed := s.archRequestArmed
	s.archRequestArmed = nil
	s.mu.Unlock()
	if armed == nil {
		return false
	}
	words := architecturereview.RequestUIStrings(armed.language)
	if armed.key != d.key || armed.session == nil || armed.session != w.liveArchitectureReview(d.gate) || !w.deliberateConfirm(armed.arm, event) {
		w.memoryAnswer(words["request_action_cancelled"], false)
		return true
	}
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		if err := armed.session.ActOnRequest(ctx, armed.action, armed.id); err != nil {
			w.memoryAnswer(err.Error(), true)
		} else if armed.action == "retry" {
			w.memoryAnswer(words["request_retried"], false)
		} else {
			w.memoryAnswer(words["withdrawn"], false)
		}
	})
	return true
}

// handleV2PauseKey is the paused card's keys: Enter does what the card says,
// w waits for the reset, d shows the raw error, x asks to stop the run.
func (w *Workspace) handleV2PauseKey(event KeyEvent, z v2Pause) bool {
	if ui := &w.boardUI; ui.decisionStop {
		ui.decisionStop = false
		// Only a deliberate Enter stops the run: not x again (a held key
		// repeats it), not an Enter typed right after it.
		switch {
		case w.deliberateConfirm(ui.stopArm, event):
			w.stopPausedRun(w.workers.context())
			if ui.decisionFocus != "" {
				w.closeDecisionFocus()
			}
		case w.tooSoonEnter(ui.stopArm, event):
			w.setOutput(tooSoonNote("the run was not stopped", "Press x, then Enter a moment later."), false)
		default:
			w.setOutput("Run not stopped.", false)
		}
		return true
	}
	key := ""
	switch {
	case event.Type == KeyEnter:
		key = "⏎"
	case event.Type == KeyRune:
		key = string(event.Rune)
	}
	if webboard.PauseOp(key) == "pause/stop" {
		// x only asks; a deliberate Enter stops (handleDecisionFocusKey),
		// as the Web Board asks before its own stop.
		w.armRunStop(event)
		return true
	}
	if webboard.PauseOp(key) == "pause/accept-na" && slices.ContainsFunc(z.card.Actions, func(k vm.Key) bool { return k.Key == key }) {
		w.askKeyStep(event, "accept the N/A assessments (delivery stays paused)", func() {
			if err := w.acceptArchitectureNA(w.workers.context(), z, "terminal"); err != nil {
				w.setOutput(err.Error(), true)
				return
			}
			w.setOutput(architectureNAAccepted, false)
		})
		return true
	}
	if op := webboard.PauseOp(key); op == "pause/wait" && !event.At.IsZero() {
		// w read from the terminal asks before it sets the run to resume:
		// "wait for me" typed on the card used to arm it.
		w.askKeyStep(event, "resume the run by itself when the limit resets", func() { w.runPauseAction(op, z) })
		return true
	}
	if op := webboard.PauseOp(key); op == "pause/continue" && !event.At.IsZero() && !z.enter.retryDelivery {
		// Enter read from the terminal asks before it moves tasks to
		// another provider or resumes the run: a sentence typed on the
		// card and ended with Enter a moment later used to do it.
		w.askKeyStep(event, enterLabel(z), func() {
			now, ok := w.v2PauseNow(time.Now())
			if !ok || pausedRevision(now) != pausedRevision(z) {
				w.setOutput("That card changed; look at it again before deciding (o).", false)
				return
			}
			w.runPauseAction(op, now)
		})
		return true
	}
	return w.runPauseAction(webboard.PauseOp(key), z)
}

const architectureNAAccepted = "Your acceptance of the N/A assessments was recorded. Delivery still requires a passing review."

func (w *Workspace) acceptArchitectureNA(ctx context.Context, z v2Pause, origin string) error {
	m, service, runID, provider, err := w.marshalActive(ctx)
	if err != nil {
		return err
	}
	if runID != z.runID {
		return errors.New("the paused run changed")
	}
	ctx, err = w.manualOwner(ctx)
	if err != nil {
		return err
	}
	run, err := service.AcceptArchitectureNA(ctx, runID, z.card.Binding, origin)
	if err != nil {
		return err
	}
	w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, architectureNAAccepted))
	return nil
}

// armRunStop is x on the paused card: it asks before the run stops.
func (w *Workspace) armRunStop(event KeyEvent) {
	ui := &w.boardUI
	ui.decisionStop, ui.stopArm = true, w.armKey(event)
	w.setOutput(stopRunAsk, false)
}

// runPauseAction is shared by terminal controls and named web actions; the
// Web Board's stop comes here only after its own confirmation.
func (w *Workspace) runPauseAction(op string, z v2Pause) bool {
	ctx := w.workers.context()
	switch op {
	case "pause/continue":
		w.actOnPause(ctx, z)
	case "pause/wait":
		if z.until.IsZero() {
			w.memoryAnswer("This stop has no reset time to wait for; Enter does what the card says.", false)
			return true
		}
		w.armQuotaResume(context.Background(), z.until)
		w.memoryAnswer("Waiting: the run resumes at "+resetClock(z.until, time.Now())+" or as soon as a provider has limit left.", false)
	case "pause/details":
		if z.detail == "" {
			w.memoryAnswer("No raw error was recorded for this stop.", false)
		} else {
			w.memoryAnswer("Raw error: "+z.detail, true)
		}
	case "pause/stop":
		w.stopPausedRun(ctx)
	default:
		return false
	}
	return true
}

// actOnPause is Enter on the paused card, one handler for every cause:
// v2PauseNow chose what the cause needs (move the tasks to a provider with
// room, retry them in fresh sessions, the run's own resume), and this runs
// it, or waits for the reset when no provider has room.
func (w *Workspace) actOnPause(ctx context.Context, z v2Pause) {
	if z.wait {
		w.armQuotaResume(context.Background(), z.until)
		w.memoryAnswer("No provider has limit left yet: the run resumes as soon as one has, the work stays saved.", false)
		return
	}
	w.actOnStop(ctx, z.enter)
}

// stopPausedRun is x on the paused card: any armed auto-resume is cancelled
// and any Marshal operation stops (/marshal stop); the run and its work are
// kept, and /marshal resume continues it.
func (w *Workspace) stopPausedRun(ctx context.Context) {
	w.disarmQuotaResume()
	resp, err := boardStopHandle(w, ctx, "/marshal stop")
	if err != nil {
		w.memoryAnswer("Could not stop the run: "+err.Error(), true)
		return
	}
	_ = resp
	w.RecordActivity("Stopped here. The run and its work are kept; /marshal resume continues it.")
	w.memoryAnswer("Stopped. The run and its work are kept; /marshal resume continues it.", false)
}

// copyCardLink puts the review link on the clipboard.
func (w *Workspace) copyCardLink(link string) {
	if link == "" {
		w.memoryAnswer("No review link yet: a opens the architecture and makes one.", false)
		return
	}
	sure, err := w.copyBoardLink(link)
	switch {
	case err != nil:
		w.memoryAnswer("Could not reach the clipboard. Copy the link from the architecture card.", false)
	case sure:
		w.memoryAnswer("Copied the review link to the clipboard.", false)
	default:
		w.memoryAnswer("Sent the review link to your terminal's clipboard. If paste finds nothing, copy the link from the architecture card.", false)
	}
}

func isRune(event KeyEvent, r rune) bool { return event.Type == KeyRune && event.Rune == r }

// stopRunAsk names the key before the detail, so a narrow pane shows what to press.
const stopRunAsk = "Stop the run? Press Enter a moment later to stop it (the run and its work are kept, and /marshal resume continues it). Any other key cancels."

// sendReplyAsk is the question before a card sends reply to the Marshal.
func sendReplyAsk(reply string) string {
	return "Press Enter again a moment later to send “" + reply + "” to the Marshal as your reply. Any other key cancels."
}
