package tui

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app"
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
// handlers (handleV2OwnerKey). On the architecture card, Enter and o open
// the Web Board's Architecture section.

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
	if (d.fromYou() || d.deliveryDeferred) && (event.Type == KeyEnter || isRune(event, 'y') || isRune(event, 'n')) {
		if !event.Burst {
			w.settleKey(event, func() { w.answerFromYouKey(event, w.decisionRevision(d)) })
		}
		return true
	}
	if ownerCardKind(d.kind) {
		return w.handleV2OwnerKey(event, d)
	}
	ctx := w.workers.context()
	s := w.v2CardState()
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
		// The card's one key: o or Enter opens the revision this card shows.
		if event.Type == KeyEnter || isRune(event, 'o') {
			w.openArchitectureGate(d.gate)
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
	case decisionInbox:
		if d.fromYou() {
			return false
		}
		if event.Type == KeyEnter || isRune(event, 'a') || isRune(event, 'd') {
			return w.handleBoardInboxKey(ctx, event)
		}
	}
	return false
}

func (w *Workspace) answerFromYouKey(event KeyEvent, revision string) {
	allow := !isRune(event, 'n')
	d, ok := w.v2DecisionNow(time.Now())
	if !ok || (!d.fromYou() && !d.deliveryDeferred) || w.decisionRevision(d) != revision {
		w.memoryAnswer("That card changed. Look at the next card before deciding.", false)
		return
	}
	if d.deliveryDeferred && !allow {
		return
	}
	source := "operator delivery card"
	text, err := w.decideFromYou(w.workers.context(), d, allow, source)
	if err != nil {
		w.memoryAnswer("Decision failed: "+err.Error(), true)
	} else {
		w.memoryAnswer(text, false)
	}
}

func (w *Workspace) decideFromYou(ctx context.Context, d v2Decision, allow bool, deliverySource string) (string, error) {
	if w.commandBusy.Load() {
		return "", errors.New("a command is still running on the Board")
	}
	defer w.requestRepaint()
	if d.taskApproval != nil {
		return w.decideProcess05Task(ctx, d.taskApproval.id, uuid.NewString(), true, allow, d.taskApproval)
	}
	item, ok := w.inboxItemFor(d.key)
	if !ok || item.Request != d.request {
		return "", errors.New("the request is no longer pending")
	}
	if d.kind == decisionDelivery {
		if !item.OwnerDelivery() {
			return "", app.ErrOwnerDeliveryRequired
		}
		if d.deliveryDeferred {
			s := w.v2CardState()
			s.mu.Lock()
			delete(s.dismissed, d.key)
			s.mu.Unlock()
			return "Delivery actions are open.", nil
		}
		if !allow {
			w.dismissV2Card(d.key)
			return "Delivery set aside. It is still waiting for you.", nil
		}
		control := w.controlSource()
		if control == nil {
			return "", errNoRuntime
		}
		a, _ := control.Authority.(*runtimeControlAuthority)
		if a == nil || a.localControl == nil || a.runtime == nil {
			return "", errNoRuntime
		}
		if err := a.runtime.ConfirmOwnerDelivery(a.localControl.Context(ctx), item.Request, deliverySource); err != nil {
			return "", err
		}
		return "Delivery confirmed.", nil
	}
	action := 'd'
	if allow {
		action = 'a'
	}
	decision := inbox.Decision{RequestKey: item.Request.Key(), Canonical: item.Canonical, Blast: inbox.Blast(item), Action: action, Allow: allow}
	if err := w.decideBoundInbox(ctx, decision, &d.request); err != nil {
		return "", err
	}
	label := d.card.Actions[1].Label
	if allow {
		label = d.card.Actions[0].Label
	}
	return label + ": decided.", nil
}

// handleV2PauseKey handles recovery, details and the Stop confirmation.
func (w *Workspace) handleV2PauseKey(event KeyEvent, z v2Pause) bool {
	if ui := &w.boardUI; ui.decisionStop {
		ui.decisionStop = false
		// Only a deliberate Enter stops the run: not x again (a held key
		// repeats it), not an Enter typed right after it.
		switch {
		case w.deliberateConfirm(ui.stopArm, event):
			w.runPauseAction("pause/stop", z)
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
		w.armRunStop(event, z)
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
func (w *Workspace) armRunStop(event KeyEvent, z v2Pause) {
	ui := &w.boardUI
	ui.decisionStop, ui.stopArm = true, w.armKey(event)
	prompt := stopRunAsk
	if z.cause == pauseSafety {
		prompt = "Stop at this safety limit? Press Enter in a moment to confirm. Active workers can still hand in their work."
	}
	w.setOutput(prompt, false)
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
		if z.cause == pauseSafety {
			w.stopSafetyDecision(ctx, z)
		} else {
			w.runCommand(ctx, "/stop")
		}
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
	if z.cause == pauseSafety {
		ctx = context.WithValue(ctx, safetyContinueKey{}, z.card.Binding)
	}
	w.actOnStop(ctx, z.enter)
}

func (w *Workspace) stopSafetyDecision(ctx context.Context, z v2Pause) {
	m, service, runID, provider, err := w.marshalActive(ctx)
	if err == nil && runID != z.runID {
		err = errors.New("The safety decision changed.")
	}
	if err == nil {
		ctx, err = w.manualOwner(ctx)
	}
	if err == nil {
		err = service.StopAtSafetyDecision(ctx, runID, z.card.Binding)
	}
	if err != nil {
		w.memoryAnswer(err.Error(), true)
		return
	}
	if run, err := service.Snapshot(ctx, runID); err == nil {
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "Stopped by the owner."))
	}
	w.memoryAnswer("Stopped. Active workers can finish and hand in their work.", false)
}

func isRune(event KeyEvent, r rune) bool { return event.Type == KeyRune && event.Rune == r }

// stopRunAsk names the key before the detail, so a narrow pane shows what to press.
const stopRunAsk = "Stop running work? Press Enter in a moment. Worktrees, branches and hand-ins stay. Type continue when ready."

// sendReplyAsk is the question before a card sends reply to the Marshal.
func sendReplyAsk(reply string) string {
	return "Press Enter again a moment later to send “" + reply + "” to the Marshal as your reply. Any other key cancels."
}
