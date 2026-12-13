package tui

import (
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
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
	if b.Now.IsZero() {
		b.Now = time.Now()
	}
	p := w.workFlowPanel(w.GetUIState())
	inbox, _ := w.runBoardInbox(p, b.Now)
	w.collectV2CardsFrom(b, p, inbox, w.ownerGates(p))
}

func (w *Workspace) collectV2CardsFrom(b *vm.Board, p *MarshalPanel, inbox []boardmodel.InboxItem, gates []ownerGate) {
	now := b.Now
	paused, hasPause := w.v2PauseNow(now)
	if hasPause && paused.cause == pauseSafety {
		b.Paused = &paused.card
		return
	}
	if d, ok := w.v2DecisionFrom(now, p, inbox, gates); ok && !(b.NowLine.ChatAsked && d.kind == decisionArchitecture && d.key != w.preferredDecision()) {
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
		b.Decision = &card
	}
	if hasPause {
		b.Paused = &paused.card
	}
}

// isPlanApprovalCard identifies the card that directly precedes architecture.
func isPlanApprovalCard(d v2Decision) bool {
	return d.kind == decisionPlan || d.card.Title == reducedPlanTitle
}
