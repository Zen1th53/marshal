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
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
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

// errArchitectureChatClosed fails a page request at once when no Marshal chat
// is open to answer it.
var errArchitectureChatClosed = errors.New("The Marshal chat is not open, so it cannot answer. Open the Marshal chat in your terminal, then press Retry request.")

// architectureRequestNudge wakes an idle Marshal and points it to the exact
// request in the inbox.
const architectureRequestNudge = marshalNotePrefix + "The owner sent a request from the architecture page. Read " + marshalInboxFile + " now."

// forwardArchitectureRequest writes the owner's exact selection and request
// to the Marshal's inbox, wakes an open chat and waits for the answer that
// marshal_architecture_request_answer delivers.
func (w *Workspace) forwardArchitectureRequest(ctx context.Context, req app.ArchitectureRequest) (app.ArchitectureAnswer, error) {
	if w.runtime == nil {
		return app.ArchitectureAnswer{}, errNoRuntime
	}
	pane, native := w.sayPane(), w.nativeChatShown()
	drafted := req.Drafted()
	if drafted && pane == "" && !native {
		// Nobody can answer: say so now, and the page keeps the owner's text.
		return app.ArchitectureAnswer{}, errArchitectureChatClosed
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
	manualTerminal := pane != "" && !native && w.manualChatFree(ctx)
	if drafted {
		// The Board says the request went to the Marshal until it is answered.
		w.RecordActivity(architectureRequestLine(req, ""))
	}
	if pane != "" || native {
		w.sendArchitectureRequestNotice(delivery, req.ID, architectureRequestNotice(req, manualTerminal))
	}
	for attempt := 0; ; attempt++ {
		select {
		case answer := <-waiting.answer:
			if drafted {
				w.RecordActivity(architectureRequestLine(req, answer.Reply))
			}
			return answer, nil
		case <-ctx.Done():
			return app.ArchitectureAnswer{}, errArchitectureRequestUnanswered
		case <-waiting.ended:
			if manualTerminal || attempt == 1 {
				return app.ArchitectureAnswer{}, errArchitectureRequestUnanswered
			}
			reminder := marshalNotePrefix + "Architecture request " + req.ID + " is still waiting for your answer. Read it in " + marshalInboxFile + " and send the reply with marshal_architecture_request_answer using that request ID. A reply in chat alone does not reach the Board."
			w.sendArchitectureRequestNotice(delivery, req.ID, reminder)
		}
	}
}

// architectureRequestNotice is the turn the Marshal chat receives for a page
// request. A Manual chat in a terminal pane shows only what is typed into it,
// so there the owner's words lead and the names of the selected parts and
// connections follow on the same line (issue #559); a drafted page's request
// shows the request line with its selection in every other chat.
func architectureRequestNotice(req app.ArchitectureRequest, manualTerminal bool) string {
	notice := architectureRequestNudge + " Reply to request " + req.ID + " with marshal_architecture_request_answer."
	switch {
	case manualTerminal:
		kind := "Comment"
		if req.Type == "change" {
			kind = "Change request"
		}
		about := strings.Join(req.About, ", ")
		if about == "" {
			about = "the selected part"
		}
		return cleanBoard(req.Text) + " (" + kind + " from the architecture page about: " + cleanBoard(about) + ") " + notice
	case req.Drafted():
		return architectureRequestLine(req, "") + " " + notice
	}
	return notice
}

// architectureRequestLine is the one line the chat and the Board show for a
// page request: its type, the selected parts and connections and the owner's
// words, or, with reply, the Marshal's answer.
func architectureRequestLine(req app.ArchitectureRequest, reply string) string {
	kind := "Comment"
	if req.Type == "change" {
		kind = "Change request"
	}
	about := strings.Join(req.About, ", ")
	if about == "" {
		about = "the selected part"
	}
	if reply != "" {
		return fmt.Sprintf("Architecture page · the Marshal answered the %s about %s: %s", strings.ToLower(kind), about, cleanBoard(reply))
	}
	return fmt.Sprintf("Architecture page · %s about %s sent to the Marshal: %q", kind, about, cleanBoard(req.Text))
}

// architectureExchanged shows a request from a model-drafted architecture
// page, which the Marshal's own model turn answers, in the Marshal chat and
// on the Board, and writes it with its exact selection to the Marshal's inbox
// so the live chat reads what the owner asked and what was answered.
func (w *Workspace) architectureExchanged(x app.ArchitectureExchange) {
	line, inbox := architectureExchangeText(x)
	w.chatNote(chat.Note, line)
	if !w.nativeChatShown() {
		// A Marshal chat in a terminal pane does not show chat notes.
		w.RecordActivity(line)
	}
	w.recordChatEvents(line)
	if w.runtime == nil {
		return
	}
	if view, err := openMarshalInbox(w.runtime.ProjectRoot()); err == nil {
		_ = view.write(inbox)
	}
}

// architectureExchangeText is the chat line and the inbox entry for one
// exchange of architectureExchanged.
func architectureExchangeText(x app.ArchitectureExchange) (line, inbox string) {
	kind := "Comment"
	if x.Type == "change" {
		kind = "Change request"
	}
	about := strings.Join(x.About, ", ")
	switch x.Status {
	case "sent":
		line = fmt.Sprintf("Architecture page · %s about %s sent to the Marshal: %q", kind, about, x.Text)
	case "failed":
		line = fmt.Sprintf("Architecture page · %s about %s failed: %s Your text is kept on the page; press Retry request.", kind, about, x.Error)
	default:
		line = fmt.Sprintf("Architecture page · the Marshal answered the %s about %s: %s", strings.ToLower(kind), about, x.Reply)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n\n## architecture request %s (%s)\n\n", x.RequestID, x.Status)
	switch x.Status {
	case "sent":
		fmt.Fprintf(&b, "%s from the owner on the architecture page about %s. Owner's words: %q\n\n", kind, about, x.Text)
		if len(x.Selection) > 0 {
			fmt.Fprintf(&b, "Exact selection (only these parts are meant):\n```json\n%s\n```\n\n", x.Selection)
		}
		b.WriteString("Your architecture model turn answers it on the page; no reply here is needed.\n")
	case "failed":
		fmt.Fprintf(&b, "The request could not be answered: %s The owner can retry it on the page.\n", x.Error)
	default:
		fmt.Fprintf(&b, "Answered (%s): %s\n", x.Status, x.Reply)
	}
	return line, b.String()
}

func (w *Workspace) sendArchitectureRequestNotice(ctx context.Context, id, text string) {
	turn := chattransport.NewTurn(text)
	turn.Owner = false
	if w.architectureRequests.track(id, turn.ID) {
		w.sayTurn(ctx, turn, ctx)
	}
}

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
	if len(req.About) > 0 {
		fmt.Fprintf(&b, "About: %s\n\n", strings.Join(req.About, ", "))
	}
	fmt.Fprintf(&b, "Owner's words: %q\n\n", req.Text)
	exact := map[string]json.RawMessage{
		"anchor": req.Anchor, "components": req.Components, "connections": req.Connections,
	}
	if !req.Drafted() {
		exact["source_contract"] = req.Source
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
	if req.Drafted() {
		// The page is not built from a project contract: a change comes back
		// as the revised selected objects, merged into the page's revision.
		b.WriteString("Answer with marshal_architecture_request_answer and this request_id: status answered (a reply), needs_clarification (questions)")
		if req.Type != "change" {
			b.WriteString(". A comment never changes the architecture: never answer proposed_change.\n")
			return b.String()
		}
		b.WriteString(", or proposed_change with components and connections holding the complete revised objects of only the selected parts and connections you change (same ids and endpoints, every field kept). ")
		b.WriteString("Changing anything outside the selection is refused on the page; for that say so in the reply and ask the owner to select it too.\n")
		return b.String()
	}
	b.WriteString("Answer with marshal_architecture_request_answer and this request_id: status answered (a reply), needs_clarification (questions), or proposed_change. ")
	b.WriteString("For proposed_change first submit the revised project contract with marshal_project_contract_submit, changing only the selected parts; ")
	b.WriteString("adding or removing parts, changing other parts or moving a dependency is refused on the page, so for those say so in the reply and ask the owner to request it in the chat.\n")
	return b.String()
}
