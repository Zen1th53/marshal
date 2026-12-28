package session

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session/codex"
	"github.com/Zen1th53/marshal/internal/engines/session/mask"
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
	Context // Facts.Context has changed
	Todo    // Todos is the engine's own list of what there is to do, always the whole one
	Retry   // the engine tries again by itself; Text says why
	Quiet   // the command ID runs and has printed nothing for some time; Took says for how long
	Anew    // Text, the end of the answer so far, no longer counts: the engine writes it anew. See anew.go
	Waits   // nothing comes at the moment; Text says what is waited for. See waiting.go
)

// Event is one step of an answer. The last one is Finished or Failed.
type Event struct {
	Kind Kind
	// Text is a piece of the answer or of the thinking, the title of an activity,
	// the question, or the sentence of a failure.
	Text    string
	On      bool // the engine is thinking
	ID      string
	Command string
	Code    *int
	State   string        // of an activity: Started, Done or Broken
	Took    time.Duration // of an activity that has ended; 0 is not known
	Helper  bool          // the activity is a helper that the engine gave work to
	Of      string        // the ID of the helper whose activity it is
	Printed string        // the end of what an ended command printed, as lines
	Cut     bool          // and its beginning is missing
	Why     string        // an activity failed, as far as the engine tells
	Change  string        // what an ended activity changed in files, line by line
	// Declined is of a Broken activity: it did not go wrong, but got a no from the user, from
	// Marshal, or from the mode in which the engine only reads.
	Declined  bool
	About     string
	Reason    string // why the engine asks, in its own words; see tool.reason
	Plan      string // the plan that the question is about, as Markdown
	Form      bool   // a question asking for information
	Withdrawn bool   // retires the question with this ID
	Choices   []Choice
	Todos     []Step
	Facts     Facts
	Stopped   bool // the user ended the answer
	SignIn    bool // of a failure: a sign-in helps
	Limit     Limit

	Label, Page string // of a failure, as in Problem
}

// Step is one line of the engine's list of what there is to do. State is Waiting,
// Started or Done.
type Step struct{ Text, State string }

const (
	Waiting = "waiting"
	Started = "started"
	Done    = "done"
	Broken  = "failed"
)

// Facts are what is known about an answer. A count of 0 is not known.
type Facts struct {
	Engine, Model string // for the screen
	ModelID       string
	In, Out       int64
	Took          time.Duration
	Context       Room
}

// Room is how much of the engine's context is used, in tokens. A Size of 0 means
// that the engine has not told it.
type Room struct{ Used, Size int64 }

// turn is one answer on its way. Session.mu guards it.
type turn struct {
	tell           func(Event)
	takesBack      bool
	began          time.Time
	accountAtStart uint64
	unwatch        func() bool
	written        chan struct{} // closed when the last message is with the engine, or lost

	stopped  bool     // the user ended it
	refused  bool     // the engine got a no, and has said nothing since
	noes     []string // what was refused since the engine got its last message
	waits    bool     // the user will answer in the next message
	strayed  string   // it did what a session that only advises must not do; see advice.go
	over     bool
	thinking bool
	message  string // the engine's ID of the message whose text comes
	wrote    bool   // some text is there
	apart    bool   // something else came after the text
	coming   coming // only with takesBack

	ran     string // the model that answered last in this turn
	in, out int64  // tokens so far, over every message that goOn added

	tools map[string]*tool
	held  []*tool // calls that do not say yet what they do
	order []*tool

	plans []written // those that wait for a yes, see approval.go
	rest  string    // the last words of the engine since then, while their sentence is not whole
	gap   string    // the space after the sentence before them
	idle  bool      // the engine has ended its turn, and Marshal asks about them

	silence *time.Timer
	steps   int    // how many events were told that show the engine at work
	awaits  string // what is waited for, as it was told, until the next of them
}

