package tui

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// Keep one per Console session on the terminal event loop. The shell owns
// focus, including Tab and returning to the composer after closing a panel.
type consoleAttention struct {
	w        *Workspace
	dock     console.Attention
	arm      keyArm
	evidence attentionEvidence
	event    KeyEvent  // the key being handled
	early    time.Time // the last Enter that came too soon
	number   *typedNumber
	// drawn is the card of the last paint and drawnAt when it first came there.
	drawn      console.AttentionID
	drawnAt    time.Time
	fullReason console.AttentionID
	// warning is the machine warning of the last paint. It is not a card: it
	// has nothing to press and hides nothing.
	warning []string
	ways    []way // the buttons in the cards' sentences
	// late are the answers that the host is still carrying out, by card.
	late map[console.AttentionID]*latePress
}

func (a *consoleAttention) dispose() { *a = consoleAttention{} }

type attentionQueue struct {
	items     []console.AttentionItem
	decisions map[console.AttentionID]v2Decision
	pause     v2Pause
	turn      manualTurn
	// turnDigest is the hand-in that a Return on that card sends back.
	turnDigest string
	ways       []way // the buttons in the sentences of the cards
}

// hostedPermissionDecision follows the Board copy back to the original ask.
// Use the holder's conversation and full provider ID, as HostChat.Decide does.
// The displayed request may have a shortened ID and masked text.
func (w *Workspace) hostedPermissionDecision(req permission.Request) string {
	key := req.Key()
	holder := w.chatAskHolder(key)
	holder.chat.mu.Lock()
	view, _ := holder.chat.tr.(*hostChatView)
	ask, ok := holder.chat.asks[key]
	holder.chat.mu.Unlock()
	if view == nil || !ok || ask.ID == "" {
		return ""
	}
	for _, open := range view.Conversation().Asks() {
		if open.Seen.Ask.ID == ask.ID {
			return open.Decision.ID
		}
	}
	return ""
}

// attentionQueue is everything that waits for the owner on the Board, in the
// order the Console offers it. A frame passes the Board it paints.
func (w *Workspace) attentionQueue(boards ...vm.Board) attentionQueue {
	in, b := w.queueNow(boards)
	found, preferred := w.v2Candidates(w.v2OwnerCards(), in.now, in.panel, in.v.board.Inbox, in.v.gates, w.preferredDecision())
	blocks := in.architectureBlocks()
	selected, _ := w.selectV2Decision(found, in.panel, preferred, blocks)
	set := map[string]bool{}
	rank := func(d v2Decision) fromYouUrgency {
		if d.key == selected.key {
			return -1
		}
		if set[d.key] {
			return fromYouIdle
		}
		return d.urgency(blocks)
	}
	// A card set aside still waits, so it stays in the queue, last.
	state := w.v2CardState()
	state.mu.Lock()
	for _, d := range found {
		if state.dismissed[d.key] && !d.card.Resume && d.key != preferred {
			set[d.key] = true
		}
	}
	state.mu.Unlock()
	slices.SortStableFunc(found, func(x, y v2Decision) int { return cmp.Compare(rank(x), rank(y)) })
	found = slices.DeleteFunc(found, func(d v2Decision) bool {
		return d.card.AnswerPending || d.card.UncountedGate
	})
	q := attentionQueue{decisions: make(map[console.AttentionID]v2Decision)}
	for _, d := range found {
		if set[d.key] && (d.kind == decisionDelivery || d.kind == decisionPlan) {
			d = deferredCard(d)
		}
		card := w.boardDecisionCard(d, in.v.gates)
		w.cleanAttentionCard(card)
		if !oneOf(d.kind, decisionInbox, decisionAsk, decisionPlan, decisionRequirements, decisionArchitecture) {
			q.ways = append(q.ways, plainCard(card)...) // the words of these cards are Marshal's own
		}
		it, ok := console.AttentionDecision(*card, w.inboxItemFor)
		if !ok {
			continue
		}
		if d.kind == decisionInbox {
			it.Where = "Click a button or use the key shown. Typing yes or no does not answer."
		}
		if d.kind == decisionRequirements {
			it.Where = "s to type a correction"
		}
		if d.taskApproval != nil {
			for _, approval := range in.panel.approvals {
				if approval.ApprovalID == d.taskApproval.id && approval.ExpiresAt != nil {
					it.Expires = *approval.ExpiresAt
					break
				}
			}
		}
		it.Offer = set[d.key] || d.urgency(blocks) > fromYouDecision
		it.Urgent = d.kind == decisionInbox && (d.request.Kind == "credential" || d.request.Kind == "credential-bound")
		if d.kind == decisionDelivery {
			it.Call = d.request.SourceOccurrence
			it.Tree = d.request.RunID // the run: its merged tasks have the changes
		}
		if task, ok := attentionTask(d.request, in.panel.RunID, in.run); ok {
			it.Tree = task.ResultCommit
		}
		if d.kind == decisionFinished {
			it.Tree = d.card.Binding // the run: its delivered tasks have the changes
		}
		if _, duplicate := q.decisions[it.ID()]; duplicate {
			continue
		}
		d.card.Choices = card.Choices
		q.decisions[it.ID()] = d
		q.items = append(q.items, it)
	}
	w.addWaiting(&q, in, b)
	w.addWebOffer(&q)
	for i, it := range q.items {
		// Every answer takes one click. The choice of the Marshal's engine and the
		// rework card have a click of their own: the rework card asks before it
		// drops a task or stops the run.
		q.items[i].Clickable = it.Card.Kind != console.PlannerCard && !(it.Card.Kind == waitsPause && q.pause.card.Kind == pauseRework)
	}
	return q
}

