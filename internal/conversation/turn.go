package conversation

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/ask"
	"github.com/Zen1th53/marshal/internal/conversation/compose"
	"github.com/Zen1th53/marshal/internal/conversation/follow"
	"github.com/Zen1th53/marshal/internal/conversation/history"
	"github.com/Zen1th53/marshal/internal/conversation/reply"
	"github.com/Zen1th53/marshal/internal/conversation/session"
	"github.com/Zen1th53/marshal/internal/conversation/voice"
	"github.com/Zen1th53/marshal/internal/conversation/watch"
)

const (
	aloneLine       = "The adviser is not asked for this plan."
	busySentence    = "The Marshal is still answering your last message."
	closingSentence = "Marshal is closing."
	unsavedSentence = "The final reply could not be saved. Only an earlier version may be available after a restart."
)

// running is a turn that has not ended.
type running struct {
	silence      *watch.Silence
	turn         string
	conversation string
	stop         context.CancelFunc
	sent         time.Time // the moment the user sent the message
	desk         *ask.Desk
	ready        chan struct{}       // closed after the initial save succeeds or fails
	done         chan struct{}       // closed when the turn is saved
	told         *follow.Told[Event] // what the windows read, each at its own pace
	thinking     bool                // what they were told last

	queuedAt time.Time // when the waiting message was written
	queued   bool      // the message waited; see Head.Queue
	kept     bool      // the turn is saved, so the message waits no more
	again    bool      // the message was sent before; see Head.SendAgain
	free     bool      // the turn failed, and what waits goes on nevertheless
	holds    bool      // the turn failed, and what waited then is held already
	chose    bool      // another lead was chosen meanwhile; needs Head.mu

	continuing bool   // the same request is going out after an interruption
	arrived    string // what a limit left of the reply, for the engine
	from       left   // what a limit made the user leave
	over       string // the sentence that was told where another engine took over
	key        string // see Engine.Key

	mu     sync.Mutex
	held   bool                        // Stop has held what waits
	asked  map[string]request          // those of the engine
	stops  map[Seat]context.CancelFunc // the replies that run, where two models are chosen
	halted map[Seat]bool               // the user stopped only this one
	words  map[string]string           // what the user wrote with an answer

	adding   sync.Mutex   // held while something is added, and while the reply begins and ends
	revision string       // permission when the lead received the message, protected by adding
	target   EngineChoice // what the lead is answering with, protected by adding
	mode     string       // session mode, including the engine's default
	handle   Session      // while the engine replies
	added    chan reply.Addition
	paired   bool // two models are chosen

	saved *meanwhile // what has come of the turn; set when it begins

	seat Seat // whose events tell tells; empty with one model
	both bool // both models are asked

	round   round             // what the lead is told in this round of a discussion
	spoke   *session.Session  // the lead's session that has the user's message
	permits map[string]string // the permission for each engine that was told something; nil with one model
}

func newRunning(turn, conversation string, stop context.CancelFunc) *running {
	return &running{
		turn: turn, conversation: conversation, sent: time.Now(), stop: stop,
		desk: ask.New(), ready: make(chan struct{}), done: make(chan struct{}), told: follow.New[Event](),
		asked: map[string]request{}, words: map[string]string{},
		stops: map[Seat]context.CancelFunc{}, halted: map[Seat]bool{},
		added: make(chan reply.Addition, 64),
	}
}

// tell tells an event to all who follow the turn. It never waits for them.
func (live *running) tell(ev Event) {
	if ev.Kind == Thinking {
		live.thinking = ev.On
	}
	ev.Conversation, ev.Turn, ev.Voice = live.conversation, live.turn, live.seat
	live.told.Add(ev)
}

