package webboard

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// conversationPath takes what the owner does with the messages of the
// conversation on the page that are not settled, and gives earlier parts of it.
const conversationPath = "/api/conversation"

const (
	conversationBody = 4 << 20 // a message of 512 KiB, escaped
	conversationWait = 15 * time.Second
)

// ConversationControl reaches the host with the owner's authority. The page
// must name the conversation it shows. Only the project list can name a
// different conversation to label or resume.
type ConversationControl struct {
	// Resume checks the current binding before opening a listed conversation. One
	// of another provider makes that provider the Marshal first. The same request
	// has one effect; Resuming reports that it was made from shown, so the page
	// can ask for its answer when the Board shows the opened conversation.
	Resume   func(ctx context.Context, shown, target, provider, request string) (control.SessionReply, error)
	Resuming func(shown, request string) bool
	// Messages are the owner's messages of a conversation, the newest first, and
	// Back goes on from before one of them, in a new conversation.
	Messages func(ctx context.Context, conversation string) ([]PastMessage, error)
	Back     func(ctx context.Context, shown string, before control.Ref, request string) (control.SessionReply, error)
	// Do carries out one operation. The same request ID has one effect.
	Do func(ctx context.Context, conversation, request string, op control.SessionOperation) (control.SessionReply, error)
	// Earlier reads the turns that end right before a record.
	Earlier func(ctx context.Context, conversation string, before uint64) (EarlierPart, error)
	// Output reads the end of what the call of one record printed, or with
	// record 0 what the newest turn has changed in the files.
	Output func(ctx context.Context, conversation string, record uint64) (control.CallOutput, error)
}

// PastMessage is a message that the owner can go back to before.
type PastMessage struct {
	Turn control.Ref
	Text string
	At   time.Time
}

// EarlierPart is an earlier part of a conversation. More says that there are
// turns before it. Cut says that there were, and that they are not kept.
type EarlierPart struct {
	ThreadSource
	More, Cut bool
}

// ConfigureConversation enables the owner's actions on waiting messages and the
// earlier parts of a conversation.
func (s *Server) ConfigureConversation(c ConversationControl) { s.conversation.Store(&c) }

type conversationRequest struct {
	Target       control.Ref   `json:"target"`
	Next         control.Ref   `json:"next"`
	NextRevision uint64        `json:"nextRevision"`
	Conversation string        `json:"conversation"`
	Action       string        `json:"action"`
	Request      string        `json:"request"`
	Message      control.Ref   `json:"message"`
	Revision     uint64        `json:"revision"`
	Text         string        `json:"text"`
	NewID        control.Ref   `json:"newId"`
	Held         []control.Ref `json:"held"`
	Turn         string        `json:"turn"` // the oldest turn on the page
}

// ConversationReply answers POST /api/conversation. Status is done, pending
// (ask again with the same request) or refused.
type ConversationReply struct {
	Sessions []conversationEntry `json:"sessions,omitempty"`
	Past     []pastEntry         `json:"past,omitempty"`
	Notes    []string            `json:"notes,omitempty"`
	Status   string              `json:"status"`
	Text     string              `json:"text"`
	// Message and Revision are for the editor.
	Message  string `json:"message,omitempty"`
	Revision uint64 `json:"revision,omitempty"`
	// Turns, More and Cut are an earlier part.
	Turns []ThreadTurn `json:"turns,omitempty"`
	More  bool         `json:"more,omitempty"`
	Cut   bool         `json:"cut,omitempty"`
}

const conversationMasked = "This message has parts that are hidden here, and saving it would lose them. Edit it in the terminal that runs Marshal's host, or remove it and write it again."

