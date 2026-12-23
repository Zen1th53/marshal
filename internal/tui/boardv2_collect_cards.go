package tui

import (
	"cmp"
	"encoding/json"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
)

// collectV2Cards fills the decision card and the paused card of the Board v2 view model. A field left at its zero
// value renders as "not known yet".
//
// Decision is set while the owner must act before the run can move
// (boardv2_cards_decision.go); Paused while a stop waits for one choice
// (boardv2_cards_paused.go). Both read cached state only: what needs a
// store or Git read is read once in the background (boardv2_cards_state.go).
// Their keys are handleV2CardKey (boardv2_cards_keys.go).
func (w *Workspace) collectV2Cards(b *vm.Board) {
	in := w.flowInputs()
	if b.Now.IsZero() {
		b.Now = time.Now()
	}
	w.collectV2CardsFrom(b, in)
}

func (w *Workspace) collectV2CardsFrom(b *vm.Board, in flowIn) {
	if paused, ok := w.v2PauseFrom(b.Now, in.panel, in.v); ok {
		b.Paused = &paused.card
	}
	// Reconcile the same owner cards used for selection, even when a
	// different request wins or the saved answer has been dismissed.
	owners := w.v2OwnerCards()
	if ask := in.v.ask; ask != nil && ask.ID != "" && !ask.answerPending() {
		in.lateAnswer = slices.ContainsFunc(owners, func(d v2Decision) bool {
			return d.kind == decisionAsk && d.card.AnswerPending && d.key == ask.decisionKey()
		})
	}
	found, _ := w.v2Candidates(owners, b.Now, in.panel, in.v.board.Inbox, in.v.gates, "")
	d, hasDecision := w.selectV2Decision(found, in.panel, "", in.architectureBlocks())
	if hasDecision {
		b.Decision = w.boardDecisionCardFrom(d, in.v.gates, in.panel, b.Now)
	}
	applyFromYou(in, b)
	// These independent questions have no inbox or approval row.
	// Putting one off hides its card but leaves the question open.
	for _, candidate := range found {
		switch candidate.kind {
		case decisionProviderHomes, decisionCrash, decisionOldWorkers, decisionWorkerLimit, decisionCodexAccount, decisionImportedMemories, decisionLimitLow, decisionFinished:
			if b.Decision == nil || candidate.kind != d.kind || candidate.key != d.key {
				b.Home.OtherDecisions++
			}
		}
	}
	w.launch.mu.Lock()
	b.Home.ChangedCoreCopy = w.launch.coreCopy
	w.launch.mu.Unlock()
}

func applyFromYou(in flowIn, b *vm.Board) {
	item := selectFromYou(in, b)
	b.OwnerTurn = ownerTurnIdentity(in, item, b.Inbox)
	b.NowLine.FromYou, b.NowLine.FromYouOK = item.line, item.ok
	b.NowLine.ChatAsked = item.line == vm.ChatAskedLine
	b.NowLine.FromYouArchitecture = item.rank == fromYouArchitecture || item.rank == fromYouArchitectureBlock
	if !item.card {
		b.Decision = nil
	} else if b.Decision.Resume {
		b.Paused = nil
	}
	b.Home = homeFacts(in, item, b.Decision)
	b.Home.OwnerPause = b.Paused != nil
	d := b.Decision
	offer := d != nil && d.MemoryRequest && b.Home.OptionalMemory > 0
	// A saved answer and optional offers can together hide a pre-run
	// milestone. Remove only the matched receipt and optional rows from
	// this copy before ownerAsks checks whether anything else waits.
	milestone := !in.hasRun && in.milestone != nil && in.milestone.OwnerTurn &&
		(b.Home.OptionalMemory > 0 || b.Home.AnswerPending)
	if offer || b.Home.SentGate || milestone && (d == nil || d.AnswerPending) {
		if b.Home.AnswerPending {
			in.v.ask = nil
		}
		if b.Home.OptionalMemory == len(in.v.board.Inbox) {
			in.v.board.Inbox = nil
		}
		// Keep the original card, line and keys for legacy selection.
		rest := *b
		rest.Decision = nil
		if b.Home.DeferredArchitecture {
			in.archPending, in.archReviewFailed = false, ""
		}
		if required := selectFromYou(in, &rest); required.rank != fromYouIdle {
			b.Home.Source = cmp.Or(required.source, vm.AttentionOwner)
			b.OwnerTurn = ownerTurnIdentity(in, required, b.Inbox)
			b.Home.TurnAside = b.Home.TurnAside && !required.turn
			b.Home.BlockedChatAside = b.Home.BlockedChatAside && !required.blockedChat
		}
	}
}