// Send gives the engine a message. tell gets every event of the answer in order,
// ended by exactly one Finished or Failed, also when the message cannot be sent.
// It must return at once and not call the session. The end of ctx stops the
// answer. takesBack says that tell knows Anew.
func (s *Session) Send(ctx context.Context, text string, files []File, takesBack bool, tell func(Event)) {
	t := &turn{began: time.Now(), takesBack: takesBack, tools: map[string]*tool{}}
	t.tell = s.counted(t, tell)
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
	case s.order.Advises && s.optionLocked(Mode).current != s.kind.reads:
		problem = s.kind.title + " left its read-only mode, so the message was not sent."
	case s.choosing:
		problem = s.changing()
	case ctx.Err() != nil:
		problem = stoppedText
	}
	if problem != "" {
		s.mu.Unlock()
		tell(Event{Kind: Failed, Text: problem, Stopped: problem == stoppedText, Facts: s.Facts()})
		return
	}
	if s.readOnlyCodex() {
		if first, ok := prompt[0].(map[string]any); ok && first["type"] == "text" {
			first["text"] = codex.EditRequest + "\n\n" + text
		} else {
			prompt = append([]any{map[string]any{"type": "text", "text": codex.EditRequest}}, prompt...)
		}
	}
	s.turn = t
	s.deliver(t, prompt)
	t.unwatch = context.AfterFunc(ctx, func() { s.stop(t) })
	s.mu.Unlock()
}

// deliver gives the engine a message of a turn: the user's, or one of goOn.
func (s *Session) deliver(t *turn, prompt []any) {
	written := make(chan struct{})
	t.written = written
	t.accountAtStart = s.accountRevision
	s.await(t) // before anything that the engine can say
	go func() {
		// Without the user's ctx: a message cannot be taken back half written.
		err := s.client.Start(context.Background(), "session/prompt", map[string]any{"sessionId": s.id, "prompt": prompt},
			func(raw json.RawMessage, err error) { s.answered(t, raw, err) })
		close(written)
		if err != nil {
			s.answered(t, nil, err)
		}
	}()
}

