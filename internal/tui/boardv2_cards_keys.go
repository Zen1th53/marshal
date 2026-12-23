package tui

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/crashsend"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The keys of the Board v2 cards follow the primary owner action on Home
// or the decision the owner explicitly opened from the Inbox.
// Every key runs an operation the Board already has: opening the review in
// the browser (openArchitectureReview), the plan approval bound to the plan
// revision shown (decidePlanFromYou), the crash report question
// (decideCrashFromYou), the inbox's own decision keys (handleBoardInboxKey), the stop
// commands the inbox's stop entry runs (actOnStop), the quota card's
// auto-resume (armQuotaResume) and the classic owner cards' own key
// handlers (handleV2OwnerKey). On the architecture card, Enter and o open
// the Web Board's Architecture section.

// handleV2CardKey is a key while a Board v2 card is shown; it reports
// whether a card took it.
func (w *Workspace) handleV2CardKey(event KeyEvent) bool {
	now := time.Now()
	if d, ok := w.v2HomeDecisionNow(now); ok {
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
			// The key answers the card last painted, not whatever the
			// Board would build now: a card that changed since refuses it.
			painted := w.boardUI.decisionRev
			if painted == "" || painted != w.decisionRevision(d) {
				w.reofferOwnerCard()
				return true
			}
			w.settleKey(event, func() { w.answerCardKey(event, painted) })
		}
		return true
	}
	if ownerCardKind(d.kind) {
		return w.handleV2OwnerKey(event, d)
	}
	if (d.kind == decisionOldWorkers || d.kind == decisionWorkerLimit) && w.handleOwnKeyCard(event, w.boardUI.decisionRev) {
		return true
	}
	if quietCard(d.kind) && w.handleStateCardKey(event, d) {
		return true
	}
	ctx := w.workers.context()
	if d.kind == decisionInbox && w.inboxView.Confirming() {
		return w.handleBoardInboxKey(ctx, event)
	}
	if event.Type == KeyEsc {
		// "later": the card steps aside while it waits and the next
		// decision shows; the inbox still lists this one.
		if d.kind != decisionProviderHomes {
			w.dismissV2Card(d.key)
		}
		return true
	}
	switch d.kind {
	case decisionArchitecture:
		// Open only the revision this card shows.
		if event.Type == KeyEnter || isRune(event, 'o') || isRune(event, 'a') {
			w.openArchitectureGate(d.gate)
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

// answerCardKey answers the painted card. y on the delivery card asks first, as
// for a merge: what reaches the branch needs the Enter too.
func (w *Workspace) answerCardKey(event KeyEvent, revision string) {
	if isRune(event, 'y') {
		d, ok := w.v2HomeDecisionNow(time.Now())
		if w.boardUI.decisionFocus == focusDecision {
			d, ok = w.focusedDecisionNow(time.Now())
		}
		if ok && d.kind == decisionDelivery && !d.deliveryDeferred && w.decisionRevision(d) == revision {
			w.askKeyStep(event, lowerFirst(d.card.Title), func() {
				w.answerFromYouKey(KeyEvent{Type: KeyEnter}, revision)
			})
			return
		}
	}
	w.answerFromYouKey(event, revision)
}

func (w *Workspace) answerFromYouKey(event KeyEvent, revision string) {
	allow := !isRune(event, 'n')
	d, ok := w.v2HomeDecisionNow(time.Now())
	if w.boardUI.decisionFocus == focusDecision {
		d, ok = w.focusedDecisionNow(time.Now())
	}
	if !ok || w.decisionRevision(d) != revision {
		w.reofferOwnerCard()
		return
	}
	if d.kind == decisionRequirements && allow {
		if err := w.confirmRequirementsCard(d); err != nil {
			w.sayPressFailed("", err)
		}
		return
	}
	if !d.fromYou() && !d.deliveryDeferred {
		return
	}
	if d.deliveryDeferred && !allow {
		return
	}
	source := "operator delivery card"
	text, err := w.decideFromYou(w.workers.context(), d, allow, source)
	if errors.Is(err, errPlanCardChanged) {
		w.reofferOwnerCard()
	} else if err != nil {
		w.sayPressFailed("Decision failed: ", err)
	} else if d.kind == decisionImportedMemories && allow {
		w.openMemoryView()
	} else if d.kind != decisionProviderHomes {
		// The header follows the live home decision, including after a restart.
		w.memoryAnswer(text, false)
	}
}

func (w *Workspace) decideFromYou(ctx context.Context, d v2Decision, allow bool, deliverySource string) (string, error) {
	if w.answeredInHost(d, allow) {
		return w.decideInHost(d, allow)
	}
	if w.commandBusy.Load() && !(d.kind == decisionInbox && runningStepAsks(d.request)) {
		return "", errors.New("a command is still running on the Board")
	}
	defer w.requestRepaint()
	if d.taskApproval != nil {
		return w.decideProcess05Task(ctx, d.taskApproval.id, uuid.NewString(), true, allow, d.taskApproval)
	}
	switch d.kind {
	case decisionPlan:
		return w.decidePlanFromYou(ctx, d, allow)
	case decisionCrash:
		return w.decideCrashFromYou(ctx, d, allow)
	case decisionProviderHomes:
		return w.decideProviderHomes(ctx, d.key, allow)
	case decisionCodexAccount:
		return w.decideCodexAccount(ctx, d, allow)
	case decisionImportedMemories:
		return w.decideImportedMemories(allow), nil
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

// errPlanCardChanged refuses a plan approval whose plan is no longer the one
// the card showed.
var errPlanCardChanged = errors.New("the plan changed since this card showed it; look at the card again before approving")

// decidePlanFromYou answers the plan card. Not now sets it aside (the card
// "Show plan approval" brings it back); Approve approves the exact plan
// revision the card showed, never the one stored now. The Marshal's own
// pending /marshal approve request is decided when it carries the same
// snapshot; otherwise the approval runs as the typed /marshal approve does,
// but with the shown snapshot carried in.
func (w *Workspace) decidePlanFromYou(ctx context.Context, d v2Decision, allow bool) (string, error) {
	if d.deliveryDeferred {
		s := w.v2CardState()
		s.mu.Lock()
		delete(s.dismissed, d.key)
		s.mu.Unlock()
		return "Plan approval is open.", nil
	}
	if !allow {
		if d.card.Resume {
			return "The run remains paused for approval of the amended plan.", nil
		}
		w.dismissV2Card(d.key)
		return "Plan set aside. It is still waiting for you.", nil
	}
	reviewed, runID, err := w.shownPlanSnapshot(ctx, d)
	if err != nil {
		return "", err
	}
	if d.card.Resume {
		ctx = context.WithValue(ctx, resumeAmendmentKey{}, runID)
		return w.marshalApproveReviewed(ctx, &reviewed)
	}
	for _, item := range w.boardInbox() {
		r := item.Request
		if r.Kind != "marshal-command" || r.Object != "/marshal approve" || r.RunID != runID || r.OwnerConfirmation {
			continue
		}
		var bound app.PlanApprovalSnapshot
		if json.Unmarshal([]byte(r.ApprovalBinding), &bound) != nil || bound != reviewed {
			continue
		}
		decision := inbox.Decision{RequestKey: r.Key(), Canonical: item.Canonical, Blast: inbox.Blast(item), Action: 'a', Allow: true}
		if err := w.decideBoundInbox(ctx, decision, &r); err != nil {
			return "", err
		}
		return "Approve the plan: decided.", nil
	}
	return w.marshalApproveReviewed(ctx, &reviewed)
}

// shownPlanSnapshot is the approval snapshot of the plan revision card d
// showed, and its run. It refuses with errPlanCardChanged when the run is
// not the card's, is no longer drafting, or its plan digest or approval
// snapshot differs from the one shown (or moves while it is read).
func (w *Workspace) shownPlanSnapshot(ctx context.Context, d v2Decision) (app.PlanApprovalSnapshot, string, error) {
	var zero app.PlanApprovalSnapshot
	p := w.marshalPanel()
	if p == nil || d.card.Plan == nil || planPreviewOf(p.run).Digest != d.card.Plan.Digest {
		return zero, "", errPlanCardChanged
	}
	_, service, runID, _, err := w.marshalActive(ctx)
	if err != nil {
		return zero, "", err
	}
	if runID != p.RunID {
		return zero, "", errPlanCardChanged
	}
	first, err := service.PlanApprovalSnapshot(ctx, runID)
	if err != nil {
		return zero, "", err
	}
	run, err := service.Snapshot(ctx, runID)
	if err != nil {
		return zero, "", err
	}
	second, err := service.PlanApprovalSnapshot(ctx, runID)
	if err != nil {
		return zero, "", err
	}
	if first != second || run.State != marshal.Drafting || planPreviewOf(run).Digest != d.card.Plan.Digest {
		return zero, "", errPlanCardChanged
	}
	return first, runID, nil
}

// decideCrashFromYou answers the one-time crash report question: Always
// send or Never send, both kept for good (chooseCrashReports). Nothing is
// sent before this answer.
func (w *Workspace) decideCrashFromYou(ctx context.Context, d v2Decision, allow bool) (string, error) {
	if w.crashAskNow() != strings.TrimPrefix(d.key, crashCardPrefix) {
		return "", errors.New("the crash report question is no longer open")
	}
	choice := crashsend.ChoiceNever
	if allow {
		choice = crashsend.ChoiceAlways
	}
	w.chooseCrashReports(ctx, choice)
	return crashsend.Outcome(choice), nil
}

func (w *Workspace) askPauseContinue(event KeyEvent, z v2Pause, act func()) {
	// y read from the terminal asks; Enter a moment later runs the
	// card's own action. A y alone never does.
	label := ""
	if i := slices.IndexFunc(z.card.Actions, func(k vm.Key) bool { return k.Key == "y" }); i >= 0 {
		label = z.card.Actions[i].Label
	}
	w.askKeyStep(event, label, act)
	if w.typing.ask != nil {
		w.typing.ask.pauseBound = true
	}
}

// handleV2PauseKey handles recovery, details and the Stop confirmation.
func (w *Workspace) handleV2PauseKey(event KeyEvent, z v2Pause) bool {
	if event.Type == KeyRune && !event.Burst && !w.boardUI.decisionStop && z.checkers[string(event.Rune)] != "" {
		w.runPauseAction("pause/check-"+string(event.Rune), z)
		return true
	}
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
			w.setOutput(tooSoonNote("the run was not stopped", "Press x, then Enter a moment later."), true)
		default:
			w.setOutput("Run not stopped.", false)
		}
		return true
	}
	if event.Type == KeyEnter || isRune(event, 'y') {
		if event.Burst {
			return true
		}
		rev := z.enter.binding
		act := func() {
			if current, ok := w.currentPause(rev); ok {
				w.runPauseAction("pause/continue", current)
			}
		}
		if isRune(event, 'y') && !event.At.IsZero() {
			w.askPauseContinue(event, z, act)
			return true
		}
		w.settleKey(event, act)
		return true
	}
	if event.Type != KeyRune {
		return false
	}
	key := string(event.Rune)
	op := webboard.PauseOp(key)
	if op == "pause/keep" && z.canKeepBranch() {
		w.askKeyStep(event, "keep the integration branch and close without delivery", func() {
			if current, ok := w.currentPause(z.enter.binding); ok {
				w.runPauseAction(op, current)
			}
		})
		return true
	}
	if op == "pause/stop" {
		// x only asks; a deliberate Enter stops (handleDecisionFocusKey),
		// as the Web Board asks before its own stop.
		w.armRunStop(event, z)
		return true
	}
	if op == "pause/accept-na" && slices.ContainsFunc(z.card.Actions, func(k vm.Key) bool { return k.Key == key }) {
		w.askKeyStep(event, "accept the N/A assessments (delivery stays paused)", func() {
			if err := w.acceptArchitectureNA(w.workers.context(), z, "terminal"); err != nil {
				if !w.sayStillInHost(err) {
					w.setOutput(err.Error(), true)
				}
				return
			}
			w.setOutput(architectureNAAccepted, false)
		})
		return true
	}
	if op == "pause/drop-task" {
		if z.dropTask == "" {
			return false
		}
		w.askKeyStep(event, "drop "+z.dropTask+" and require a revised plan", func() {
			current, ok := w.v2PauseNow(time.Now())
			if !ok || current.enter.binding != z.enter.binding || current.dropTask != z.dropTask {
				w.setOutput("That card changed. Look at it again before deciding.", true)
				return
			}
			text, err := w.dropPausedTask(w.workers.context(), current)
			if err == nil {
				w.setOutput(text, false)
			} else if !w.sayStillInHost(err) {
				w.setOutput(err.Error(), true)
			}
		})
		if w.typing.ask != nil {
			w.typing.ask.pauseBound = true
		}
		return true
	}
	if op == "pause/wait" && !event.At.IsZero() {
		// w read from the terminal asks before it sets the run to resume:
		// "wait for me" typed on the card used to arm it.
		w.askKeyStep(event, "resume the run by itself when the limit resets", func() { w.runPauseAction(op, z) })
		return true
	}
	return w.runPauseAction(op, z)
}

// currentPause keeps a key bound to the recovery the owner saw.
func (w *Workspace) currentPause(revision string) (v2Pause, bool) {
	z, ok := w.v2PauseNow(time.Now())
	if ok && z.enter.binding == revision {
		if d, shown := w.v2HomeDecisionNow(time.Now()); !shown || !d.card.Resume {
			return z, true
		}
	}
	w.reofferOwnerCard()
	return v2Pause{}, false
}

func (w *Workspace) reofferOwnerCard() {
	w.refreshOwnerCardSoon()
	w.requestRepaint()
	w.memoryAnswer("The Board changed. Review the current From you action.", false)
}

func (w *Workspace) refreshOwnerCardSoon() {
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		w.refreshBoard(ctx)
		w.refreshGates(ctx)
		w.requestRepaint()
	})
}