func (s *Server) serveConversation(w http.ResponseWriter, q *http.Request) {
	const own = "The conversation is changed only from the Board's own page."
	if site := q.Header.Get("Sec-Fetch-Site"); !s.originAllowed(q.Header.Get("Origin")) || site != "" && site != "same-origin" {
		refuse(w, http.StatusForbidden, own)
		return
	}
	if mt, _, err := mime.ParseMediaType(q.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		refuse(w, http.StatusUnsupportedMediaType, "Send the request as application/json.")
		return
	}
	var req conversationRequest
	if !decodeStrict(w, q, conversationBody, &req) {
		return
	}
	host := s.conversation.Load()
	if host == nil {
		refuse(w, http.StatusServiceUnavailable, "This Board has no conversation of a Marshal host.")
		return
	}
	src, ok := s.conversationShown()
	shown := ok && req.Conversation != "" && src.Conversation == req.Conversation
	if !shown && (req.Action != "resume" || host.Resuming == nil || !host.Resuming(req.Conversation, req.Request)) {
		refuse(w, http.StatusConflict, "The Board shows another conversation now.")
		return
	}
	if s.sink == nil && req.Action != "earlier" {
		refuse(w, http.StatusForbidden, "This Board is read-only.")
		return
	}
	type outcome struct {
		reply ConversationReply
		err   error
	}
	// The host may wait for the provider. The page then asks again.
	done := make(chan outcome, 1)
	ctx, cancel := context.WithTimeout(q.Context(), conversationWait)
	defer cancel()
	go func() {
		reply, err := s.conversationAction(ctx, host, src, req)
		done <- outcome{reply, err}
	}()
	var out outcome
	select {
	case out = <-done:
	case <-ctx.Done():
		out.reply = ConversationReply{Status: "pending", Text: "Not finished yet."}
	}
	if !s.allowRead(w, q) {
		return
	}
	if out.err != nil && !ConversationRefused(out.err) {
		// The answer was lost, not the action. The page asks again under the
		// same request, so that a second press is not a second action.
		out = outcome{reply: ConversationReply{Status: "pending", Text: "Not finished yet."}}
	}
	if out.err != nil {
		status := http.StatusServiceUnavailable
		switch {
		case errors.Is(out.err, model.ErrInvalid):
			status = http.StatusBadRequest
		case errors.Is(out.err, model.ErrPolicyDenied):
			status = http.StatusForbidden
		case errors.Is(out.err, model.ErrConflict), errors.Is(out.err, model.ErrNotFound):
			status = http.StatusConflict
		}
		refuse(w, status, conversationMask(src, ConversationRefusal(out.err)))
		return
	}
	writeJSON(w, http.StatusOK, out.reply)
}

// conversationShown is the conversation of the page's newest frame.
func (s *Server) conversationShown() (src ThreadSource, ok bool) {
	s.thread.mu.Lock()
	defer s.thread.mu.Unlock()
	if s.thread.read == nil {
		return ThreadSource{}, false
	}
	defer func() {
		if recover() != nil {
			src, ok = ThreadSource{}, false
		}
	}()
	return s.thread.read()
}

func (s *Server) conversationAction(ctx context.Context, host *ConversationControl, src ThreadSource, req conversationRequest) (ConversationReply, error) {
	var op control.SessionOperation
	done := ConversationReply{Status: "done"}
	switch req.Action {
	case "sessions", "pin", "unpin", "rename", "resume", "messages", "back":
		return sessionAction(ctx, host, src, req)
	case "move":
		op, done.Text = control.MoveQueued{First: req.Message, FirstRevision: req.Revision, Second: req.Next, SecondRevision: req.NextRevision}, "Moved."
	case "earlier":
		return s.earlierPart(ctx, host, src, req.Turn)
	case "text":
		text, revision, err := exactWaiting(ctx, host, src, req.Message)
		done.Message, done.Revision = text, revision
		return done, err
	case "edit":
		// The page masks more than the host does, so this is checked here too.
		if _, _, err := exactWaiting(ctx, host, src, req.Message); err != nil {
			return ConversationReply{}, err
		}
		op, done.Text = control.EditQueued{Message: req.Message, Revision: req.Revision, Text: req.Text}, "Saved."
	case "remove":
		op, done.Text = control.RemoveQueued{Message: req.Message, Revision: req.Revision}, "Removed."
	case "send-now":
		op, done.Text = control.SendQueuedNow{Message: req.Message, Revision: req.Revision}, "Sent."
	case "continue":
		op, done.Text = control.ContinueQueue{Held: req.Held}, "The held messages wait for their turn again."
	case "arrived":
		op, done.Text = control.MessageArrived{Message: req.Message}, "Noted: it arrived."
	case "send-again":
		op, done.Text = control.SendMessageAgain{Message: req.Message, NewID: req.NewID}, "It goes out again, first in the queue."
	default:
		return ConversationReply{}, model.ErrInvalid
	}
	reply, err := host.Do(ctx, src.Conversation, req.Request, op)
	if err != nil {
		return ConversationReply{}, err
	}
	if reply.State == control.Accepted {
		return ConversationReply{Status: "pending", Text: "Not finished yet."}, nil
	}
	if req.Action == "send-now" && reply.Message != nil {
		done.Text = SentNowText(reply.Message.State)
	}
	return done, nil
}

