package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/compose"
	"github.com/Zen1th53/marshal/internal/conversation/reply"
	"github.com/Zen1th53/marshal/internal/conversation/voice"
	"github.com/Zen1th53/marshal/internal/conversation/waiting"
)

// Messages that the user writes while the Marshal answers. They wait in order,
// also over a restart, and go out one after the other. The errors of these
// functions are sentences the user can read.

var (
	errEmpty   = errors.New("A message needs text or a file.")
	errNotAdds = errors.New("This message cannot join the current reply. It is first in the queue.")
	errPending = errors.New("The message could not be saved for delivery, so it is held.")
	// ErrUnconfirmed is returned by Engine.Add when delivery is uncertain.
	ErrUnconfirmed = errors.New("It is not known whether the engine got this message. It is held, and goes out only when you send it.")
	errUnsaved     = errors.New("Your answer was given, but what you wrote with it could not be saved.")
)

// Waiting is a message that waits for its turn.
type Waiting struct {
	ID    string // becomes Turn.ID when it is sent
	Text  string
	Files []File
	// Held says that it goes out only after a click: Head.GoOn or Head.SendNow. So
	// it is after Stop, after a reply that failed and after a restart.
	Held bool

	AboutName string // as in Message
	Who       Seat   // as in Message
	Discuss   bool   // as in Message
}

// written is what is kept of a waiting message.
type written struct {
	QueuedAt       time.Time `json:"queuedAt,omitzero"`
	Sources        []string  `json:"sources,omitempty"`
	Text           string    `json:"text"`
	Files          []File    `json:"files,omitempty"`
	Engine         string    `json:"engine,omitempty"`
	Model          string    `json:"model,omitempty"`
	Effort         string    `json:"effort,omitempty"`
	PermissionMode string    `json:"permissionMode,omitempty"`
	About          string    `json:"about,omitempty"`
	AboutName      string    `json:"aboutName,omitempty"`
	Account        string    `json:"account,omitempty"`
	WithAnswer     bool      `json:"withAnswer,omitempty"`
	RetryOf        string    `json:"retryOf,omitempty"`
	Again          bool      `json:"again,omitempty"`
	Second         *Voice    `json:"second,omitempty"`
	Who            Seat      `json:"who,omitempty"`
	Discuss        bool      `json:"discuss,omitempty"`
}

func (h *Head) newLine(store Store) *waiting.Line {
	return waiting.New(waiting.Store{
		Save: func(kind, key string, at time.Time, data []byte) error {
			return store.Save(Record{Kind: kind, Key: key, Time: at, Data: data})
		},
		Load: func(kind, key string) ([]byte, bool, error) {
			r, found, err := store.Load(kind, key)
			return r.Data, found, err
		},
		Delete: store.Delete,
	}, h.sent, h.board.Waits)
}

// A waiting message can become a turn of its own or part of another turn.
func (h *Head) sent(conversation string, item waiting.Item) (bool, error) {
	var w written
	if json.Unmarshal(item.Body, &w) != nil || strings.TrimSpace(w.Text) == "" && len(w.Files) == 0 || w.Who != "" && w.Who != SeatLead && w.Who != SeatSecond {
		return false, errEmpty
	}
	id := item.ID
	if item.Turn != "" {
		id = item.Turn
	}
	body, err := h.book.Body(conversation, id)
	if err != nil {
		return false, err
	}
	if body == nil {
		if w.RetryOf == "" {
			return false, nil
		}
		// The retry is committed only when the interrupted turn names it.
		original, err := h.book.Body(conversation, w.RetryOf)
		if err != nil {
			return false, err
		}
		var cut Turn
		if json.Unmarshal(original, &cut) != nil || cut.ID != w.RetryOf {
			return false, errors.New("The interrupted message could not be read.")
		}
		return cut.Retry != item.ID, nil
	}
	var turn Turn
	if json.Unmarshal(body, &turn) != nil || turn.ID != id {
		return false, errors.New("The saved message could not be read.")
	}
	if item.Turn == "" {
		return true, nil
	}
	return slices.ContainsFunc(turn.Reply, func(p Part) bool { return p.Added != nil && p.Added.ID == item.ID }), nil
}