// Take takes the user's message and returns the reply as a stream. The first
// event comes at once and tells the conversation's id. Until the engine says
// something, Progress tells what happens: the message is sent, the engine is
// started, its first word is waited for. The stream ends with one Finished or
// Failed, after the turn was saved, and is then closed. An empty message is not
// sent: its stream is closed without an event. The caller reads to the end or
// cancels ctx, which stops the turn like StopTurn does.
func (h *Head) Take(ctx context.Context, m Message) <-chan Event {
	events := make(chan Event)
	ready, send := compose.Ready(compose.Message{Text: m.Text, Files: convert(m.Files, toComposeFile)})
	if !send {
		close(events)
		return events
	}
	isNew := m.Conversation == ""
	if !isNew {
		m.Before, m.Origin = nil, nil
		m = h.heard(m)
	}
	if m.Origin != nil && (m.Origin.Engine == "" || m.Origin.Session == "") {
		m.Origin = nil
	}
	if isNew && m.Origin == nil { // the other one needs a session that knows the origin
		m.Conversation = h.adopt()
	}
	m.Conversation = cmp.Or(m.Conversation, newID())
	m.Text, m.Files = ready.Text, convert(ready.Files, fromComposeFile)

	stop, end := context.WithCancel(ctx)
	live := newRunning(newID(), m.Conversation, end)
	live.tell(Event{Kind: Progress, Text: sendingLine})
	if refusal := h.begin(m.Conversation, live); refusal != "" {
		end()
		live.end(Event{Kind: Failed, Text: refusal})
	} else {
		go h.run(stop, live, m, isNew)
	}
	go live.deliver(ctx, events)
	return events
}

// run carries a turn that has begun to its end, and then sends what waits.
func (h *Head) run(stop context.Context, live *running, m Message, isNew bool) {
	defer h.tidying.Done()
	defer live.stop()
	last := h.carry(stop, live, m, isNew)
	h.holdAfter(live, last)
	h.dropSecond(m.Conversation)
	h.finish(m.Conversation, live)
	live.end(last)
	h.next(m.Conversation)
	if live.chose {
		h.PrepareFor(Message{Conversation: m.Conversation})
	}
	h.makeRoom()
}

func (live *running) end(last Event) {
	if live.thinking {
		live.tell(Event{Kind: Thinking})
	}
	last.Conversation, last.Turn = live.conversation, live.turn
	live.told.End(last)
}

// Answer answers an open question of the running turn. A question takes exactly
// one answer, and every window that follows is told it as Answered. A No is an
// answer like any other: the turn goes on. The error is a sentence the user can
// read.
func (h *Head) Answer(conversation, question, choice string) error {
	return h.answer(conversation, question, choice, "")
}

func (h *Head) answer(conversation, question, choice, words string) error {
	h.mu.Lock()
	live := h.running[conversation]
	h.mu.Unlock()
	if live == nil {
		return ask.ErrNotOpen
	}
	return live.desk.Answer(question, choice,
		func(answer string) {
			if answer == "" {
				words = ""
			}
			live.wrote(question, words)
			live.tell(Event{Kind: Answered, Question: Question{ID: question, Answer: answer, Words: words}})
			h.board.Answer(live.turn, question, answer, words)
		})
}

// StopTurn stops only the turn shown in the window. It returns false if that
// turn is no longer running, leaving the current reply and queue alone.
// A stopped turn ends with Finished and Stopped and holds waiting messages.
func (h *Head) StopTurn(conversation, turn string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	live := h.running[conversation]
	if live == nil || live.turn != turn {
		return false
	}
	h.stopLocked(live)
	return true
}

// Keep finish from starting the next turn until its queue is held.
func (h *Head) stopLocked(live *running) {
	live.mu.Lock()
	live.held = true
	live.mu.Unlock()
	if err := h.line.Hold(live.conversation, true); err != nil {
		live.told.Add(Event{Conversation: live.conversation, Turn: live.turn, Kind: Note, Text: "Waiting messages are held, but the change could not be saved."})
	}
	live.stop()
}

// Close stops all turns, waits until they are saved and closes all sessions.
func (h *Head) Close() {
	h.mu.Lock()
	h.closed = true
	var all []*running
	for _, live := range h.running {
		all = append(all, live)
	}
	h.sessions.UnprepareAll()
	h.seconds.UnprepareAll()
	h.mu.Unlock()
	for _, live := range all {
		live.stop()
	}
	for _, live := range all {
		<-live.done
	}
	h.tidying.Wait()
	h.sessions.DropAll()
	h.seconds.DropAll()
	h.board.Close()
}