// goOn lets an engine go on that ended its turn at a no, so that a no does not end
// the answer. The engine is told what was refused and why. It reports false when the answer ends here all the same.
func (s *Session) goOn(t *turn) bool {
	if t.waits {
		return false
	}
	s.settle(t, Broken)
	text := "This message is from Marshal, not typed by the user.\n" + strings.Join(t.noes, "\n") +
		"\nGo on with the rest of the task without it for now. " +
		"When nothing is left to do, say in one sentence what was not done, and ask the user what to do instead."
	t.noes, t.refused, t.apart = nil, false, true
	s.deliver(t, []any{map[string]any{"type": "text", "text": text}})
	return true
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
	if t.idle { // the engine does nothing that it could stop
		s.end(t, Event{Kind: Failed, Text: stoppedText, Stopped: true})
		s.mu.Unlock()
		return
	}
	written := t.written
	s.withdraw(func(*ask) bool { return true }) // the protocol wants them answered
	t.awaiting("Stopping " + s.kind.title + "…")
	s.mu.Unlock()
	go func() {
		limit := time.NewTimer(stopLimit)
		defer limit.Stop()
		select {
		case <-written: // or the message would follow its own end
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
		if t.over {
			s.mu.Unlock()
			return
		}
		// Retire the session before releasing the lock. A late reply cannot
		// admit another turn just as its process is being stopped.
		s.gone = true
		s.lost()
		s.mu.Unlock()
		_ = s.stopProcess()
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
	limit := Limit{}
	fail := func(text string) { s.end(t, Event{Kind: Failed, Text: text, Stopped: t.stopped, Limit: limit}) }
	if err != nil {
		why := s.failure(err)
		if l := why.limit; l.Reached && l.Pool == "" && s.kind.group != nil {
			// It does not say whose limit it is, but each group of models has its own.
			group := s.kind.group(s.optionLocked(Model).current)
			why = s.limitedFor(group, group, l.Resets)
		}
		if why.signedOut && t.accountAtStart == s.accountRevision {
			s.signed(false)
		}
		if why.signedOut && !t.stopped {
			help := s.signInProblem()
			s.end(t, Event{Kind: Failed, Text: help.Text, Label: help.Label, Page: help.Page, SignIn: true})
			return
		}
		text := why.text
		if limit = why.limit; t.stopped {
			text, limit = stoppedText, Limit{}
		}
		if !t.stopped && why.page != "" {
			s.end(t, Event{Kind: Failed, Text: text, Label: why.label, Page: why.page})
			return
		}
		fail(text)
		return
	}
	invalid := func() {
		if t.stopped {
			fail(stoppedText)
		} else {
			fail(name + " sent an unreadable result for this answer.")
		}
	}
	if json.Unmarshal(raw, &reply) != nil {
		invalid()
		return
	}
	total := t.in
	for _, n := range []int64{reply.Usage.In, reply.Usage.Read, reply.Usage.Write} {
		if n < 0 || n > math.MaxInt64-total {
			invalid()
			return
		}
		total += n
	}
	if reply.Usage.Out < 0 || reply.Usage.Out > math.MaxInt64-t.out {
		invalid()
		return
	}
	t.in, t.out = total, t.out+reply.Usage.Out
	refused := reply.Reason == "cancelled" && (len(t.noes) > 0 || t.waits) || reply.Reason == "end_turn" && t.refused
	switch {
	case t.stopped:
		fail(stoppedText)
	case refused && s.goOn(t):
	case !t.waits && reply.Reason == "end_turn" && s.asksForPlan(t):
		if t.accountAtStart == s.accountRevision {
			s.signed(true)
		}
	case refused || reply.Reason == "end_turn":
		if t.accountAtStart == s.accountRevision {
			s.signed(true)
		}
		s.end(t, Event{Kind: Finished})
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
	if t.strayed != "" {
		last = Event{Kind: Failed, Text: t.strayed}
	}
	state := Done
	if last.Kind == Failed {
		state = Broken
	}
	s.settle(t, state)
	t.over = true
	t.unwatch()
	if s.turn == t {
		s.turn = nil
	}
	last.Facts = s.factsOf(first(t.ran, s.ran))
	last.Facts.In, last.Facts.Out, last.Facts.Took = t.in, t.out, time.Since(t.began)
	t.tell(last)
}

// facts are those that do not depend on a turn.
func (s *Session) facts() Facts { return s.factsOf(s.ran) }

// factsOf names the model that ran. The chosen one can stand for another, as "Default"
// does, and an engine can take another one than the chosen.
func (s *Session) factsOf(ran string) Facts {
	o := s.optionLocked(Model)
	f := Facts{Engine: s.kind.title, ModelID: o.current, Model: first(nameIn(o.choices, o.current), o.current), Context: s.context}
	if ran == "" && s.kind.standsFor != nil {
		for _, c := range o.choices {
			if c.ID == o.current {
				ran = s.kind.standsFor(c.ID, c.About)
			}
		}
	}
	if ran == "" || strings.Contains(f.Model, ran) {
		return f
	}
	f.Model = ran
	for _, c := range o.choices {
		if c.Name == ran {
			f.ModelID = c.ID
		}
	}
	return f
}

// Facts are the engine, the model that is set and the context as they are now.
func (s *Session) Facts() Facts {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.facts()
}

// settle ends what is still open in a turn: the calls with state, or as failed
// where the user said no, and the questions unanswered.
func (s *Session) settle(t *turn, state string) {
	s.release(t)
	s.show(t)
	s.thought(t, false, "")
	for _, one := range t.order {
		if !one.ended {
			one.ended = true
			as := state
			if one.refused {
				as = Broken
			}
			t.tell(one.end(as))
		}
	}
	t.order = nil
	s.withdraw(func(*ask) bool { return true })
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
		var in accountStatus
		if json.Unmarshal(params, &in) == nil {
			s.accountIs(in)
		}
	case "$/cancel_request":
		var in struct {
			ID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(params, &in) == nil {
			s.withdraw(func(a *ask) bool { return !a.after && string(a.id) == string(in.ID) })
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
	s.accountRevision++
	s.signedIn = &in
	if s.order.SignedIn != nil {
		who := &s.account
		if *who == (Account{}) {
			who = nil
		}
		s.order.SignedIn(in, who)
	}
}

func (s *Session) update(raw json.RawMessage) {
	var in struct {
		Kind    string          `json:"sessionUpdate"`
		Mode    string          `json:"currentModeId"`
		Message string          `json:"messageId"`
		Content json.RawMessage `json:"content"`
		Meta    json.RawMessage `json:"_meta"`
		Used    *int64          `json:"used"`
		Size    int64           `json:"size"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return
	}
	switch in.Kind {
	case "config_option_update":
		s.adopt(raw)
		s.moved()
		return
	case "current_mode_update":
		s.heard = in.Mode
		for i := range s.options {
			if s.options[i].category == Mode {
				s.options[i].current = in.Mode
			}
		}
		s.moved()
		return
	case "available_commands_update":
		s.offersFunctions(raw)
		return
	case "usage_update": // it can also come between two answers
		if s.kind.answered != nil && s.turn != nil {
			if ran := s.kind.answered(in.Meta); ran != "" {
				s.ran, s.turn.ran = ran, ran
			}
		}
		if in.Used == nil || *in.Used < 0 || in.Size <= 0 {
			return
		}
		now := Room{Used: *in.Used, Size: in.Size}
		if now != s.context {
			s.context = now
			if s.turn != nil {
				s.turn.tell(Event{Kind: Context, Facts: s.facts()})
			}
		}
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
		part.Text = safeText(part.Text)
		if part.Type != "text" {
			part.Text = ""
		}
		if in.Kind == "agent_thought_chunk" {
			s.release(t)
			s.show(t)
			t.apart = true
			s.thought(t, true, part.Text)
			return
		}
		if part.Text != "" {
			s.say(t, in.Message, part.Text)
		}
	case "plan":
		s.plan(t, raw)
	case "session_info_update":
		if s.kind.retry == nil {
			return
		}
		if why := s.kind.retry(in.Meta); why != "" {
			t.tell(Event{Kind: Retry, Text: first(plain(withoutTyping(mask.Secrets(why)), 300), s.kind.title+" has a problem and tries again.")})
		}
	case "tool_call", "tool_call_update":
		var u toolUpdate
		if json.Unmarshal(raw, &u) == nil && u.ID != "" {
			t.coming.whole()
			s.used(t, u, in.Kind == "tool_call")
		}
	}
}

// say adds a piece to the answer. Two messages of the engine are two paragraphs.
func (s *Session) say(t *turn, message, text string) {
	if len(t.plans) > 0 { // some of it can be needless, see sentences
		if message != t.message {
			s.release(t)
			t.apart = true
		}
		t.message = message
		if strings.TrimSpace(text) != "" {
			t.refused = false
		}
		s.sentences(t, text)
		return
	}
	if message != t.message {
		s.anew(t)
		t.apart = true
	}
	t.message = message
	s.write(t, text)
}

func (s *Session) write(t *turn, text string) {
	s.show(t)
	s.thought(t, false, "")
	begins := !t.wrote
	if t.wrote && t.apart {
		text = "\n\n" + text
	}
	t.wrote, t.apart = true, false
	if t.takesBack && s.kind.silence > 0 {
		t.coming.add(text, begins)
	}
	if strings.TrimSpace(text) != "" {
		t.refused = false
	}
	t.tell(Event{Kind: Text, Text: text})
}

// readOnlyCodex reports whether Codex can ask for individual edits.
// The caller holds s.mu.
func (s *Session) readOnlyCodex() bool {
	return s.order.Engine == "codex" && !s.order.Advises && s.optionLocked(Mode).current == codex.Reads
}