// Queue takes a message that waits until the running turn and the messages
// before it are done. When nothing runs it goes out at once. No stream comes
// back: Watch tells when its turn starts, Follow has the reply, and Turn.ID is
// the id that is returned. Conversation has to be set.
func (h *Head) Queue(m Message) (id string, err error) {
	ready, send := compose.Ready(compose.Message{Text: m.Text, Files: convert(m.Files, toComposeFile)})
	if !send {
		return "", errEmpty
	}
	h.mu.Lock()
	live, closed := h.running[m.Conversation], h.closed
	h.mu.Unlock()
	if closed {
		return "", errors.New(closingSentence)
	}
	// A new queue needs a durable heading so it can be found after restart.
	if live != nil {
		<-live.ready
	}
	h.choosing.Lock()
	id, err = h.queueReady(m, ready)
	h.choosing.Unlock()
	if err == nil {
		h.next(m.Conversation)
	}
	return id, err
}

func (h *Head) queueReady(m Message, ready compose.Message) (string, error) {
	h.mu.Lock()
	deleting := h.deleting[m.Conversation]
	h.mu.Unlock()
	if deleting {
		return "", errors.New("This conversation is being deleted.")
	}
	if err := h.book.Has(m.Conversation); err != nil {
		return "", err
	}
	m.Text, m.Files = ready.Text, convert(ready.Files, fromComposeFile)
	m = h.heard(m)
	if m.Who == SeatSecond {
		if now, err := h.GoesOn(m.Conversation); err == nil && now.Second != nil {
			if m.Second == nil {
				m.Second = now.Second
			} else if m.Second.Account == "" && m.Second.Engine == now.Second.Engine && m.Second.Model == now.Second.Model {
				second := *m.Second
				second.Account = now.Second.Account
				m.Second = &second
			}
		}
	}
	return h.wait(m, false, false)
}

func (h *Head) wait(m Message, first, again bool) (id string, err error) {
	return h.enqueue(m, first, written{Again: again})
}

func (h *Head) enqueue(m Message, first bool, flags written) (string, error) {
	if err := h.linkSources(&m); err != nil {
		return "", err
	}
	body, err := json.Marshal(written{QueuedAt: time.Now(), Sources: m.Sources, RetryOf: flags.RetryOf, WithAnswer: flags.WithAnswer,
		Text: m.Text, Files: m.Files, Engine: m.Engine, Model: m.Model, Effort: m.Effort,
		PermissionMode: m.PermissionMode, About: m.About, AboutName: m.AboutName, Account: m.Account, Again: flags.Again,
		Second: m.Second, Who: m.Who, Discuss: m.Discuss,
	})
	if err != nil {
		return "", err
	}
	id := newID()
	return id, h.line.Add(m.Conversation, waiting.Item{ID: id, Body: body}, first)
}

// Waiting returns the messages that wait in a conversation, in order. NewsWaiting
// tells when they change.
func (h *Head) Waiting(conversation string) ([]Waiting, error) {
	items, err := h.line.List(conversation)
	return convert(items, func(i waiting.Item) Waiting {
		w := read(i.Body)
		return Waiting{ID: i.ID, Held: i.Held, Text: w.Text, Files: w.Files, AboutName: w.AboutName, Who: w.Who, Discuss: w.Discuss}
	}), err
}

func read(body json.RawMessage) (w written) {
	_ = json.Unmarshal(body, &w) // it was written here
	return w
}

// EditWaiting changes the text only if it still matches what the editor opened.
func (h *Head) EditWaiting(conversation, id, original, text string) error {
	return h.line.Edit(conversation, id, func(body json.RawMessage) (json.RawMessage, error) {
		w := read(body)
		if w.Text != original {
			return nil, errors.New("This message changed in another window. Your edit was not saved.")
		}
		if w.Text = strings.TrimSpace(text); w.Text == "" && len(w.Files) == 0 {
			return nil, errEmpty
		}
		return json.Marshal(w)
	})
}

// MoveWaiting puts a waiting message in front of another one, or at the end when
// before is empty.
func (h *Head) MoveWaiting(conversation, id, before string) error {
	return h.line.Move(conversation, id, before)
}

// RemoveWaiting takes a waiting message back.
func (h *Head) RemoveWaiting(conversation, id string) error { return h.line.Remove(conversation, id) }