// begin notes the turn as running, or says why it cannot run.
func (h *Head) begin(conversation string, live *running) (refusal string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return closingSentence
	}
	if h.deleting[conversation] {
		return "This conversation is being deleted."
	}
	if h.running[conversation] != nil {
		return busySentence
	}
	if h.running[conversation] = live; h.looked == conversation {
		h.looked = ""
	}
	h.tidying.Add(1)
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
	h.choosing.Lock() // until the turn is saved with who answers it
	begun := sync.OnceFunc(func() { h.choosing.Unlock(); close(live.ready) })
	defer begun()
	if isNew {
		m = m.begins()
	} else {
		empty, err := h.book.Empty(m.Conversation)
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		if empty { // a copy that goes back to the beginning
			c, err := h.open(m.Conversation)
			if err != nil {
				return Event{Kind: Failed, Text: err.Error()}
			}
			m.Before, m.Origin = c.Before, c.Origin
		}
	}
	if live.queued && m.Who == SeatSecond {
		now, err := h.GoesOn(m.Conversation)
		if err != nil || now.Second == nil || m.Second != nil && !sameRecipient(m.Second, now.Second) {
			return Event{Kind: Failed, Text: "The second model for this message is no longer selected."}
		}
	}
	m, noMode, err := h.settle(m, isNew)
	if err == nil {
		m, err = h.seated(m, isNew)
	}
	if err != nil {
		return Event{Kind: Failed, Text: err.Error()}
	}
	if !isNew {
		if err := h.linkSources(&m); err != nil {
			if no := (*notPassedOn)(nil); errors.As(err, &no) {
				return Event{Kind: Failed, Text: no.Error()}
			}
			return Event{Kind: Failed, Text: withheld, Held: true}
		}
	}
	if m.Origin != nil && m.Origin.Account == "" && m.Origin.Engine == m.Engine {
		origin := *m.Origin
		origin.Account = m.Account
		m.Origin = &origin
	}
	alone := m.Second != nil && m.Who == "" && h.needs.Alone != nil && h.needs.Alone(m)
	if alone {
		m.Who = SeatLead
	}
	m.Discuss = m.Discuss && m.Second != nil && m.Who == ""
	turn := Turn{
		ID: live.turn, QueuedAt: live.queuedAt, Sources: m.Sources, Text: m.Text, About: m.About, AboutName: m.AboutName, Before: m.Before, Origin: m.Origin, Files: m.Files,
		Engine: m.Engine, Account: m.Account, Model: m.Model, Effort: m.Effort,
		PermissionMode: m.PermissionMode, ModeUnknown: noMode != nil,
		State: TurnStopped, CutOff: true, EndedByMarshal: true, // what it is if Marshal itself ends before the turn does
		Second: m.Second, Who: m.Who, Discuss: m.Discuss,
		Facts: Facts{Sent: live.sent},
	}
	if m.Second != nil && m.Who != SeatLead {
		turn.SecondReply = &SecondReply{State: TurnStopped, CutOff: true, EndedByMarshal: true, Facts: h.factsOfSecond(m.Second, live)}
	}
	if alone {
		turn.Notes = []string{aloneLine}
	}
	turn.Facts.Engine, turn.Facts.Model = h.titles(m.Engine, m.Account, m.Model)
	moved := h.voicesOf(m.Conversation, isNew, turn)
	write := h.book.Begin
	if live.queued {
		write = h.book.Keep
	}
	if saveTurn(m.Conversation, turn, write) != nil {
		return Event{Kind: Failed, Text: "Your message could not be fully saved, so it was not sent."}
	}
	live.saved = h.saves(m.Conversation, turn, moved)
	begun()
	live.kept = true
	if live.queued {
		h.line.Gone(m.Conversation)
	}
	live.silence = h.board.Start(m.Conversation, live.turn) // not earlier: a window that hears it opens the conversation
	moved(turn)
	if alone {
		live.seat = SeatLead
		live.tell(Event{Kind: Note, Text: aloneLine})
	}

	var last Event
	if m.Second != nil {
		last = h.answerInPair(stop, live, m, isNew, noMode, &turn)
	} else {
		last = h.answers(stop, live, m, isNew, noMode, &turn)
	}
	live.saved.saver.End()
	err = saveTurn(m.Conversation, turn, h.book.Keep)
	if err == history.ErrSize {
		live.tell(Event{Kind: Note, Text: err.Error()})
	}
	saved := err == nil || err == history.ErrSize
	h.line.Finish(m.Conversation, saved)
	if !saved {
		last.Kind = Failed
		last.Text = strings.TrimSpace(last.Text + " " + unsavedSentence)
	}
	if saved && turn.Unchanged { // when it cannot be saved, both windows still have the mark at the turn
		_ = h.Remark(m.Conversation, unchangedLine)
	}
	moved(turn)
	return last
}