// homeFacts records what the legacy card and inbox fields cannot distinguish.
func homeFacts(in flowIn, item fromYouItem, decision *vm.Decision) vm.HomeFacts {
	h := vm.HomeFacts{
		Source: item.source, OwnerGoalSent: in.ownerGoalSent,
		AnswerPending: in.v.ask.answerPending() || in.lateAnswer, AnswerInLines: in.lateAnswer,
		Undelivered: runUndelivered(in), DeliveryChecked: autoDeliveryChecked(in),
	}
	h.DeferredArchitecture = slices.ContainsFunc(in.v.gates, func(g ownerGate) bool {
		return g.kind == decisionArchitecture && g.next
	})
	if h.AnswerPending || h.DeferredArchitecture {
		rest := in
		if h.AnswerPending {
			rest.v.ask = nil
		}
		if h.DeferredArchitecture {
			rest.archPending = false
		}
		h.StateAside, _ = flowState(rest)
	}
	h.BlockedChatAside = in.chatBlocked > 0 && !item.blockedChat
	for _, ask := range ownerAsks(in) {
		if ask.turn {
			h.TurnAside = !item.turn
		}
	}
	// A recovery build is outside the inbox, while a recovery merge
	// already contributes one row. Each settles the selected task pause.
	if turn := in.manualTurn; item.rank == fromYouPause && !item.card && turn != nil && turn.afterPause &&
		in.panel != nil && turn.runID == in.panel.RunID && in.run.Pause != nil && turn.task == in.run.Pause.TaskID {
		h.TurnAside = false
		h.MergeResolvesPause = turn.step == "merge"
		// manualInboxAsks adds a separate advisory unless the turn
		// already carries it. A skipped test reported by a successful
		// command has no separate row in manualCheckFailedTasks.
		if h.MergeResolvesPause && turn.checkFailed == "" {
			h.MergeCheckAdvisory = slices.ContainsFunc(manualCheckFailedTasks(in.run), func(task marshal.Task) bool {
				state, _ := task.CheckStatus()
				return task.PlanTaskID == turn.task && state == marshal.OwnerCheckNotRun
			})
		}
	}
	for _, request := range in.v.board.Inbox {
		if in.optionalMemory(request) {
			h.OptionalMemory++
		}
	}
	h.AmendmentResume = in.hasRun && !in.lastRun && amendedPlanAwaitsResume(in.panel)
	if in.hasRun && !in.lastRun && runState(in.run, in.v.board) == marshal.AwaitingUser {
		h.AwaitingUser = true
		h.RuntimeLimit = in.v.runtimeOwns
		pause := in.run.Pause
		h.QuotaPause = pauseCause(pause) == pauseQuota || pause != nil && pause.Code == marshal.CodeSafetyProviderLimit
	}
	if decision != nil && !decision.AnswerPending {
		// Owner cards are read again during selection. A card that arrived
		// after the inbox snapshot cannot safely be subtracted from it.
		switch decision.Kind {
		case decisionProviderHomes, decisionCrash, decisionOldWorkers, decisionWorkerLimit, decisionCodexAccount, decisionImportedMemories, decisionLimitLow, decisionFinished, decisionTaskApproval:
			h.DecisionOutsideInbox = true
		case decisionAsk:
			h.UnknownOverlap = in.v.ask == nil || h.AnswerPending || decision.Revision != in.v.ask.decisionKey()
		case decisionGuard:
			h.UnknownOverlap = in.v.guard == nil
		case decisionNext:
			h.UnknownOverlap = in.v.next == nil
		case decisionRequirements:
			h.UnknownOverlap = in.v.req == nil
		case decisionChange:
			h.UnknownOverlap = in.v.change == nil
		case decisionPlan:
			h.DecisionOutsideInbox = decision.UncountedGate
		case decisionInbox, decisionDelivery, decisionArchitecture:
			// Selected from the captured requests and gates.
		default:
			h.UnknownOverlap = true
		}
	}
	selectedPlan := decision != nil && decision.Kind == decisionPlan
	if slices.ContainsFunc(in.v.gates, func(g ownerGate) bool {
		return g.kind == decisionPlan && (selectedPlan || !g.next && !g.sent)
	}) {
		h.UnknownOverlap = h.UnknownOverlap || planCardMayOverlap(in)
	}
	if selectedPlan && decision.UncountedGate && !h.UnknownOverlap {
		// The reply went to the Marshal and no request it resolves is
		// pending: the gate waits for the Marshal until it may be sent
		// again (board_gates.go).
		h.SentGate = true
	}
	// Keep can settle both cards, while Undo leaves the alert open.
	if ask := in.v.ask; ask != nil && !h.AnswerPending && ask.guard != nil && ask.guard == in.v.guard {
		h.UnknownOverlap = true
	}
	if decision != nil && decision.AnswerPending && !h.AnswerPending {
		// No matching receipt for the question in the captured count.
		h.UnknownOverlap = true
	}
	return h
}