// Only a task proposal carrying the command digest binds a hand-in.
// Request.TaskID here is a run revision, not the task being reviewed.
func attentionTask(r permission.Request, runID string, run marshal.Run) (marshal.Task, bool) {
	if r.Kind != "marshal-command" || r.RunID == "" || r.RunID != runID || r.ApprovalBinding == "" {
		return marshal.Task{}, false
	}
	fields := strings.Fields(r.Object)
	if len(fields) < 3 || fields[0] != "/marshal" || (fields[1] != "accept" && fields[1] != "return") {
		return marshal.Task{}, false
	}
	for _, t := range run.Tasks {
		if t.PlanTaskID == fields[2] && t.ResultCommit != "" && app.TaskCommandDigest(t) == r.ApprovalBinding {
			return t, true
		}
	}
	return marshal.Task{}, false
}

func (w *Workspace) cleanAttentionCard(c *vm.Decision) {
	clean := w.redactedLabel
	c.Title, c.Summary, c.ChangedNote, c.SelfApproval = clean(c.Title), clean(c.Summary), clean(c.ChangedNote), clean(c.SelfApproval)
	c.Link = ""
	c.Lines = slices.Clone(c.Lines)
	for i := range c.Lines {
		l := &c.Lines[i]
		l.Label, l.Text, l.Note = clean(l.Label), clean(l.Text), clean(l.Note)
	}
	for i := range c.Choices {
		c.Choices[i].Label = clean(c.Choices[i].Label)
	}
	if c.Plan != nil {
		plan := *c.Plan
		plan.Tasks = slices.Clone(plan.Tasks)
		for i := range plan.Tasks {
			t := &plan.Tasks[i]
			t.ID, t.Title = clean(t.ID), clean(t.Title)
			t.DependsOn, t.Files, t.Criteria, t.Checks = w.webSecrets(t.DependsOn), w.webSecrets(t.Files), w.webSecrets(t.Criteria), w.webSecrets(t.Checks)
		}
		c.Plan = &plan
	}
}