// SentNowText says what became of a message that was to be sent at once.
func SentNowText(state string) string {
	switch state {
	case "uncertain":
		return "It is not known whether the message arrived."
	case "refused":
		return "The provider refused the message."
	case "intent":
		return "The provider could not take it now. It still waits."
	}
	return "Sent."
}

var refusalKinds = []error{model.ErrInvalid, model.ErrNotFound, model.ErrConflict, model.ErrPolicyDenied, model.ErrApprovalRequired, model.ErrUnavailable}

// ConversationRefused reports that the host said no. After any other error it is
// not known whether the action was done.
func ConversationRefused(err error) bool {
	return slices.ContainsFunc(refusalKinds, func(kind error) bool { return errors.Is(err, kind) })
}

// ConversationRefusal is the reason of a host's refusal as the owner reads it.
func ConversationRefusal(err error) string {
	text := err.Error()
	for _, kind := range refusalKinds {
		if errors.Is(err, kind) {
			text = strings.TrimPrefix(strings.TrimPrefix(text, kind.Error()), ": ")
			if text == "" {
				return "Marshal's host refused this: " + kind.Error() + "."
			}
			break
		}
	}
	text = strings.ToUpper(text[:1]) + text[1:]
	if !strings.HasSuffix(text, ".") {
		text += "."
	}
	return text
}

// conversationMask is what the frame does to the text of a waiting message.
func conversationMask(src ThreadSource, text string) string {
	return redaction.Private(redaction.RedactContent(redaction.StripDiagnosticControls(text), src.Secrets))
}

// exactWaiting is a waiting message for the editor. Only a text that is shown
// word for word can be edited: what is hidden would be lost on saving.
func exactWaiting(ctx context.Context, host *ConversationControl, src ThreadSource, message control.Ref) (string, uint64, error) {
	reply, err := host.Do(ctx, src.Conversation, "", control.ListQueue{})
	if err != nil {
		return "", 0, err
	}
	if reply.Queue != nil {
		for _, m := range reply.Queue.Messages {
			if m.ID != message {
				continue
			}
			if m.Masked || conversationMask(src, string(m.Text)) != string(m.Text) {
				return "", 0, &conversationRefusal{model.ErrPolicyDenied, conversationMasked}
			}
			return string(m.Text), m.Revision, nil
		}
	}
	return "", 0, &conversationRefusal{model.ErrConflict, "This message does not wait any more."}
}

type conversationRefusal struct {
	kind error
	text string
}

func (e *conversationRefusal) Error() string { return e.text }
func (e *conversationRefusal) Unwrap() error { return e.kind }

// earlierPart is what comes right before the oldest turn on the page. The page
// names it by its key, because it can show fewer turns than the log holds.
func (s *Server) earlierPart(ctx context.Context, host *ConversationControl, src ThreadSource, turn string) (ConversationReply, error) {
	gone := &conversationRefusal{model.ErrConflict, "The conversation moved on. Try again."}
	before := s.turnNumber(src.Session, turn, src.First+uint64(len(src.Records)))
	if before == 0 {
		return ConversationReply{}, gone
	}
	part, err := host.Earlier(ctx, src.Conversation, before)
	if err != nil {
		return ConversationReply{}, err
	}
	out := ConversationReply{Status: "done", More: part.More, Cut: part.Cut && !part.More}
	if len(part.Records) == 0 {
		return out, nil
	}
	thread := s.threadWindow(part.ThreadSource, append([]string{}, part.Secrets...))
	if thread == nil || len(thread.Turns) == 0 {
		return ConversationReply{}, &conversationRefusal{model.ErrUnavailable, "This part of the conversation cannot be shown safely."}
	}
	thread.fit()
	out.Turns = thread.Turns
	// The window and its share of text can leave out turns of this part.
	if oldest := s.turnNumber(part.Session, thread.Turns[0].ID, before); oldest > part.First+1 {
		out.More, out.Cut = true, false
	}
	return out, nil
}

// turnNumber is the record at which a turn starts, by the turn's key on the
// page, or 0. A key says nothing by itself, so the numbers are tried.
func (s *Server) turnNumber(session, key string, last uint64) uint64 {
	if session == "" || key == "" {
		return 0
	}
	for n := last; n > 0; n-- {
		if s.threadKey(session, "t"+strconv.FormatUint(n, 10), "") == key {
			return n
		}
	}
	return 0
}
