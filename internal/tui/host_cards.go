package tui

import (
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/permission"
)

// The Board that has the work raises the cards; an attached window shows them.
// The host writes every card it raises to its view (client_state.go), and an
// answer goes back to it. The tables below name the exceptions, so a new kind
// of card is carried without a word here.

// cardsWithOwnWay are the kinds that an attached window builds itself, from
// facts that reach it another way. The value says which.
var cardsWithOwnWay = map[string]string{
	decisionArchitecture:  "the contract and its review are in the host's view",
	decisionPlan:          "the run is in the store",
	decisionTaskApproval:  "the run is in the store",
	decisionInbox:         "the requests are in the host's view, tool permissions in the host's own list",
	decisionDelivery:      "the request is in the host's view",
	decisionAsk:           "the question is in the store",
	decisionRequirements:  "the lines are in the project",
	decisionProviderHomes: "asked from the host, and answered there",
	decisionWorkerLimit:   "the run is in the store",
	decisionCodexAccount:  "comes with the host's account reading, and is answered there",
}

// cardsOnlyInHost are the kinds that only the host's own screens may show. The
// value says why.
var cardsOnlyInHost = map[string]string{}

// carriedCard reports whether a card of this kind goes to the attached windows
// in the host's view.
func carriedCard(kind string) bool {
	return cardsWithOwnWay[kind] == "" && cardsOnlyInHost[kind] == ""
}

// followsHost reports whether this window has the cards of a host.
func (w *Workspace) followsHost() bool {
	return w.attachedWindow() && w.attached.now().Host != ""
}

// otherCardsToCarry are the cards to carry besides the owner cards. A waiting
// architecture is left out before its card is built: that would make a link to
// the Web Board that nobody asked for.
func (w *Workspace) otherCardsToCarry() []v2Decision {
	now := time.Now()
	p := w.workFlowPanel(w.GetUIState())
	requests, _ := w.runBoardInbox(p, now)
	gates := slices.DeleteFunc(slices.Clone(w.ownerGates(p)), func(g ownerGate) bool { return g.kind == decisionArchitecture })
	found, _ := w.v2Candidates(nil, now, p, requests, gates, "")
	return found
}

// withHostCards puts the host's cards in the place of the ones this window
// would raise itself. The owner cards are in v2OwnerCards.
func (w *Workspace) withHostCards(found []v2Decision) []v2Decision {
	found = slices.DeleteFunc(found, func(d v2Decision) bool { return carriedCard(d.kind) && !ownerCardKind(d.kind) })
	for _, d := range w.attached.decisions() {
		if !ownerCardKind(d.kind) {
			found = append(found, d)
		}
	}
	return found
}

// asksItself reports whether the request with key waits in this window and not in
// the host: the start of a window can ask before any work begins, and only this
// window can go on with the answer.
func (w *Workspace) asksItself(key string) bool {
	same := func(r permission.Request) bool { return r.Key() == key }
	if slices.ContainsFunc(w.attached.requests(), same) {
		return false
	}
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	return slices.ContainsFunc(w.permissions.inbox, same)
}

// answeredInHost reports whether to send d as a generic card press.
func (w *Workspace) answeredInHost(d v2Decision, allow bool) bool {
	switch {
	case !w.attachedWindow():
		return false
	case d.kind == decisionInbox && d.request.Kind == app.MarshalToolPermissionKind:
		return false // the bound inbox sends the host's permission ID
	case d.kind == decisionInbox && w.asksItself(d.request.Key()):
		return false
	case carriedCard(d.kind) && !w.followsHost():
		return false // this window raised it itself
	case d.deliveryDeferred, !allow && (d.kind == decisionDelivery || d.kind == decisionPlan):
		return false // put off, or brought back, in this window only
	case d.kind == decisionProviderHomes, d.kind == decisionCodexAccount:
		return false // these send their answer to the host themselves
	case d.kind == decisionImportedMemories && allow:
		return false // opens the Memory view of this window
	}
	return true
}