func (q attentionQueue) supports(id console.AttentionID, c vm.Choice) bool {
	d, ok := q.decisions[id]
	if !ok || c.Local || !slices.Contains(d.card.Choices, c) {
		return false
	}
	switch c.ID {
	case fromYouChoice, settingRaiseChoice:
		return d.fromYou()
	case "inbox.return":
		return d.kind == decisionInbox && (!d.fromYou() || d.request.Kind == app.MarshalToolPermissionKind)
	case "inbox.decide":
		return d.kind == decisionInbox && !d.fromYou()
	case showDeliveryChoice:
		return d.deliveryDeferred
	case "card.choose":
		return d.kind == decisionAsk || d.kind == decisionGuard || d.kind == decisionNext
	case oldWorkersRemove, oldWorkersKeep, oldWorkersList:
		return d.kind == decisionOldWorkers
	case limitLowContinue, limitLowWait, finishedSeen, adapterFetch, adapterNode, adapterClose:
		return quietCard(d.kind)
	case console.PlannerChoice:
		return d.kind == console.PlannerCard
	case workerLimitRetry, workerLimitMove, workerLimitWait, workerLimitStop:
		return d.kind == decisionWorkerLimit
	case "requirements.confirm":
		return d.kind == decisionRequirements
	case "change.apply", "change.keep", "change.release":
		return d.kind == decisionChange
	case "architecture.open":
		return d.kind == decisionArchitecture
	case pauseKeepChoice, "pause.rework":
		return d.kind == waitsPause
	case webOpenChoice:
		return d.kind == waitsWeb
	case manualTurnChoice, manualStepChoice, pauseContinueChoice:
		return d.kind == waitsManual || d.kind == waitsPause
	}
	return false
}

// waitForHost takes the keys off the card while the host carries the answer out.
func (a *consoleAttention) waitForHost(id console.AttentionID, late *latePress) console.AttentionResult {
	if a.late == nil {
		a.late = map[console.AttentionID]*latePress{}
	}
	a.late[id] = late
	return console.AttentionResult{Sent: true, Feedback: late.Error()}
}

// settleLate gives a card its keys back when the host refused its answer.
func (a *consoleAttention) settleLate() {
	for id, late := range a.late {
		answer := late.outcome.Load()
		if answer == nil {
			continue
		}
		delete(a.late, id)
		if answer.err != nil {
			a.dock.Reopen(id, a.w.redactedLabel(plainCommandError("That", answer.err)))
		}
	}
}

func (a *consoleAttention) submit(ans console.AttentionAnswer) console.AttentionResult {
	w := a.w
	q := w.attentionQueue()
	stale := console.AttentionResult{Stale: true}
	id := ans.ID
	if !q.supports(id, ans.Choice) || !id.Expires.IsZero() && !time.Now().Before(id.Expires) {
		return stale
	}
	d := q.decisions[id]
	if result, done := a.submitWaiting(q, id, d, ans.Choice, ans.Note); done {
		return result
	}
	ctx := w.workers.context()
	var err error
	var feedback string
	switch ans.Choice.ID {
	case "inbox.decide", "inbox.return":
		if ans.Expected == nil || *ans.Expected != d.request || ans.Inbox == nil {
			return stale
		}
		decision := *ans.Inbox
		if ans.Choice.ID == "inbox.return" && decision.Action != 'r' || ans.Choice.ID == "inbox.decide" && (decision.Action == 'r' || decision.Allow != (ans.Choice.Value == "allow")) {
			return stale
		}
		decision.Reason = w.redactedLabel(decision.Reason)
		err = w.decideBoundInbox(ctx, decision, ans.Expected)
	case "card.choose":
		ask := w.currentAsk()
		n, e := strconv.Atoi(strings.TrimPrefix(ans.Choice.Value, "ask:"))
		if e != nil || ask == nil || ask.decisionKey() != d.key || n < 0 || n >= len(ask.Choices) || ask.answerPending() {
			return stale
		}
		result := w.answerAskBound(ctx, askAnswerBinding{Project: ask.Project, ID: ask.ID, Launch: ask.Launch, Revision: ask.Revision, Actor: "owner:tui", Choice: n})
		switch result.Status {
		case "stale":
			return stale
		case app.OwnerAnswerQueued:
			return console.AttentionResult{Sent: true, Feedback: askAnswerWaiting}
		}
		err = result.Err
	case limitLowContinue, limitLowWait, finishedSeen, adapterFetch, adapterNode, adapterClose:
		feedback, err = w.decideStateCard(d.key, ans.Choice.ID, ans.Choice.Value)
		if errors.Is(err, errStateCardGone) {
			return stale
		}
	case oldWorkersRemove, oldWorkersKeep, oldWorkersList:
		feedback, err = w.decideOldWorkers(id.Revision, ans.Choice.ID)
		if errors.Is(err, errOldWorkersChanged) {
			return stale
		}
	case workerLimitRetry, workerLimitMove, workerLimitWait, workerLimitStop:
		feedback, err = w.decideWorkerLimit(id.Revision, ans.Choice.ID)
		if errors.Is(err, errWorkerLimitChanged) {
			return stale
		}
	default:
		feedback, err = w.decideFromYou(ctx, d, ans.Choice.Value == "allow", "operator delivery card")
		if err == nil && d.kind == decisionImportedMemories && ans.Choice.Value == "allow" {
			// The question stays open, so the card must stay usable: it is
			// not marked as answered.
			w.openMemoryView()
			return console.AttentionResult{}
		}
	}
	if errors.Is(err, errPlanCardChanged) {
		return stale
	}
	if late := stillInHost(err); late != nil {
		return a.waitForHost(id, late)
	}
	if err != nil {
		return console.AttentionResult{Feedback: w.redactedLabel(err.Error())}
	}
	// The page about Node.js answers nothing: the card stays, and so do its answers.
	return console.AttentionResult{Sent: ans.Choice.ID != adapterNode, Feedback: w.redactedLabel(feedback)}
}