// answers gets the reply of the engine that is the Marshal, puts it into the turn and
// returns the last event.
func (h *Head) answers(stop context.Context, live *running, m Message, isNew bool, noMode error, turn *Turn) Event {
	var result reply.Result
	if noMode != nil {
		result.Failure = noMode.Error()
	} else {
		result = h.replies(stop, live, m, isNew, turn)
	}
	live.desk.Close()
	turn.Reply = append(turn.Reply, convertParts(result.Parts, live.given)...)
	turn.EngineSession = live.key
	return turn.ends(live, result)
}

// ends puts the end of the engine's reply into the turn and returns the last event.
func (turn *Turn) ends(live *running, result reply.Result) Event {
	turn.EndedByMarshal = result.Stopped && !live.byUser()
	turn.CutOff = turn.EndedByMarshal
	turn.Facts = facts(result, turn.Facts, turn.Model)
	last := Event{Kind: Finished, Facts: turn.Facts}
	switch {
	case result.Stopped:
		last.Stopped, last.EndedByMarshal = true, turn.EndedByMarshal
	case result.Failure != "":
		turn.State, turn.Failure, turn.Button, turn.SignIn = TurnFailed, result.Failure, (*Button)(result.Button), (*SignIn)(result.SignIn)
		turn.Missing, turn.AccountGone, turn.Limited, turn.Held = result.Missing, result.AccountGone, result.Limit != nil, result.Held
		last = Event{Kind: Failed, Text: turn.Failure, Button: turn.Button, SignIn: turn.SignIn, Missing: turn.Missing, AccountGone: turn.AccountGone, Limited: turn.Limited, Held: turn.Held}
	default:
		turn.State = TurnFinished
	}
	return last
}

