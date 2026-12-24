package conversation

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/ask"
	"github.com/Zen1th53/marshal/internal/conversation/compose"
	"github.com/Zen1th53/marshal/internal/conversation/history"
	"github.com/Zen1th53/marshal/internal/conversation/reply"
	"github.com/Zen1th53/marshal/internal/conversation/session"
	"github.com/Zen1th53/marshal/internal/conversation/voice"
)

const (
	busySentence    = "The Marshal is still answering your last message."
	closingSentence = "Marshal is closing."
	unsavedSentence = "The reply could not be saved. It will not be here after a restart."
)

// running is a turn that has not ended.
type running struct {
	turn string
	stop context.CancelFunc
	desk *ask.Desk
	done chan struct{} // closed when the turn is saved
	pass func(question, choice string) error
}

// Take takes the user's message and returns the reply as a stream. The first
// event comes at once and tells the conversation's id. The stream ends with one
// Finished or Failed, after the turn was saved, and is then closed. An empty
// message is not sent: its stream is closed without an event. The caller reads
// to the end or cancels ctx, which stops the turn like Stop does.
func (h *Head) Take(ctx context.Context, m Message) <-chan Event {
	events := make(chan Event)
	ready, send := compose.Ready(compose.Message{Text: m.Text, Files: convert(m.Files, toComposeFile)})
	if !send {
		close(events)
		return events
	}
	isNew := m.Conversation == ""
	if isNew {
		m.Conversation = newID()
	}
	m.Text, m.Files = ready.Text, convert(ready.Files, fromComposeFile)

	stop, end := context.WithCancel(ctx)
	out := &outlet{events: events, stop: stop, conversation: m.Conversation}
	live := &running{turn: newID(), stop: end, desk: ask.New(), done: make(chan struct{})}
	refusal := h.begin(m.Conversation, live)
	go func() {
		defer close(events)
		defer end()
		out.put(Event{Kind: Thinking, On: true})
		var last Event
		if refusal != "" {
			last = Event{Kind: Failed, Text: refusal}
		} else {
			last = h.carry(stop, live, m, isNew, out)
			h.finish(m.Conversation, live)
		}
		if out.thinking {
			out.put(Event{Kind: Thinking})
		}
		out.end(ctx, last)
	}()
	return events
}

// Answer answers an open question of the running turn. A question takes exactly
// one answer. The error is a sentence the user can read.
func (h *Head) Answer(conversation, question, choice string) error {
	h.mu.Lock()
	live := h.running[conversation]
	h.mu.Unlock()
	if live == nil {
		return ask.ErrNotOpen
	}
	return live.desk.Answer(question, choice, func() error { return live.pass(question, choice) })
}

// Stop stops the running turn of a conversation, if there is one. Its stream
// then ends with Finished and Stopped.
func (h *Head) Stop(conversation string) {
	h.mu.Lock()
	live := h.running[conversation]
	h.mu.Unlock()
	if live != nil {
		live.stop()
	}
}

// Close stops all turns, waits until they are saved and closes all sessions.
func (h *Head) Close() {
	h.mu.Lock()
	h.closed = true
	var all []*running
	for _, live := range h.running {
		all = append(all, live)
	}
	h.mu.Unlock()
	for _, live := range all {
		live.stop()
	}
	for _, live := range all {
		<-live.done
	}
	h.sessions.DropAll()
}

// begin notes the turn as running, or says why it cannot run.
func (h *Head) begin(conversation string, live *running) (refusal string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return closingSentence
	}
	if h.running[conversation] != nil {
		return busySentence
	}
	h.running[conversation] = live
	return ""
}

func (h *Head) finish(conversation string, live *running) {
	h.mu.Lock()
	delete(h.running, conversation)
	h.mu.Unlock()
	close(live.done)
}

// carry runs the turn, saves it and returns its last event.
func (h *Head) carry(stop context.Context, live *running, m Message, isNew bool, out *outlet) Event {
	if !isNew {
		if err := h.book.Has(m.Conversation); err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
	}
	sent := time.Now()
	turn := Turn{
		ID: live.turn, Text: m.Text, Files: m.Files, Engine: m.Engine, Model: m.Model, Effort: m.Effort,
		State: TurnStopped, // what it is if Marshal itself ends before the turn does
		Facts: Facts{Engine: m.Engine, Model: m.Model, Sent: sent},
	}
	// The message is saved before it is sent. If that fails, saving the whole
	// turn below fails as well and the user is told there.
	_ = h.keep(m.Conversation, turn)

	result := h.reply(stop, live, m, isNew, out)
	turn.Reply = convertParts(result.Parts, live.desk.Close())
	turn.Facts = facts(result.Facts, turn.Facts)
	last := Event{Kind: Finished, Facts: turn.Facts}
	switch {
	case result.Stopped:
		last.Stopped = true
	case result.Failure != "":
		turn.State, turn.Failure = TurnFailed, result.Failure
		last = Event{Kind: Failed, Text: result.Failure}
	default:
		turn.State = TurnFinished
	}
	if h.keep(m.Conversation, turn) != nil && last.Kind == Finished {
		last = Event{Kind: Failed, Text: unsavedSentence}
	}
	return last
}

