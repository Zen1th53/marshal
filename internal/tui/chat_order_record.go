package tui

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// An order that the owner gives in words and that Marshal carries out itself
// never reaches the agent. It is recorded in the conversation all the same, with
// Marshal's answer, so that nothing the owner said there is missing. It is one
// entry, written when the answer is known; Activity shows the work meanwhile.

// webCommandSubmitted is a first word on the page, not the answer to an order.
const webCommandSubmitted = "Command submitted. Its answer appears on the Board and in Activity."

const (
	// heldOrdersLimit is how many orders wait for a conversation to be open.
	heldOrdersLimit   = 20
	orderAnswerLimit  = 16 << 10
	orderRecordingFor = 30 * time.Second
)

type saidOrderKey struct{}

// saidOrder is one order on its way to its answer. Commands that follow from it
// have it in their context. A nil one takes nothing.
type saidOrder struct {
	w      *Workspace
	source string
	text   string
	said   time.Time
	once   sync.Once
}

// heldOrders are answered orders that no open conversation could take yet.
type heldOrders struct {
	mu    sync.Mutex
	notes []control.NoteOrder
}

// webOrders has the orders whose answer comes with a request of the Web Board.
var webOrders sync.Map

func (w *Workspace) saidOrder(ctx context.Context, text string) (context.Context, *saidOrder) {
	o := &saidOrder{w: w, source: commandSourceOf(ctx), text: strings.TrimSpace(text), said: time.Now()}
	return context.WithValue(ctx, saidOrderKey{}, o), o
}

// settle takes what the sentence itself came to. A text that was no order goes
// to the agent and stands in the conversation by itself. An order without a last
// word yet is answered by its command.
func (o *saidOrder) settle(reply string, err error, handled bool) {
	switch {
	case !handled:
		o.once.Do(func() {})
	case err != nil:
		o.answer(err.Error(), true)
	case reply != "" && reply != chatOrderStarted && reply != webCommandSubmitted:
		o.answer(reply, false)
	}
}

// settleWeb is settle for the message box of the page. A step that got a request
// of its own is answered with that request.
func (o *saidOrder) settleWeb(res webboard.Result, request string, handled bool) {
	switch {
	case handled && res.Status == "refused":
		o.answer(res.Text, true)
	case request == "":
		o.settle(res.Text, nil, handled)
	}
}

// answersFor ties the order to a request of the Web Board.
func (o *saidOrder) answersFor(request string) { webOrders.Store(request, o) }

func answerWebOrder(request, answer string, failed bool) {
	if o, ok := webOrders.LoadAndDelete(request); ok {
		o.(*saidOrder).answer(answer, failed)
	}
}

func orderOf(ctx context.Context) *saidOrder {
	o, _ := ctx.Value(saidOrderKey{}).(*saidOrder)
	return o
}

// answerOrder records what the command of an order came to, if ctx is of one.
func answerOrder(ctx context.Context, command, resp string, err error) {
	o := orderOf(ctx)
	if o == nil {
		return
	}
	resp = StripANSI(resp)
	if err != nil {
		resp = strings.TrimSpace(resp + "\n" + plainCommandError(command, err))
	} else if strings.TrimSpace(resp) == "" {
		o.w.mu.RLock()
		resp = o.w.emptyCommandAnswer(command)
		o.w.mu.RUnlock()
	}
	o.answer(resp, err != nil)
}

// answer records the order. Only the first answer counts.
func (o *saidOrder) answer(text string, failed bool) {
	if o == nil || o.text == "" {
		return
	}
	o.once.Do(func() {
		text = ownerWords(textForSource(o.source, hideMarshalProtocol(redaction.RedactBoardLinks(text))))
		if len(text) > orderAnswerLimit {
			text = strings.ToValidUTF8(text[:orderAnswerLimit], "") + "\n…"
		}
		note := control.NoteOrder{Said: o.said, Text: o.text, Answer: strings.ToValidUTF8(text, ""), Failed: failed}
		w := o.w
		w.startBackground(w.workers.context(), func(ctx context.Context) {
			ctx, cancel := context.WithTimeout(ctx, orderRecordingFor)
			defer cancel()
			if !w.recordOrder(ctx, w.shownConversation(), note) {
				w.heldOrders.add(note)
			}
		})
	})
}

// shownConversation is the conversation that the owner sees: that of the open
// chat, or else the one that was used last.
func (w *Workspace) shownConversation() string {
	w.chat.mu.Lock()
	tr := w.chat.tr
	w.chat.mu.Unlock()
	if tr != nil {
		return hostedConversation(tr)
	}
	return w.newestHostedConversation()
}

func (w *Workspace) recordOrder(ctx context.Context, conversation string, note control.NoteOrder) bool {
	if conversation == "" {
		return false
	}
	_, err := w.sessionOperation(ctx, conversation, note)
	return err == nil
}

func (h *heldOrders) add(notes ...control.NoteOrder) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.notes = append(h.notes, notes...)
	h.notes = h.notes[max(0, len(h.notes)-heldOrdersLimit):]
}

// recordHeldOrders records what waited for a conversation, once one is open.
func (w *Workspace) recordHeldOrders(ctx context.Context, conversation string) {
	h := &w.heldOrders
	h.mu.Lock()
	notes := h.notes
	h.notes = nil
	h.mu.Unlock()
	for i, note := range notes {
		if !w.recordOrder(ctx, conversation, note) {
			h.add(notes[i:]...)
			return
		}
	}
}