const architectureNAAccepted = "Your acceptance of the N/A assessments was recorded. Delivery still requires a passing review."

func (w *Workspace) acceptArchitectureNA(ctx context.Context, z v2Pause, origin string) error {
	if w.attachedWindow() {
		_, err, _ := w.pressPauseInHost("accept-na", z)
		return err
	}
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
	ui.stopPrompt = prompt
	w.setOutput(prompt, false)
}

// runPauseAction is shared by terminal controls and named web actions; the
// Web Board's stop comes here only after its own confirmation.
func (w *Workspace) runPauseAction(op string, z v2Pause) bool {
	ctx := w.workers.context()
	if w.attachedWindow() && (strings.HasPrefix(op, "pause/check-") || op == "pause/keep" || op == "pause/continue" || op == "pause/wait" || op == "pause/stop") {
		if text, err, handled := w.pressPauseInHost(op, z); err != nil {
			w.sayHostPressFailed(err)
			return true
		} else if handled {
			if text != "" {
				w.memoryAnswer(text, false)
			}
			return true
		}
	}
	if strings.HasPrefix(op, "pause/check-") {
		if err := w.choosePauseChecker(ctx, z, op); err != nil {
			w.memoryAnswer(err.Error(), true)
			return true
		}
		op = "pause/continue"
	}
	switch op {
	case "pause/keep":
		if !z.canKeepBranch() {
			return false
		}
		owner, err := w.manualOwner(ctx)
		if err != nil {
			w.memoryAnswer(err.Error(), true)
			return true
		}
		m, service, id, provider, err := w.marshalActive(owner)
		if err != nil || id != z.runID {
			w.memoryAnswer(errCardGone.Error(), true)
			return true
		}
		text, err := w.marshalCloseUndelivered(owner, m, service, id, provider)
		if err != nil {
			w.memoryAnswer(err.Error(), true)
		} else {
			w.memoryAnswer(text, false)
		}
	case "pause/change":
		if z.card.Kind != pauseRework {
			return false
		}
		w.openSay()
	case "pause/continue":
		// The Web's press has no owner in its context yet, the terminal's has.
		if owner, err := w.manualOwner(ctx); err == nil {
			ctx = owner
		}
		w.actOnPause(ctx, z)
	case "pause/wait":
		if z.until.IsZero() {
			w.memoryAnswer("This stop has no reset time to wait for. Press y for the card’s main action.", false)
			return true
		}
		w.armQuotaResume(context.Background(), z.until)
		w.memoryAnswer("Waiting: the run resumes at "+resetClock(z.until, time.Now())+" or as soon as a provider has limit left.", false)
	case "pause/details":
		if z.detail == "" {
			w.memoryAnswer("No raw error was recorded for this stop.", false)
		} else if z.card.Kind == pauseRework {
			w.memoryAnswer(z.detail, false)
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

func (w *Workspace) choosePauseChecker(ctx context.Context, z v2Pause, op string) error {
	p := z.checkers[strings.TrimPrefix(op, "pause/check-")]
	if p == "" || isAutomaticProposalContext(ctx) || z.cause != pauseFinalCheck || z.deliverAnyway {
		return errCardGone
	}
	owner, err := w.manualOwner(ctx)
	if err != nil {
		return err
	}
	if err = w.runtime.Marshal().ChooseRetryChecker(owner, z.runID, z.noticeID, p); err != nil {
		return errCardGone
	}
	return nil
}

func (w *Workspace) dropPausedTask(ctx context.Context, z v2Pause) (string, error) {
	if w.attachedWindow() {
		text, err, _ := w.pressPauseInHost("drop", z)
		return text, err
	}
	_, service, runID, _, err := w.marshalActive(ctx)
	if err != nil {
		return "", err
	}
	if runID != z.runID || z.dropTask == "" {
		return "", errors.New("the rework pause changed")
	}
	return w.marshalRunCommand(ctx, service, runID, app.RunCommandInput{Operation: "cancel", TaskID: z.dropTask, Source: "rework-card"})
}

// actOnPause runs the paused card’s main action:
// v2PauseNow chose what the cause needs (move the tasks to a provider with
// room, retry them in fresh sessions, the run's own resume), and this runs
// it, or waits for the reset when no provider has room.
func (w *Workspace) actOnPause(ctx context.Context, z v2Pause) {
	if z.wait {
		w.armQuotaResume(context.Background(), z.until)
		w.memoryAnswer("No provider has limit left yet: the run resumes as soon as one has, the work stays saved.", false)
		return
	}
	if z.needsReworkPlan() {
		text, err := w.continueRework(ctx, z)
		if err != nil {
			w.setOutput(err.Error(), true)
		} else {
			w.setOutput(text, false)
		}
		return
	}
	w.actOnStop(pauseContinueContext(ctx, z), z.enter)
}

type deliverAnywayKey struct{}

func pauseContinueContext(ctx context.Context, z v2Pause) context.Context {
	if z.cause == pauseSafety {
		ctx = context.WithValue(ctx, safetyContinueKey{}, z.card.Binding)
	}
	if z.cause == pauseFinalCheck && z.enter.action == marshal.PauseResume {
		if z.deliverAnyway {
			ctx = context.WithValue(ctx, deliverAnywayKey{}, true)
		}
		ctx = context.WithValue(ctx, finalCheckContinueKey{}, finalCheckTarget{z.runID, z.card.Binding})
	}
	return ctx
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
const stopRunAsk = "Stop running work? Press Enter in a moment. Worktrees, branches and hand-ins stay. Choose Ctrl+K Continue or use the Web Continue button when ready."

// sendReplyAsk is the question before a card sends reply to the Marshal.
func sendReplyAsk(reply string) string {
	return "Press Enter again a moment later to send “" + reply + "” to the Marshal as your reply. Any other key cancels."
}
