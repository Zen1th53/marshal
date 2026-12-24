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
	"github.com/Zen1th53/marshal/internal/conversation/follow"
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
	turn         string
	conversation string
	stop         context.CancelFunc
	sent         time.Time // the moment the user sent the message
	desk         *ask.Desk
	done         chan struct{} // closed when the turn is saved
	pass         func(question, choice string) error
	told         *follow.Told[Event] // what the windows read, each at its own pace
	thinking     bool                // what they were told last
}

// tell tells an event to all who follow the turn. It never waits for them.
func (live *running) tell(ev Event) {
	if ev.Kind == Thinking {
		live.thinking = ev.On
	}
	ev.Conversation, ev.Turn = live.conversation, live.turn
	live.told.Add(ev)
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
	sent := time.Now()
	isNew := m.Conversation == ""
	if isNew {
		m.Conversation = newID()
	} else {
		m.Before = nil
	}
	m.Text, m.Files = ready.Text, convert(ready.Files, fromComposeFile)

	stop, end := context.WithCancel(ctx)
	live := &running{
		turn: newID(), conversation: m.Conversation, sent: sent, stop: end,
		desk: ask.New(), done: make(chan struct{}), told: follow.New[Event](),
	}
	live.tell(Event{Kind: Thinking, On: true})
	refusal := h.begin(m.Conversation, live)
	go func() {
		defer end()
		last := Event{Kind: Failed, Text: refusal}
		if refusal == "" {
			last = h.carry(stop, live, m, isNew)
			h.finish(m.Conversation, live)
		}
		if live.thinking {
			live.tell(Event{Kind: Thinking})
		}
		last.Conversation, last.Turn = live.conversation, live.turn
		live.told.End(last)
	}()
	go live.deliver(ctx, events)
	return events
}

// Answer answers an open question of the running turn. A question takes exactly
// one answer, and every window that follows is told it as Answered. A No is an
// answer like any other: the turn goes on. The error is a sentence the user can
// read.
func (h *Head) Answer(conversation, question, choice string) error {
	h.mu.Lock()
	live := h.running[conversation]
	h.mu.Unlock()
	if live == nil {
		return ask.ErrNotOpen
	}
	return live.desk.Answer(question, choice,
		func(answer string) {
			live.tell(Event{Kind: Answered, Question: Question{ID: question, Answer: answer}})
			h.board.Answer(live.turn, question, answer)
		},
		func() error { return live.pass(question, choice) })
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
	h.board.Close()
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
	h.board.End(live.turn) // before the conversation's next turn can start
	h.mu.Unlock()
	close(live.done)
}

// carry runs the turn, saves it and returns its last event.
func (h *Head) carry(stop context.Context, live *running, m Message, isNew bool) Event {
	if !isNew {
		if err := h.book.Has(m.Conversation); err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
	}
	m, noMode, err := h.settle(m, isNew)
	if err != nil {
		return Event{Kind: Failed, Text: err.Error()}
	}
	turn := Turn{
		ID: live.turn, Text: m.Text, About: m.About, Before: m.Before, Files: m.Files,
		Engine: m.Engine, Model: m.Model, Effort: m.Effort, FileChanges: m.FileChanges,
		PermissionMode: m.PermissionMode, ModeUnknown: noMode != nil,
		State: TurnStopped, // what it is if Marshal itself ends before the turn does
		Facts: Facts{Engine: m.Engine, Model: m.Model, Sent: live.sent},
	}
	// The message is saved before it is sent. If that fails, saving the whole
	// turn below fails as well and the user is told there.
	_ = h.keep(m.Conversation, turn)
	h.board.Start(m.Conversation, live.turn) // not earlier: a window that hears it opens the conversation

	var result reply.Result
	if noMode != nil {
		result.Failure = noMode.Error()
	} else {
		result = h.reply(stop, live, m, isNew)
	}
	turn.Reply = convertParts(result.Parts, live.desk.Close())
	turn.Notes = result.Notes
	if result.Mode != "" {
		turn.PermissionMode = result.Mode
	}
	turn.Facts = facts(result, turn.Facts)
	last := Event{Kind: Finished, Facts: turn.Facts}
	switch {
	case result.Stopped:
		last.Stopped = true
	case result.Failure != "":
		turn.State, turn.Failure, turn.Button = TurnFailed, result.Failure, (*Button)(result.Button)
		last = Event{Kind: Failed, Text: turn.Failure, Button: turn.Button}
	default:
		turn.State = TurnFinished
	}
	if h.keep(m.Conversation, turn) != nil && last.Kind == Finished {
		last = Event{Kind: Failed, Text: unsavedSentence}
	}
	return last
}

