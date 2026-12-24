package tui

import (
	"context"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// The card "Open the Web page": the owner asked the Marshal for the Web, and one
// click opens it. The host raises it, every terminal of the project shows it, and
// the browser opens from the terminal that was clicked. The Web itself never
// shows it.
const (
	waitsWeb      = "open-web"
	webOpenChoice = "open-web.open"
)

// webOfferText is the Marshal's receipt; webOfferNote is its part for the Marshal
// alone, Activity never shows it.
const (
	webOfferText = "The card “Open the Web page” is on the owner's terminal."
	webOfferNote = " Tell the owner to click its button; “Web” in the terminal's bottom line opens the page too. Do not name a command to type."
)

// openWebKeyNow is openWebBoardKey, set at start: the browser's answer is a
// command's answer, whose handler reads these cards.
var openWebKeyNow func(*Workspace)

func init() { openWebKeyNow = (*Workspace).openWebBoardKey }

// offerWebPage puts the card on the owner's screens.
func (w *Workspace) offerWebPage() {
	s := w.v2CardState()
	s.mu.Lock()
	s.state.web = uuid.NewString()
	s.mu.Unlock()
	w.publishHostBoardSoon()
	w.requestRepaint()
}

// webPageOffer names the open card, "" for none.
func (w *Workspace) webPageOffer() string {
	hosted := ""
	if w.followsHost() {
		hosted = w.attached.now().WebOffer
	}
	s := w.v2CardState()
	s.mu.Lock()
	defer s.mu.Unlock()
	offer := s.state.web
	if hosted != "" {
		offer = hosted
	}
	if offer == s.state.webOpened {
		return ""
	}
	return offer
}

// webPageOpened closes the card, also in the host that raised it.
func (w *Workspace) webPageOpened() {
	offer := w.webPageOffer()
	if offer == "" {
		return
	}
	w.closeWebOffer(offer)
	if w.followsHost() {
		w.startBackground(w.workers.context(), func(ctx context.Context) {
			if _, err := w.askHost(ctx, string(hostCardName), hostCommand{Source: commandSourceBoard, Card: &hostCardPress{Kind: pressWebOpened, Key: offer}}); err != nil {
				w.logTUIError("close the card of the Web page", err)
			}
		})
	}
}

func (w *Workspace) closeWebOffer(offer string) {
	s := w.v2CardState()
	s.mu.Lock()
	s.state.webOpened = offer
	s.mu.Unlock()
	w.requestRepaint()
}

// addWebOffer puts the card first. It holds up no work, so a card that comes
// later and does takes its place.
func (w *Workspace) addWebOffer(q *attentionQueue) {
	offer := w.webPageOffer()
	if offer == "" {
		return
	}
	card := vm.Decision{Kind: waitsWeb, Revision: waitsWeb + ":" + offer, Title: "The Web page of this project",
		Choices: []vm.Choice{{ID: webOpenChoice, Key: "1", Label: "Open the Web page"}}}
	it := console.AttentionItem{Card: card, Offer: true, Urgent: true}
	q.decisions[it.ID()] = v2Decision{kind: waitsWeb, key: card.Revision, card: card}
	q.items = append([]console.AttentionItem{it}, q.items...)
}