// attentionEvidence is collected off the paint path. Use the same retained
// hand-in as task details, never the current checkout or an unrelated task.
type attentionEvidence struct {
	revision, tree string
	files          []console.AttentionFile
}

func (w *Workspace) loadAttentionEvidence(ctx context.Context, req permission.Request) attentionEvidence {
	service, runID, run := w.webDetailRun(ctx)
	if service == nil {
		return attentionEvidence{}
	}
	task, ok := attentionTask(req, runID, run)
	if !ok {
		return attentionEvidence{}
	}
	h, _, ok := latestAttempt(ctx, service, runID, task)
	if !ok || h.ResultCommit != task.ResultCommit || h.BaseCommit != task.BaseCommit {
		return attentionEvidence{}
	}
	return w.attentionFiles(permissionCardKey(req), h)
}

func (w *Workspace) attentionFiles(revision string, h marshal.HandIn) attentionEvidence {
	ev := attentionEvidence{revision: revision, tree: h.ResultCommit}
	for _, file := range splitDiffFiles(w.redactedLabel(h.Diff)) {
		ev.files = append(ev.files, console.AttentionFile{Name: diffFileName(file), Diff: file})
	}
	return ev
}

func (a *consoleAttention) sync(keys bool, event KeyEvent, boards ...vm.Board) {
	w := a.w
	a.event = event
	a.settleLate()
	q := w.attentionQueue(boards...)
	a.ways = q.ways
	for i, it := range q.items {
		if it.Card.Kind == waitsPause && it.ID() == a.fullReason && q.pause.card.Kind == pauseRework {
			plain, more := plainWays(w.redactedLabel(q.pause.detail))
			q.items[i].Card.Summary, a.ways = plain, append(a.ways, more...)
		}
		if it.Tree != "" && it.Tree == a.evidence.tree && it.Card.Revision == a.evidence.revision {
			q.items[i].Files = a.evidence.files
		}
		for _, text := range cardTexts(&q.items[i].Card) {
			*text = gluedWays(*text, a.ways) // render's caller takes the glue out
		}
	}
	a.dock.Sync(q.items, time.Now(), keys, console.AttentionWarning{}, console.AttentionController{
		Supports: q.supports, Submit: a.submit,
		Arm: func() { a.arm = w.armKey(event) },
		RouteStop: func(k console.AttentionKey) bool {
			if k.Key != "ctrl+x" && k.Key != "X" {
				return false
			}
			if !event.Burst || w.stopAsk.Load() {
				if event.Type == KeyCtrlX {
					w.confirmStopKey(w.workers.context(), event, "Ctrl+X")
				} else {
					w.stopManualAttemptKey(event)
				}
			}
			return true
		},
	})
}