// planCardMayOverlap rules out unrelated requests. Even a matching plan
// revision cannot prove membership: decidePlanFromYou compares the full
// approval snapshot, which is only read when the owner answers.
func planCardMayOverlap(in flowIn) bool {
	p := in.panel
	for _, item := range in.v.board.Inbox {
		r := item.Request
		if !coveredByPlanCard(item) {
			continue
		}
		if p == nil {
			return true
		}
		if r.RunID != p.RunID || amendmentAwaitsApproval(p) {
			// Another run's request, or a resume card, which approves
			// without answering a request.
			continue
		}
		var bound app.PlanApprovalSnapshot
		if r.ApprovalBinding == "" || json.Unmarshal([]byte(r.ApprovalBinding), &bound) != nil || bound.PlanID == "" {
			return true
		}
		if bound.PlanID == p.run.PlanID && bound.PlanVersion == p.run.PlanVersion {
			return true
		}
	}
	return false
}

func (w *Workspace) boardDecisionCard(d v2Decision, gates []ownerGate) *vm.Decision {
	return w.boardDecisionCardFrom(d, gates, w.marshalPanel(), time.Now())
}

func (w *Workspace) boardDecisionCardFrom(d v2Decision, gates []ownerGate, p *MarshalPanel, now time.Time) *vm.Decision {
	card := d.card
	if isPlanApprovalCard(d) {
		for _, gate := range gates {
			if gate.next {
				card.Lines = append(card.Lines, vm.CardLine{Text: "Next · " + gate.title, Tone: vm.ToneMuted})
				break
			}
		}
	}
	card.Revision, card.Choices = w.decisionRevision(d), decisionChoices(d)
	card.Identity = w.decisionIdentity(d, p, now)
	return &card
}

// isPlanApprovalCard identifies the card that directly precedes architecture.
func isPlanApprovalCard(d v2Decision) bool {
	return d.kind == decisionPlan || d.card.Title == reducedPlanTitle
}

// ownerTurnIdentity follows selectFromYou. A merge is the leading Manual
// inbox row (manualInboxAsks), while review is a standalone owner turn.
func ownerTurnIdentity(in flowIn, item fromYouItem, inbox vm.Inbox) *vm.DecisionIdentity {
	t := in.manualTurn
	if t == nil || !in.hasRun || in.panel == nil || t.runID == "" || t.runID != in.panel.RunID || t.broken != "" || t.afterPause || in.lastRun {
		return nil
	}
	switch t.step {
	case "review":
		if !item.turn || item.source != vm.AttentionOwner {
			return nil
		}
	case "merge":
		// Console presents the first inbox row. A dismissed request can
		// still precede the merge there, with its own inspection reference.
		if item.source != vm.AttentionInbox || len(inbox.Refs) == 0 || inbox.Refs[0] != "" || len(inbox.Lines) == 0 {
			return nil
		}
	default:
		return nil
	}
	task := decisionTask(in.run, t.task)
	if task == nil || task.ResultCommit == "" {
		return nil
	}
	// A checked merge can refer to the previous hand-in after a return.
	attempt := app.MarshalReviewAttempt(*task)
	checked := in.v.manualMerges[t.task].Attempt
	if task.State != marshal.HandedIn && task.State != marshal.Accepted {
		attempt--
		if checked == 0 || attempt <= task.EvidenceAttemptBase {
			return nil
		}
	}
	if t.step == "review" && task.State != marshal.HandedIn || checked != 0 && checked != attempt {
		return nil
	}
	return taskIdentity(t.runID, *task, "", app.TaskCommandDigest(*task))
}

func decisionTask(run marshal.Run, id string) *marshal.Task {
	if run.State == "" || run.State == marshal.Closed || !plan.SafeTaskID(id) {
		return nil
	}
	var found *marshal.Task
	for i := range run.Tasks {
		t := &run.Tasks[i]
		if t.PlanTaskID == id {
			if found != nil || t.OwnerDropped || t.State == marshal.Cancelled || t.State == marshal.Merged {
				return nil
			}
			found = t
		}
	}
	return found
}

// Use the same attempt identity as the existing task capabilities. The
// capability token and the approval decision digest stay separate.
func taskIdentity(run string, task marshal.Task, revision, digest string) *vm.DecisionIdentity {
	if task.State == "" {
		return nil
	}
	return &vm.DecisionIdentity{
		Revision: revision, RunID: run, TaskID: task.PlanTaskID,
		AttemptID: digest,
		ResultID:  task.ResultCommit,
	}
}