// GoOn lets the held messages of a conversation go out in their order.
func (h *Head) GoOn(conversation string) error {
	if err := h.line.Hold(conversation, false); err != nil {
		return err
	}
	h.next(conversation)
	return nil
}

// SendNow sends one waiting message before the others, also a held one. It is
// added to the running turn where the engine takes that, see Engine.Add.
// Otherwise it becomes the first that goes out, and the error says so: the
// engine is never interrupted for it.
func (h *Head) SendNow(conversation, id string) error {
	if id == "" {
		return waiting.ErrGone
	}
	h.sending.Lock()
	defer h.sending.Unlock()
	h.mu.Lock()
	live := h.running[conversation]
	h.mu.Unlock()
	if live == nil {
		sent, err := h.send(conversation, id)
		if err == nil && !sent {
			err = waiting.ErrGone
		}
		return err
	}
	item, taken, err := h.line.Take(conversation, id)
	if err != nil {
		return err
	}
	if !taken {
		return waiting.ErrGone
	}
	switch err := h.add(live, item.ID, read(item.Body)); err {
	case nil:
		return nil
	case ErrUnconfirmed, errPending:
		h.line.Back(conversation, true)
		return err
	}
	h.line.Back(conversation, live.byUser())
	items, err := h.line.List(conversation)
	if err != nil {
		return err
	}
	if len(items) > 0 && items[0].ID != id {
		if err := h.line.Move(conversation, id, items[0].ID); err != nil {
			return err
		}
	}
	return errNotAdds
}

// add adds a message to the running turn. The error is errNotAdds when the engine
// does not have it, and ErrUnconfirmed when that is not known.
func (h *Head) add(live *running, id string, w written) error {
	live.adding.Lock()
	defer live.adding.Unlock()
	if h.needs.Engine.Add == nil || live.handle == nil || len(live.added) == cap(live.added) {
		return errNotAdds
	}
	if !h.matches(live, w) {
		return errNotAdds
	}
	p := h.replay(live.target.Engine)
	if p.Revision == "" || p.Revision != live.revision || len(w.Sources) != 0 {
		return errNotAdds
	}
	if h.line.Mark(live.conversation, live.turn) != nil {
		return errPending
	}
	if live.byUser() {
		return errNotAdds
	}
	ctx, end := context.WithTimeout(context.Background(), h.patience)
	defer end()
	if err := h.needs.Engine.Add(ctx, live.handle, EngineMessage{ReplayRevision: p.Revision, Text: voice.Say(w.message(live.conversation).aboutFor(p), w.Text), Files: w.Files}); err != nil {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, ErrUnconfirmed) {
			return ErrUnconfirmed
		}
		return errNotAdds
	}
	h.line.Added(live.conversation)
	live.added <- reply.Addition{ID: id, Text: w.Text, Files: convert(w.Files, func(f File) reply.File { return reply.File(f) })}
	return nil
}

// next sends the first message that waits, when nothing runs.
func (h *Head) next(conversation string) {
	h.sending.Lock()
	defer h.sending.Unlock()
	h.mu.Lock()
	busy := h.closed || h.deleting[conversation] || h.running[conversation] != nil
	h.mu.Unlock()
	if !busy {
		_, _ = h.send(conversation, "") // it still waits when this fails
	}
}

// send starts the turn of a waiting message, the first when id is empty. The
// caller holds sending.
func (h *Head) send(conversation, id string) (sent bool, err error) {
	item, taken, err := h.line.Take(conversation, id)
	if !taken {
		return false, err
	}
	w := read(item.Body)
	// No window waits for this turn, so none can end it by going away.
	stop, end := context.WithCancel(context.Background())
	live := newRunning(item.ID, conversation, end)
	live.queued, live.again, live.queuedAt = true, w.Again, w.QueuedAt
	if w.Again && len(w.Sources) == 0 {
		w.Sources = []string{w.RetryOf}
	}
	live.tell(Event{Kind: Progress, Text: sendingLine})
	if refusal := h.begin(conversation, live); refusal != "" {
		end()
		h.line.Back(conversation, item.Held)
		return false, errors.New(refusal)
	}
	go h.run(stop, live, w.message(conversation), false)
	return true, nil
}