// hostWarning is the machine's most urgent warning in Manual mode, in the words
// and the order of the Web Board. In Auto mode Marshal lowers the number of
// workers itself, so neither screen shows it there.
func (w *Workspace) hostWarning(b vm.Board) (console.AttentionWarning, bool) {
	h := w.hostWatch.Load()
	if h == nil || b.Top.ChooseWorkMode || b.Top.WorkMode != string(marshal.WorkModeManual) {
		return console.AttentionWarning{}, false
	}
	warnings := app.HostGuardStateOf(h.observation()).Warnings
	if len(warnings) == 0 {
		return console.AttentionWarning{}, false
	}
	first := warnings[0]
	return console.AttentionWarning{Reason: first.Reason + " · " + first.Reading, Suggestion: first.Suggestion}, true
}

// hostWarningRows leaves the warning out of a window with no room for it. With
// no warning of the machine the rows name a core file changed in the project.
func (w *Workspace) hostWarningRows(v console.ThreadView, boards ...vm.Board) []string {
	if len(boards) == 0 || v.Rows < 8 {
		return nil
	}
	warning, ok := w.hostWarning(boards[0])
	if !ok {
		what, instead, _ := strings.Cut(boards[0].Home.ChangedCoreCopy.Notice(), "; ")
		warning = console.AttentionWarning{Reason: what, Suggestion: instead}
	}
	var notice console.Attention
	notice.Sync(nil, time.Now(), false, warning, console.AttentionController{})
	return notice.Render(v)
}

// render takes only the space available above the composer.
func (a *consoleAttention) render(v console.ThreadView, keys bool, boards ...vm.Board) []string {
	if a.w == nil {
		return nil
	}
	a.warning = a.w.hostWarningRows(v, boards...)
	v.Rows -= len(a.warning)
	a.sync(keys, KeyEvent{}, boards...)
	if a.dock.Passive() {
		// One line with nothing to press is the Board's own summary card.
		a.dock.Render(console.ThreadView{})
		a.drawn = console.AttentionID{}
		return nil
	}
	a.w.offerWays(a.ways)
	rows := a.dock.Render(v)
	if card := a.dock.Target(); card != a.drawn {
		a.drawn, a.drawnAt = card, time.Now()
	}
	for i, row := range rows {
		rows[i] = a.w.redactedLabel(row)
	}
	return rows
}

var attentionKeys = map[KeyType]string{
	KeyEnter: "enter", KeyEsc: "esc", KeyBackspace: "backspace", KeyTab: "tab",
	KeyLeft: "left", KeyRight: "right", KeyUp: "up", KeyDown: "down",
	KeyPgUp: "pgup", KeyPgDn: "pgdown", KeyCtrlX: "ctrl+x", KeyPaste: "paste",
}

// handle runs after countKey and the terminal's stop-question cancellation
// check. Reserve legacy modal, editor and global bindings before dispatch.
// A false return leaves the original event with the shell.
func (a *consoleAttention) handle(event KeyEvent, keys, reserved bool) bool {
	w := a.w
	if w == nil {
		return false
	}
	target := a.dock.Target()
	key := attentionKeys[event.Type]
	if event.Type == KeyRune {
		key = string(event.Rune)
	}
	// A different shortcut cannot confirm a pending Stop, even if the
	// parent is still routing its cancellation.
	if w.stopAsk.Load() && !(key == "X" && w.stopAskShift || key == "ctrl+x" && !w.stopAskShift) {
		reserved = true
	}
	legacy := reserved || key == "" || w.consoleQuestionOpen() || w.inboxView.Confirming() || w.boardUI.decisionFocus != ""
	event.Raw = nil
	paste := event.Paste
	event.Paste = ""
	early := a.tooEarly(event)
	a.sync(keys, event)
	return a.dock.Handle(console.AttentionKey{Target: target, Key: key, Paste: paste,
		Burst: event.Burst, Legacy: legacy, Early: early, Deliberate: !early && w.confirmAfter(a.arm, event, a.pause())})
}
