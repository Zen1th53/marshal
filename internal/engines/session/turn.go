package session

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// Kind tells the events of an answer apart.
type Kind int

const (
	Text Kind = iota
	Thinking
	Activity
	Question
	Finished
	Failed
)

// Event is one step of an answer. The last one is Finished or Failed.
type Event struct {
	Kind Kind
	// Text is a piece of the answer or of the thinking, the title of an activity,
	// the question, or the sentence of a failure.
	Text    string
	On      bool // the engine is thinking
	ID      string
	State   string // of an activity: Started, Done or Broken
	Choices []Choice
	Facts   Facts
	Stopped bool // the user ended the answer

	Label, Page string // of a failure, as in Problem
}

const (
	Started = "started"
	Done    = "done"
	Broken  = "failed"
)

// Facts are what is known about an answer. A count of 0 is not known.
type Facts struct {
	Engine, Model string
	In, Out       int64
	Took          time.Duration
}

// turn is one answer on its way. Session.mu guards it.
type turn struct {
	tell    func(Event)
	began   time.Time
	written chan struct{} // closed when the message is with the engine, or lost

	stopped  bool // the user ended it
	refused  bool // the engine got a no, and has said nothing since
	over     bool
	thinking bool
	message  string // the engine's ID of the message whose text comes
	wrote    bool   // some text is there
	apart    bool   // something else came after the text

	byMarshal bool // the last no was Marshal's own, not the user's

	tools map[string]*tool
	held  []*tool // calls that do not say yet what they do
	order []*tool
}

// Send gives the engine a message. tell gets every event of the answer in order,
// ended by exactly one Finished or Failed, also when the message cannot be sent.
// It must return at once and not call the session. The end of ctx stops the
// answer.
func (s *Session) Send(ctx context.Context, text string, files []File, tell func(Event)) {
	t := &turn{tell: tell, began: time.Now(), written: make(chan struct{}), tools: map[string]*tool{}}
	s.mu.Lock()
	can := s.can
	s.mu.Unlock()
	prompt, problem := content(text, files, can)
	s.mu.Lock()
	switch {
	case problem != "":
	case s.gone || s.closing:
		problem = "This conversation with " + s.kind.title + " has ended."
	case s.turn != nil:
		problem = s.kind.title + " is still answering the message before this one."
	case ctx.Err() != nil:
		problem = stoppedText
	}
	if problem != "" {
		s.mu.Unlock()
		tell(Event{Kind: Failed, Text: problem, Stopped: problem == stoppedText})
		return
	}
	s.turn = t
	s.mu.Unlock()

	go func() {
		// Without the user's ctx: a message cannot be taken back half written.
		err := s.client.Start(context.Background(), "session/prompt", map[string]any{"sessionId": s.id, "prompt": prompt},
			func(raw json.RawMessage, err error) { s.answered(t, raw, err) })
		close(t.written)
		if err != nil {
			s.answered(t, nil, err)
		}
	}()
	context.AfterFunc(ctx, func() { s.stop(t) })
}

// Cancel stops the running answer, if there is one.
func (s *Session) Cancel() {
	s.mu.Lock()
	t := s.turn
	s.mu.Unlock()
	if t != nil {
		s.stop(t)
	}
}

func (s *Session) stop(t *turn) {
	s.mu.Lock()
	if t.over || t.stopped {
		s.mu.Unlock()
		return
	}
	t.stopped = true
	s.withdraw(func(*ask) bool { return true }) // the protocol wants them answered
	s.mu.Unlock()
	go func() {
		limit := time.NewTimer(stopLimit)
		defer limit.Stop()
		select {
		case <-t.written: // or the message would follow its own end
		case <-limit.C:
		}
		ctx, cancel := context.WithTimeout(context.Background(), stopLimit)
		defer cancel()
		_ = s.client.Notify(ctx, "session/cancel", map[string]string{"sessionId": s.id}, func() bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return !t.over
		})
	}()
	time.AfterFunc(stopLimit, func() {
		s.mu.Lock()
		deaf := !t.over
		s.mu.Unlock()
		if deaf {
			_ = s.proc.Stop() // the reader then ends the turn
		}
	})
}