func (w written) message(conversation string) Message {
	return Message{
		Conversation: conversation, Sources: w.Sources, Text: w.Text, Files: w.Files, Engine: w.Engine, Model: w.Model, Effort: w.Effort,
		PermissionMode: w.PermissionMode, About: w.About, AboutName: w.AboutName, Account: w.Account,
		Second: w.Second, Who: w.Who, Discuss: w.Discuss,
	}
}

// Only a message for this lead alone can join its reply. Resolve omitted
// settings just as an independent turn would, including changes in another window.
func (h *Head) matches(live *running, w written) bool {
	if w.Again || w.Who == SeatSecond || live.paired && w.Who != SeatLead {
		return false
	}
	m, noMode, err := h.settle(w.message(live.conversation), false)
	if err != nil || noMode != nil {
		return false
	}
	m, err = h.seated(m, false)
	if err != nil || m.Second != nil && m.Who != SeatLead {
		return false
	}
	target := live.target
	if m.Engine != target.Engine || m.Account != target.Account ||
		m.Model == "" && target.Model != "" || m.Effort == "" && target.Effort != "" ||
		m.PermissionMode != target.PermissionMode {
		return false
	}
	if chosen := h.needs.Engine.Chosen; chosen != nil {
		target.Model, target.Effort = chosen(live.handle)
	} else if m.Model != "" || m.Effort != "" {
		return false
	}
	// A default mode can change silently too. Never switch modes during a reply.
	if live.mode != "" {
		modes := h.needs.Engine.Modes
		if modes == nil || modes(live.handle).Now != live.mode {
			return false
		}
	}
	return (m.Model == "" || m.Model == target.Model) &&
		(m.Effort == "" || m.Effort == target.Effort)
}

// holdAfter holds what waits when a turn did not end well: it would most likely
// meet the same fault, or the user wanted a stop.
func (h *Head) holdAfter(live *running, last Event) {
	if live.queued && !live.kept {
		h.line.Back(live.conversation, true)
		if h.needs.Tell != nil && last.Kind == Failed {
			h.needs.Tell(last.Text)
		}
	}
	if last.Kind == Failed && !live.free && !live.holds || last.EndedByMarshal {
		_ = h.line.Hold(live.conversation, true)
	}
}

// holdWaiting is holdAfter at the moment when the windows are about to hear of the failure,
// which can be long before the turn is over: another model still answers, or the turn is being
// saved. What the user writes from then on is written with the failure in mind, so it goes out
// in its turn.
func (h *Head) holdWaiting(live *running) {
	if !live.free && h.line.Hold(live.conversation, true) == nil {
		live.holds = true
	}
}

// AnswerWith is Answer with words of the user, such as why not. No engine takes
// words with an answer, so they are a message of their own: added to the running
// turn where the engine takes that, and otherwise the first that goes out after
// it. They are saved at once.
func (h *Head) AnswerWith(conversation, question, choice, words string) error {
	words = strings.TrimSpace(words)
	h.mu.Lock()
	live := h.running[conversation]
	h.mu.Unlock()
	if err := h.answer(conversation, question, choice, words); err != nil || words == "" || live == nil {
		return err
	}
	live.mu.Lock()
	q, fromEngine := live.asked[question]
	live.mu.Unlock()
	if !fromEngine {
		return nil
	}
	label := choice
	if n := slices.IndexFunc(q.Choices, func(c Choice) bool { return c.ID == choice }); n >= 0 {
		label = q.Choices[n].Label
	}
	target := q.target
	id, err := h.enqueue(Message{Conversation: conversation, Text: words, Who: SeatLead,
		Engine: target.Engine, Model: target.Model, Account: target.Account, Effort: target.Effort, PermissionMode: target.PermissionMode,
		About: "[The user chose \"" + label + "\" for the question below and wrote the message with that answer.]\n" + shortened(q.Text)}, true, written{WithAnswer: true})
	if err != nil {
		return errUnsaved
	}
	if h.needs.Engine.Add != nil {
		if err := h.SendNow(conversation, id); errors.Is(err, ErrUnconfirmed) || errors.Is(err, errPending) {
			return err
		} // after any other it waits, first in the line
	}
	h.next(conversation)
	return nil
}

func shortened(text string) string {
	const most = 1000
	if all := []rune(text); len(all) > most {
		return string(all[:most]) + "…"
	}
	return text
}
