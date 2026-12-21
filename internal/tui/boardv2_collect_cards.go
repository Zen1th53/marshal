package tui

import (
	"time"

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
}

// homeFacts records what the legacy card and inbox fields cannot distinguish.
func homeFacts(in flowIn, item fromYouItem, decision *vm.Decision) vm.HomeFacts {
	h := vm.HomeFacts{Source: item.source, AnswerPending: in.v.ask.answerPending(), OwnerGoalSent: in.ownerGoalSent}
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
	for _, gate := range in.v.gates {
		if gate.kind != decisionPlan || !selectedPlan && (gate.next || gate.sent) {
			continue
		}
		for _, request := range in.v.board.Inbox {
			if coveredByPlanCard(request) {
				h.PlanDuplicates++
			}
		}
		break
	}
	return h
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