// reply gets the engine's reply over the conversation's session. turn has what came before it.
func (h *Head) reply(stop context.Context, live *running, m Message, isNew bool, turn *Turn) reply.Result {
	live.key = "" // of the engine before, after a limit
	attempts := 0
prepare:
	attempts++
	policy := h.replay(m.Engine)
	earlier, err := h.earlier(m.Conversation, live.turn, isNew)
	if err != nil {
		return reply.Result{Failure: err.Error()}
	}
	if !h.stillPermitted(live) || !maySend(policy, live, m, earlier, live.continuing) {
		return failed(errHeld)
	}
	live.round.mayTell(policy, live, turn)
	turn.ReplayRevision = policy.Revision
	choice := choiceOf(m, policy)
	origin := originFor(policy, originOf(m, earlier))
	from := h.resume(earlier, origin, m, policy)
	original := earlier
	earlier = toldOnce(historyFor(policy, earlier), m)
	s, err := h.sessions.Get(stop, m.Conversation, choice, m.PermissionMode, from, func(line string) {
		if line != "" {
			live.tell(Event{Kind: Progress, Text: line})
		}
	})
	if stop.Err() != nil {
		return reply.Result{Stopped: true}
	}
	if err != nil {
		return failed(err)
	}
	// Check the lead's mode before sending.
	if modes := h.needs.Engine.Modes; modes != nil {
		now := modes(s.Handle).Now
		if s.Mode == "" {
			s.Mode = now
		} else if now != s.Mode {
			set := h.needs.Engine.SetMode
			if set == nil || set(stop, s.Handle, s.Mode) != nil || modes(s.Handle).Now != s.Mode {
				h.sessions.Drop(m.Conversation)
				return reply.Result{Failure: "The engine did not confirm the requested permission mode, so the message was not sent."}
			}
		}
	}
	if !s.Noted && s.From.Session != "" && h.needs.Engine.Resumed != nil && h.needs.Engine.Resumed(s.Handle) {
		if s.From.Copy {
			s.KnowsFirst = true // but nothing of this conversation
		} else {
			s.Introduced = true
		}
	}
	first := ""
	if origin != nil {
		first, _ = h.titles(origin.Engine, origin.Account, "")
	}
	if s.From.Copy && !s.KnowsFirst && !answered(earlier) { // it would answer without what the user goes on with
		h.sessions.Drop(m.Conversation)
		return reply.Result{Failure: origin.notOpened(first)}
	}
	introducing := !s.Introduced
	goesOn := live.round.text != "" && s == live.spoke // it has the user's message
	known, before := "", ""
	if introducing && h.needs.KnownFor != nil {
		known = introduction(policy, h.needs.KnownFor(m.Conversation, m.Engine))
	}
	var notes []string
	if introducing {
		known = inFront(known, h.previous(policy, m.Conversation, m.Engine))
		whole := true
		told := append(convert(importsFor(policy, m.Before), toReplySaid), said(earlier)...)
		if origin != nil && !s.KnowsFirst {
			told = origin.tell(first, told)
		}
		before, whole = reply.Before(told, contextSize(earlier, m))
		sentence := tookOver(live.from, original, m, whole)
		switch {
		case origin != nil && !s.KnowsFirst:
			sentence = strings.TrimSpace(sentence + " " + origin.unknown(first))
		case origin != nil && !s.Noted:
			sentence = strings.TrimSpace(sentence + " " + origin.goesOn(first))
		}
		if sentence != "" && sentence != live.over { // once in a turn, also after a second try
			live.over = sentence
			notes = append(notes, sentence)
			live.tell(Event{Kind: Note, Text: sentence})
		}
	}
	work := ""
	if h.needs.Work != nil {
		work = policy.Text(h.needs.Work())
	}
	missed := ""
	if !introducing {
		missed = h.missed(SeatLead, earlier)
	}
	rules := ""
	if h.needs.TreeProtocol != nil {
		rules = h.needs.TreeProtocol()
	}
	front := inFront(voice.TreeRules(s.TreeRules, rules), compose.State(s.Told, work), missed, live.repeats(policy, *turn), m.aboutFor(policy), live.round.advice, live.round.text)
	if !introducing && !s.Noted {
		front = inFront(voice.LeadWork, front)
	}
	if !s.Noted && h.needs.Engine.Notes != nil {
		for _, sentence := range h.needs.Engine.Notes(s.Handle) {
			if sentence != "" {
				notes = append(notes, sentence)
				live.tell(Event{Kind: Note, Text: sentence})
			}
		}
	}
	// Opening a session or collecting project history can take time.
	if h.replay(m.Engine).Revision != policy.Revision {
		h.sessions.Drop(m.Conversation)
		if attempts < 3 {
			goto prepare
		}
		return failed(errHeld)
	}
	if omitted := len(original) - len(earlier); introducing && omitted > 0 {
		line := privacyNotice(omitted)
		notes = append(notes, line)
		live.tell(Event{Kind: Note, Text: line})
	}
	s.Noted = true
	live.permit(m.Engine, policy)
	word := firstWord{tell: live.tell}
	// A new session can start numbering questions from the beginning again.
	requests := map[string]string{}
	retire := func(id string, notify bool) {
		if live.desk.Retire(id) && notify {
			live.tell(Event{Kind: Withdrawn, Question: Question{ID: id}})
			h.board.Withdraw(live.turn, id)
		}
	}
	engine := reply.Engine{
		QuestionID: func(raw string) string {
			id := raw
			if _, used := requests[id]; used || !isNew || len(turn.Reply) > 0 || id == "" || strings.HasPrefix(id, "limit-") || strings.HasPrefix(id, live.turn+".") {
				id = live.turn + "." + strconv.Itoa(len(live.asked)+1)
			}
			requests[id] = raw
			return id
		},
		Send: func(ctx context.Context) <-chan reply.Event {
			text, files := voice.Say(front, m.Text), m.Files
			switch {
			case goesOn:
				text, files = live.round.text, nil
				if live.arrived != "" {
					text = inFront(live.repeats(policy, *turn), text)
				}
			case introducing:
				text = voice.Introduce(known, before, front, m.Text)
				s.Introduced = true
			}
			live.round.sent = true
			if !goesOn {
				s.TreeRules, s.Told, live.spoke = rules, work, s
			}
			// Keep the lead's actual mode even when it started in the engine's
			// default. Another session may report a different default later.
			turn.PermissionMode = s.Mode
			live.replies(s.Handle, s.Mode, m, policy.Revision)
			heard := live.silence.Lead.Begin(h.processProbe(s.Handle))
			events := h.needs.Engine.Send(ctx, s.Handle, EngineMessage{ReplayRevision: policy.Revision, Text: text, Files: files})
			word.sent()
			return incoming(ctx, holding(h.reading(s.Handle, events, heard), live.round.hold))
		},
		Cancel: func() error { return h.needs.Engine.Cancel(s.Handle) },
		Added:  live.added,
		SoFar:  func(now reply.Result) { live.leadSoFar(*turn, notes, now) },
		Every:  h.every,
	}
	result := reply.Run(stop, engine, func(ev reply.Event) {
		if ev.Kind == reply.Withdrawn {
			for id, raw := range requests {
				if raw == ev.Question.ID {
					retire(id, true)
				}
			}
			return
		}
		if ev.Kind == reply.ModeChanged {
			live.adding.Lock()
			live.target.PermissionMode, live.mode = ev.Mode, ev.Mode
			live.adding.Unlock()
		}
		if ev.Kind == reply.Asked { // open before it is shown, so that no click is too early
			live.noteAsked(question(ev.Question), live.target)
			raw := requests[ev.Question.ID]
			choices := convert(ev.Question.Choices, func(c reply.Choice) string { return c.ID })
			pass := func(choice string) error { return h.needs.Engine.Answer(s.Handle, raw, choice) }
			live.desk.Open(ev.Question.ID, choices, pass, func() {
				word.pass(fromReply(ev))
				h.board.Ask(live.turn, ev.Question.ID, question(ev.Question))
			})
			return
		}
		word.pass(fromReply(ev))
	})
	live.silence.Lead.End()
	for id := range requests {
		retire(id, live.both || result.Limit != nil || result.AccountGone || result.Missing)
	}
	result.Parts = append(result.Parts, live.replied()...)
	result.Notes = append(notes, result.Notes...)
	if result.Mode != "" {
		s.Mode = result.Mode
	}

	live.key = h.used(h.sessions, m.Conversation, s, result, introducing)
	return result
}

