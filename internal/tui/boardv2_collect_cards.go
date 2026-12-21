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
	d, hasDecision := w.v2DecisionFrom(b.Now, in.panel, in.v.board.Inbox, in.v.gates, "", in.architectureBlocks())
	if hasDecision {
		b.Decision = w.boardDecisionCard(d, in.v.gates)
	}
	applyFromYou(in, b)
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
	if d := b.Decision; d != nil && (d.MemoryRequest && b.Home.OptionalMemory > 0 || b.Home.SentGate) {
		// The selected card owes nothing, so what it outranked or tied
		// with still waits. Card, line and keys stay as selected.
		rest := *b
		rest.Decision = nil
		if required := selectFromYou(in, &rest); required.rank != fromYouIdle {
			b.Home.Source = cmp.Or(required.source, vm.AttentionOwner)
			b.Home.TurnAside = b.Home.TurnAside && !required.turn
		}
	}
}

// homeFacts records what the legacy card and inbox fields cannot distinguish.
func homeFacts(in flowIn, item fromYouItem, decision *vm.Decision) vm.HomeFacts {
	h := vm.HomeFacts{Source: item.source, AnswerPending: in.v.ask.answerPending(), OwnerGoalSent: in.ownerGoalSent}
	if h.AnswerPending {
		// The receipt is no owner turn: keep the header state beneath it.
		rest := in
		rest.v.ask = nil
		h.StateAside, _ = flowState(rest)
	}
	for _, ask := range ownerAsks(in) {
		if ask.turn {
			h.TurnAside = !item.turn
		}
	}
	for _, request := range in.v.board.Inbox {
		if in.optionalMemory(request) {
			h.OptionalMemory++
		}
	}
	if in.hasRun && !in.lastRun && runState(in.run, in.v.board) == marshal.AwaitingUser {
		h.AwaitingUser = true
		h.RuntimeLimit = in.v.runtimeOwns
		h.QuotaPause = pauseCause(in.run.Pause) == pauseQuota
	}
	if decision != nil && !decision.AnswerPending {
		// Owner cards are read again during selection. A card that arrived
		// after the inbox snapshot cannot safely be subtracted from it.
		switch decision.Kind {
		case decisionProviderHomes, decisionCrash, decisionTaskApproval:
			h.DecisionOutsideInbox = true
		case decisionAsk:
			h.UnknownOverlap = in.v.ask == nil || h.AnswerPending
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
	// A selected sent gate still covers its approval request, even
	// though the gate itself no longer contributes to the count.
	selectedPlan := decision != nil && decision.Kind == decisionPlan
	if slices.ContainsFunc(in.v.gates, func(g ownerGate) bool {
		return g.kind == decisionPlan && (selectedPlan || !g.next && !g.sent)
	}) {
		if n, known := planCardRequests(in); known && n <= 1 {
			h.PlanDuplicates = n
		} else {
			h.UnknownOverlap = true
		}
	}
	if selectedPlan && decision.UncountedGate && h.PlanDuplicates == 0 && !h.UnknownOverlap {
		// The reply went to the Marshal and no request it resolves is
		// pending: the gate waits for the Marshal until it may be sent
		// again (board_gates.go).
		h.SentGate = true
	}
	return h
}

// planCardRequests counts the pending /marshal approve requests the plan
// card resolves: decidePlanFromYou answers one bound to the card's run and
// its reviewed plan revision. known is false when a request's run or plan
// revision cannot be read. The store revision, repository and pack digest
// of a binding are read only when the owner answers, so they are not
// compared here.
func planCardRequests(in flowIn) (n int, known bool) {
	p := in.panel
	for _, item := range in.v.board.Inbox {
		r := item.Request
		if !coveredByPlanCard(item) {
			continue
		}
		if p == nil {
			return 0, false
		}
		if r.RunID != p.RunID || amendmentAwaitsApproval(p) {
			// Another run's request, or a resume card, which approves
			// without answering a request.
			continue
		}
		var bound app.PlanApprovalSnapshot
		if r.ApprovalBinding == "" || json.Unmarshal([]byte(r.ApprovalBinding), &bound) != nil || bound.PlanID == "" {
			return 0, false
		}
		if bound.PlanID == p.run.PlanID && bound.PlanVersion == p.run.PlanVersion {
			n++
		}
	}
	return n, true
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