// reply gets the engine's reply over the conversation's session.
func (h *Head) reply(stop context.Context, live *running, m Message, isNew bool) reply.Result {
	choice := session.Choice{Engine: m.Engine, Model: m.Model, Effort: m.Effort, FileChanges: string(m.FileChanges)}
	s, err := h.sessions.Get(stop, m.Conversation, choice, m.PermissionMode, func(line string) {
		if line != "" {
			live.tell(Event{Kind: Progress, Text: line})
		}
	})
	if stop.Err() != nil {
		return reply.Result{Stopped: true}
	}
	if err != nil {
		result := reply.Result{Failure: err.Error()}
		var failure *Failure
		if errors.As(err, &failure) {
			result.Button = (*reply.Button)(failure.Button)
		}
		return result
	}
	live.pass = func(question, choice string) error { return h.needs.Engine.Answer(s.Handle, question, choice) }
	introducing := !s.Introduced
	known, before := "", ""
	if introducing && h.needs.Known != nil {
		known = h.needs.Known()
	}
	if introducing {
		if before, err = h.before(m, live.turn, isNew); err != nil {
			return reply.Result{Failure: err.Error()}
		}
	}
	var notes []string
	if !s.Noted && h.needs.Engine.Notes != nil {
		for _, sentence := range h.needs.Engine.Notes(s.Handle) {
			if sentence != "" {
				notes = append(notes, sentence)
				live.tell(Event{Kind: Note, Text: sentence})
			}
		}
	}
	s.Noted = true
	engine := reply.Engine{
		Send: func(ctx context.Context) <-chan reply.Event {
			text := voice.Say(m.About, m.Text)
			if introducing {
				text = voice.Introduce(known, before, m.About, m.Text)
				s.Introduced = true
			}
			return incoming(ctx, h.needs.Engine.Send(ctx, s.Handle, EngineMessage{Text: text, Files: m.Files}))
		},
		Cancel: func() error { return h.needs.Engine.Cancel(s.Handle) },
	}
	result := reply.Run(stop, engine, func(ev reply.Event) {
		if ev.Kind == reply.Asked { // open before it is shown, so that no click is too early
			live.desk.Open(ev.Question.ID, convert(ev.Question.Choices, func(c reply.Choice) string { return c.ID }), func() {
				live.tell(fromReply(ev))
				h.board.Ask(live.turn, ev.Question.ID, question(ev.Question))
			})
			return
		}
		live.tell(fromReply(ev))
	})
	result.Notes = append(notes, result.Notes...)
	if result.Mode != "" {
		s.Mode = result.Mode
	}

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

// before tells what was said before the message of the given turn, for an engine
// session that does not know it.
func (h *Head) before(m Message, turn string, isNew bool) (string, error) {
	said := convert(m.Before, toReplySaid)
	if !isNew {
		c, err := h.Open(m.Conversation)
		if err != nil {
			return "", err
		}
		for _, t := range c.Turns {
			if t.ID != turn {
				said = append(said, convert(t.Before, toReplySaid)...)
				said = append(said, toSaid(t))
			}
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

// newID returns an id that sorts by time and is safe as a file name.
func newID() string {
	random := make([]byte, 4)
	_, _ = rand.Read(random) // never fails
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(random)
}