// failed is a message that could not be sent.
func failed(err error) reply.Result {
	result := reply.Result{Failure: err.Error()}
	var left *leftRole
	result.Useless, result.Held = errors.As(err, &left), errors.Is(err, errHeld)
	var failure *Failure
	if errors.As(err, &failure) {
		result.Button, result.SignIn, result.Limit = (*reply.Button)(failure.Button), (*reply.SignIn)(failure.SignIn), (*reply.Limit)(failure.Limit)
		result.Missing, result.AccountGone = failure.Missing, failure.AccountGone
	}
	return result
}

// used notes at a session how a message to it ended, and closes it when it is of no use
// any more. It returns the engine's name of the session, see Engine.Key.
func (h *Head) used(of *session.Keeper, conversation string, s *session.Session, result reply.Result, introducing bool) (key string) {
	// One failed turn may be a passing fault, and a new session would not know
	// what was said. A second in a row means that the session is of no use.
	if result.Failure == "" {
		s.Failures = 0
	} else {
		if result.Limit == nil { // a limit is no fault of the session
			s.Failures++
		}
		s.Told = ""
		s.TreeRules = ""
		if introducing { // the engine may never have read it
			s.Introduced = false
		}
	}
	if s.Introduced && h.needs.Engine.Key != nil {
		key = h.needs.Engine.Key(s.Handle)
	}
	if result.Broken || s.Failures > 1 {
		key = "" // nor is it worth opening again
		of.Drop(conversation)
	}
	return key
}

func (h *Head) keep(conversation string, t Turn) error {
	err := saveTurn(conversation, t, h.book.Keep)
	if err == history.ErrSize {
		return nil
	}
	return err
}

func saveTurn(conversation string, t Turn, write func(string, history.Turn) error) error {
	body, err := json.Marshal(t)
	if err != nil {
		return errors.New(unsavedSentence)
	}
	title := t.Text
	if title == "" && len(t.Files) > 0 {
		title = t.Files[0].Name
	}
	return write(conversation, history.Turn{ID: t.ID, Sent: t.Facts.Sent, Title: title, Body: body})
}

// newID returns an id that sorts by time and is safe as a file name.
func newID() string {
	random := make([]byte, 12)
	_, _ = rand.Read(random) // never fails
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(random)
}