// answered handles the reply to a message, which is the end of its turn.
func (s *Session) answered(t *turn, raw json.RawMessage, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.over {
		return
	}
	var reply struct {
		Reason string `json:"stopReason"`
		Usage  struct {
			In    int64 `json:"inputTokens"`
			Out   int64 `json:"outputTokens"`
			Read  int64 `json:"cachedReadTokens"`
			Write int64 `json:"cachedWriteTokens"`
		} `json:"usage"`
	}
	name := s.kind.title
	fail := func(text string) { s.end(t, Event{Kind: Failed, Text: text, Stopped: t.stopped}) }
	if err != nil {
		text, signedOut := s.failure(err)
		if signedOut {
			s.signed(false)
		}
		if signedOut && !t.stopped {
			help := s.signInProblem()
			s.end(t, Event{Kind: Failed, Text: help.Text, Label: help.Label, Page: help.Page})
			return
		}
		if t.stopped {
			text = stoppedText
		}
		fail(text)
		return
	}
	_ = json.Unmarshal(raw, &reply)
	switch {
	case t.stopped:
		fail(stoppedText)
	case t.refused && (reply.Reason == "cancelled" || reply.Reason == "end_turn"):
		// Codex ends its turn at a no. Without a word nobody would know why.
		if t.byMarshal {
			fail("Marshal does not run commands as root, and " + name + " stopped there. What should it do instead?")
			return
		}
		fail("You said no, and " + name + " stopped there. What should it do instead?")
	case reply.Reason == "end_turn":
		s.signed(true)
		o := s.optionLocked(Model)
		s.end(t, Event{Kind: Finished, Facts: Facts{
			Engine: name, Model: first(nameIn(o.choices, o.current), o.current), Took: time.Since(t.began),
			In: max(0, reply.Usage.In) + max(0, reply.Usage.Read) + max(0, reply.Usage.Write), Out: max(0, reply.Usage.Out),
		}})
	case reply.Reason == "max_tokens":
		fail("The answer reached the longest length that the model can write.")
	case reply.Reason == "max_turn_requests":
		fail(name + " reached the number of steps that it may take for one message.")
	case reply.Reason == "refusal":
		fail("The model refused to go on with this.")
	default:
		fail(name + " stopped this answer without saying why.")
	}
}

// end puts the last event on the stream, after everything that is still open.
func (s *Session) end(t *turn, last Event) {
	if t.over {
		return
	}
	s.show(t)
	s.thought(t, false, "")
	for _, one := range t.order {
		if !one.ended {
			one.ended = true
			state := Done
			if last.Kind == Failed {
				state = Broken
			}
			t.tell(Event{Kind: Activity, ID: one.id, Text: one.label, State: state})
		}
	}
	t.over = true
	if s.turn == t {
		s.turn = nil
	}
	s.withdraw(func(*ask) bool { return true })
	t.tell(last)
}

// thought switches the thinking on or off, or adds to its text.
func (s *Session) thought(t *turn, on bool, text string) {
	if on || t.thinking {
		t.thinking = on
		t.tell(Event{Kind: Thinking, On: on, Text: text})
	}
}

// Notification takes what the engine says. It runs on the reading goroutine.
func (s *Session) Notification(method string, params json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch method {
	case "auth/status_update":
		var in struct {
			State string `json:"state"`
		}
		if json.Unmarshal(params, &in) == nil && (in.State == "authenticated" || in.State == "unauthenticated") {
			s.signed(in.State == "authenticated")
		}
	case "$/cancel_request":
		var in struct {
			ID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(params, &in) == nil {
			s.withdraw(func(a *ask) bool { return string(a.id) == string(in.ID) })
		}
	case "session/update":
		var in struct {
			Session string          `json:"sessionId"`
			Update  json.RawMessage `json:"update"`
		}
		if json.Unmarshal(params, &in) == nil && (in.Session == s.id || s.id == "") {
			s.update(in.Update)
		}
	}
}

func (s *Session) signed(in bool) {
	s.signedIn = &in
	if s.order.SignedIn != nil {
		s.order.SignedIn(in)
	}
}

func (s *Session) update(raw json.RawMessage) {
	var in struct {
		Kind    string          `json:"sessionUpdate"`
		Mode    string          `json:"currentModeId"`
		Message string          `json:"messageId"`
		Content json.RawMessage `json:"content"`
		Meta    json.RawMessage `json:"_meta"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return
	}
	switch in.Kind {
	case "config_option_update":
		s.adopt(raw)
		s.guard()
		return
	case "current_mode_update":
		s.mode = in.Mode
		s.guard()
		return
	}
	t := s.turn
	if t == nil {
		return
	}
	switch in.Kind {
	case "agent_message_chunk", "agent_thought_chunk":
		var part struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if _, helper := s.kind.call(in.Meta); helper != "" {
			return // the words of a helper are not the answer
		}
		_ = json.Unmarshal(in.Content, &part)
		if part.Type != "text" {
			part.Text = ""
		}
		if in.Kind == "agent_thought_chunk" {
			s.show(t)
			t.apart = true
			s.thought(t, true, part.Text)
			return
		}
		if part.Text != "" {
			s.say(t, in.Message, part.Text)
		}
	case "tool_call", "tool_call_update":
		var u toolUpdate
		if json.Unmarshal(raw, &u) == nil && u.ID != "" {
			s.used(t, u, in.Kind == "tool_call")
		}
	}
}

// say adds a piece to the answer. Two messages of the engine are two paragraphs.
func (s *Session) say(t *turn, message, text string) {
	s.show(t)
	s.thought(t, false, "")
	if t.wrote && (t.apart || message != t.message) {
		text = "\n\n" + text
	}
	t.message, t.wrote, t.apart = message, true, false
	if strings.TrimSpace(text) != "" {
		t.refused = false
	}
	t.tell(Event{Kind: Text, Text: text})
}

// guard ends an engine that went over to a mode in which the user does not
// approve what it does.
func (s *Session) guard() {
	if s.kind.userDecides == nil || s.id == "" || s.kind.userDecides(s.mode) || s.closing {
		return
	}
	if t := s.turn; t != nil {
		s.end(t, Event{Kind: Failed, Text: s.kind.title + " stopped asking you before it acts, so Marshal ended it."})
	}
	s.closing = true
	go func() { _ = s.Close() }()
}
