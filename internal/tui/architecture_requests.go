package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// architectureRequestBox holds the owner's requests from the architecture
// page that wait for the Marshal chat's answer, by request id.
type architectureRequestBox struct {
	mu      sync.Mutex
	waiting map[string]*waitingArchitectureRequest
}

type waitingArchitectureRequest struct {
	ctx      context.Context
	answer   chan app.ArchitectureAnswer
	ended    chan struct{}
	turnID   string
	attempts int
}

func (b *architectureRequestBox) open(ctx context.Context, id string) *waitingArchitectureRequest {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.waiting == nil {
		b.waiting = make(map[string]*waitingArchitectureRequest)
	}
	req := &waitingArchitectureRequest{ctx: ctx, answer: make(chan app.ArchitectureAnswer, 1), ended: make(chan struct{}, 1)}
	b.waiting[id] = req
	return req
}

func (b *architectureRequestBox) close(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.waiting, id)
}

// deliver hands an answer to the waiting request; it reports false when no
// request with that id is waiting (answered, withdrawn or timed out).
func (b *architectureRequestBox) deliver(id string, answer app.ArchitectureAnswer) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	req := b.waiting[id]
	if req == nil || req.ctx.Err() != nil {
		return false
	}
	delete(b.waiting, id)
	req.answer <- answer
	return true
}

func (b *architectureRequestBox) track(id, turnID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	req := b.waiting[id]
	if req == nil || req.ctx.Err() != nil {
		return false
	}
	req.attempts++
	req.turnID = turnID
	return true
}

func (b *architectureRequestBox) turnEnded(turnID string) {
	if turnID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, req := range b.waiting {
		if req.turnID != turnID {
			continue
		}
		req.turnID = ""
		if req.attempts == 2 {
			delete(b.waiting, id)
		}
		req.ended <- struct{}{}
		return
	}
}

var errArchitectureRequestUnanswered = architecturereview.ErrNotAnswered

// architectureRequestNudge wakes an idle Marshal; the request itself is only
// in the inbox.
const architectureRequestNudge = marshalNotePrefix + "The owner sent a request from the architecture page. Read " + marshalInboxFile + " now."

// forwardArchitectureRequest writes the owner's exact selection and request
// to the Marshal's inbox, wakes an open chat and waits for the answer that
// marshal_architecture_request_answer delivers.
func (w *Workspace) forwardArchitectureRequest(ctx context.Context, req app.ArchitectureRequest) (app.ArchitectureAnswer, error) {
	if w.runtime == nil {
		return app.ArchitectureAnswer{}, errNoRuntime
	}
	waiting := w.architectureRequests.open(ctx, req.ID)
	defer w.architectureRequests.close(req.ID)
	delivery, cancel := context.WithCancel(ctx)
	defer cancel()
	view, err := openMarshalInbox(w.runtime.ProjectRoot())
	if err == nil {
		err = view.write(architectureRequestMessage(req))
	}
	if err != nil {
		return app.ArchitectureAnswer{}, fmt.Errorf("the request could not reach the Marshal: %w", err)
	}
	unanswered := errArchitectureRequestUnanswered
	if w.sayPane() != "" && w.manualChatFree(ctx) && !w.nativeChatShown() {
		w.RecordActivity(manualNotTypedNote("Your request from the architecture page"))
		unanswered = errArchitectureRequestWaitsInManual
	} else if w.sayPane() != "" || w.nativeChatShown() {
		w.sendArchitectureRequestNotice(delivery, req.ID, architectureRequestNudge+" Reply to request "+req.ID+" with marshal_architecture_request_answer.")
	}
	for attempt := 0; ; attempt++ {
		select {
		case answer := <-waiting.answer:
			return answer, nil
		case <-ctx.Done():
			return app.ArchitectureAnswer{}, unanswered
		case <-waiting.ended:
			if attempt == 1 {
				return app.ArchitectureAnswer{}, errArchitectureRequestUnanswered
			}
			reminder := marshalNotePrefix + "Architecture request " + req.ID + " is still waiting for your answer. Read it in " + marshalInboxFile + " and send the reply with marshal_architecture_request_answer using that request ID. A reply in chat alone does not reach the Board."
			w.sendArchitectureRequestNotice(delivery, req.ID, reminder)
		}
	}
}

func (w *Workspace) sendArchitectureRequestNotice(ctx context.Context, id, text string) {
	turn := chattransport.NewTurn(text)
	turn.Owner = false
	if w.architectureRequests.track(id, turn.ID) {
		w.sayTurn(ctx, turn, ctx)
	}
}

// errArchitectureRequestWaitsInManual fails a page request that was left in
// the inbox because nothing is typed into the owner's Manual chat.
var errArchitectureRequestWaitsInManual = errors.New("The Marshal has not seen this request yet: in Manual, Marshal types nothing into your chat. Send the request again and, while the page waits, tell the Marshal in its chat to read its inbox.")

// architectureRequestMessage is the inbox entry for one page request. The
// selection is quoted exactly, as JSON, so the Marshal never has to guess
// which part the owner meant.
func architectureRequestMessage(req app.ArchitectureRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n\n## architecture request %s\n\n", req.ID)
	kind := "Comment (answer it; change nothing)"
	if req.Type == "change" {
		kind = "Change request"
	}
	derived := len(req.Derived) > 0
	if derived {
		kind = "Question about code (" + req.Type + "; derived from code, not reviewed: answer it, change nothing)"
	}
	fmt.Fprintf(&b, "%s from the owner on the architecture page, revision %s.\n\n", kind, req.Revision)
	fmt.Fprintf(&b, "Owner's words: %q\n\n", req.Text)
	exact := map[string]json.RawMessage{
		"source_contract": req.Source, "anchor": req.Anchor,
		"components": req.Components, "connections": req.Connections,
	}
	if derived {
		exact["derived"] = req.Derived
	}
	selection, _ := json.Marshal(exact)
	fmt.Fprintf(&b, "Exact selection (only these parts are meant):\n```json\n%s\n```\n\n", selection)
	if derived {
		b.WriteString("The derived field names the exact code elements (kind, repository path, declaration name) inside the selected part. They are not part of the reviewed contract. ")
		b.WriteString("Answer with marshal_architecture_request_answer and this request_id: status answered (a reply) or needs_clarification (questions). Never answer proposed_change and submit no project contract revision for it; if a change is needed, say in the reply what you would change and ask the owner to request it in the chat.\n")
		return b.String()
	}
	b.WriteString("Answer with marshal_architecture_request_answer and this request_id: status answered (a reply), needs_clarification (questions), or proposed_change. ")
	b.WriteString("For proposed_change first submit the revised project contract with marshal_project_contract_submit, changing only the selected parts; ")
	b.WriteString("adding or removing parts, changing other parts or moving a dependency is refused on the page, so for those say so in the reply and ask the owner to request it in the chat.\n")
	return b.String()
}
