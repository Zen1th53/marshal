package tui

import (
	"cmp"
	"encoding/json"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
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
		b.Decision = w.boardDecisionCard(d, in.v.gates)
	}
	applyFromYou(in, b)
	// These two independent questions have no inbox or approval row.
	// Putting one off hides its card but leaves the question open.
	for _, candidate := range found {
		switch candidate.kind {
		case decisionProviderHomes, decisionCrash:
			if b.Decision == nil || candidate.kind != d.kind || candidate.key != d.key {
				b.Home.OtherDecisions++
			}
		}
	}
}

func applyFromYou(in flowIn, b *vm.Board) {
	item := selectFromYou(in, b)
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
		case decisionProviderHomes, decisionCrash, decisionTaskApproval:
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
	return &card
}

// isPlanApprovalCard identifies the card that directly precedes architecture.
func isPlanApprovalCard(d v2Decision) bool {
	return d.kind == decisionPlan || d.card.Title == reducedPlanTitle
}