// reply gets the engine's reply over the conversation's session.
func (h *Head) reply(stop context.Context, live *running, m Message, isNew bool, out *outlet) reply.Result {
	s, err := h.sessions.Get(stop, m.Conversation, session.Choice{Engine: m.Engine, Model: m.Model, Effort: m.Effort})
	if stop.Err() != nil {
		return reply.Result{Stopped: true}
	}
	if err != nil {
		return reply.Result{Failure: err.Error()}
	}
	live.pass = func(question, choice string) error { return h.needs.Engine.Answer(s.Handle, question, choice) }
	introducing := !s.Introduced
	before := ""
	if introducing && !isNew {
		if before, err = h.before(m.Conversation, live.turn); err != nil {
			return reply.Result{Failure: err.Error()}
		}
	}
	engine := reply.Engine{
		Send: func(ctx context.Context) <-chan reply.Event {
			text := m.Text
			if introducing {
				text = voice.Introduce(before, text)
				s.Introduced = true
			}
			return incoming(ctx, h.needs.Engine.Send(ctx, s.Handle, EngineMessage{Text: text, Files: m.Files}))
		},
		Cancel: func() error { return h.needs.Engine.Cancel(s.Handle) },
	}
	result := reply.Run(stop, engine, func(ev reply.Event) {
		if ev.Kind == reply.Asked { // open before it is shown, so that no click is too early
			live.desk.Open(ev.Question.ID, convert(ev.Question.Choices, func(c reply.Choice) string { return c.ID }))
		}
		out.put(fromReply(ev))
	})

	// One failed turn may be a passing fault, and a new session would not know
	// what was said. A second in a row means that the session is of no use.
	if result.Failure == "" {
		s.Failures = 0
	} else {
		s.Failures++
		if introducing { // the engine may never have read it
			s.Introduced = false
		}
	}
	if result.Broken || s.Failures > 1 {
		h.sessions.Drop(m.Conversation)
	}
	return result
}

// before tells what was said in the conversation before the given turn, for an
// engine session that does not know it.
func (h *Head) before(conversation, turn string) (string, error) {
	c, err := h.Open(conversation)
	if err != nil {
		return "", err
	}
	var said []reply.Said
	for _, t := range c.Turns {
		if t.ID != turn {
			said = append(said, toSaid(t))
		}
	}
	return reply.Before(said), nil
}

func (h *Head) keep(conversation string, t Turn) error {
	body, err := json.Marshal(t)
	if err != nil {
		return errors.New(unsavedSentence)
	}
	title := t.Text
	if title == "" && len(t.Files) > 0 {
		title = t.Files[0].Name
	}
	return h.book.Keep(conversation, history.Turn{ID: t.ID, Sent: t.Facts.Sent, Title: title, Body: body})
}

// outlet writes to the caller of Take without ever hanging on one that has left.
type outlet struct {
	events       chan<- Event
	stop         context.Context
	conversation string
	thinking     bool // what the caller was told last
	left         bool
}

func (o *outlet) put(ev Event) {
	if o.left {
		return
	}
	if ev.Kind == Thinking {
		o.thinking = ev.On
	}
	ev.Conversation = o.conversation
	select {
	case o.events <- ev:
		return
	case <-o.stop.Done():
	}
	// Stopped: the caller may still read to the end, or may be gone.
	wait := time.NewTimer(time.Second)
	defer wait.Stop()
	select {
	case o.events <- ev:
	case <-wait.C:
		o.left = true
	}
}

// end writes the last event. A caller that used Stop is still reading, however
// slowly; only one whose own context has ended may be gone.
func (o *outlet) end(caller context.Context, last Event) {
	last.Conversation = o.conversation
	select {
	case o.events <- last:
		return
	case <-caller.Done():
	}
	wait := time.NewTimer(time.Second)
	defer wait.Stop()
	select {
	case o.events <- last:
	case <-wait.C:
	}
}

// newID returns an id that sorts by time and is safe as a file name.
func newID() string {
	random := make([]byte, 4)
	_, _ = rand.Read(random) // never fails
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(random)
}
