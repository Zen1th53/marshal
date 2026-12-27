package conversation

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/conversation/pair"
	"github.com/Zen1th53/marshal/internal/conversation/waiting"
)

// Who answers in a conversation: one model, or two of which one leads. What the user
// chooses here counts from the next message on, also while a reply runs, and is saved at
// once; every window hears NewsVoices, and Conversation.GoesOn has it. For a conversation
// that is not there yet, Message.Second does it. The errors are sentences the user can read.

var (
	errNoModel   = errors.New("Choose a model first.")
	errSameModel = errors.New("This model answers here already. Choose another one.")
	errNoTwo     = errors.New("Two models at once are not possible here.")
	errNoChange  = errors.New("This is chosen already.") // never told to the user
)

// chosen is what was chosen for the next message of a conversation.
type chosen struct {
	Lead   Settings `json:"lead"`
	Second *Voice   `json:"second,omitempty"`
	// ModeStays says that Lead works in the permission mode of the last turn, also when the
	// engine or the user changes that one before the next message.
	ModeStays bool `json:"modeStays,omitempty"`
}

func (c *chosen) on(now Settings) Settings {
	next := c.Lead
	if c.ModeStays && next.Engine == now.Engine {
		next.PermissionMode, next.ModeUnknown = now.PermissionMode, now.ModeUnknown
	}
	next.Second = c.Second
	return next
}

// is reports whether a voice is the model that a message goes to.
func (v Voice) is(m Message) bool {
	return v.Engine == m.Engine && v.Account == m.Account && v.Model == m.Model
}

// voicesOf returns what is called whenever a turn was saved. It tells every window when other
// models answer than before: a message named them, or another engine took over in the middle.
// Without it a window would go on naming the ones from before with its next message. No two
// calls may run at once.
func (h *Head) voicesOf(conversation string, isNew bool, t Turn) func(Turn) {
	type voices struct{ lead, second Voice }
	of := func(engine, account, model, effort string, second *Voice) (v voices) {
		v.lead = Voice{Engine: engine, Account: account, Model: model, Effort: effort}
		if second != nil {
			v.second = *second
			v.second.PermissionMode = ""
		}
		return v
	}
	told := of(t.Engine, t.Account, t.Model, t.Effort, t.Second)
	if !isNew {
		if now, err := h.GoesOn(conversation); err == nil {
			told = of(now.Engine, now.Account, now.Model, now.Effort, now.Second)
		}
	}
	return func(t Turn) {
		if now := of(t.Engine, t.Account, t.Model, t.Effort, t.Second); now != told {
			told = now
			h.board.Chosen(conversation)
		}
	}
}

// voice is the lead as a second.
func (s Settings) voice() Voice {
	return Voice{Engine: s.Engine, Account: s.Account, Model: s.Model, Effort: s.Effort, PermissionMode: s.PermissionMode}
}

// keepMode takes over the mode that the same engine had as the lead.
func (v *Voice) keepMode(before *Voice) {
	if before != nil && before.Engine == v.Engine && v.PermissionMode == "" {
		v.PermissionMode = before.PermissionMode
	}
}

// lead is a second as the lead. With the same engine the permission mode stays as the user
// chose it. Another engine gets the one from when it led before, or begins as in a new
// conversation.
func (v Voice) lead(from Settings) Settings {
	to := Settings{Engine: v.Engine, Account: v.Account, Model: v.Model, Effort: v.Effort,
		PermissionMode: v.PermissionMode, ModeUnknown: v.PermissionMode == ""}
	if v.Engine == from.Engine {
		to.PermissionMode, to.ModeUnknown = from.PermissionMode, from.ModeUnknown
	}
	return to
}

// SetVoices is what a window calls when the user chose a model or an effort for an existing
// conversation: lead answers from the next message on, beside second or, when that is nil,
// alone. Every other window hears it as NewsVoices, so that both send the next message to the
// same model, and what waits for the lead from before goes to this one too. The same choice
// once more changes nothing and is no news. An empty Account stays with the engine. An empty
// PermissionMode stays with the same engine; another one begins as Voice.lead says.
func (h *Head) SetVoices(conversation string, lead Voice, second *Voice) error {
	if lead.Engine == "" || second != nil && second.Engine == "" {
		return errNoModel
	}
	if second != nil && !h.canTwo() {
		return errNoTwo
	}
	return h.choose(conversation, func(now Settings) (chosen, error) {
		known := []Voice{now.voice()}
		if now.Second != nil {
			known = append(known, *now.Second)
		}
		whole := func(v Voice) Voice { // the windows name no accounts
			at := slices.IndexFunc(known, func(k Voice) bool { return k.Engine == v.Engine && k.Model == v.Model })
			if at < 0 {
				at = slices.IndexFunc(known, func(k Voice) bool { return k.Engine == v.Engine })
			}
			if at >= 0 {
				v.Account, v.PermissionMode = cmp.Or(v.Account, known[at].Account), cmp.Or(v.PermissionMode, known[at].PermissionMode)
			}
			return v
		}
		explicit := lead.PermissionMode
		to := h.whole(whole(lead)).lead(now)
		if explicit != "" {
			to.PermissionMode, to.ModeUnknown = explicit, false
		}
		next := chosen{Lead: to, ModeStays: to.Engine == now.Engine && to.PermissionMode == now.PermissionMode}
		if second != nil {
			v := h.whole(whole(*second))
			if v.is(Message{Engine: to.Engine, Account: to.Account, Model: to.Model}) {
				return chosen{}, errSameModel
			}
			next.Second = &v
		}
		now.Effort = h.effortOf(now.Engine, now.Model, now.Effort) // it can be from a time when none was named
		if now.Second != nil {
			before := h.whole(*now.Second)
			now.Second = &before
		}
		same := to
		same.Second = now.Second
		if same == now && (next.Second == nil) == (now.Second == nil) && (next.Second == nil || *next.Second == *now.Second) {
			return chosen{}, errNoChange
		}
		return next, nil
	})
}

// choose changes who answers from the next message on.
func (h *Head) choose(conversation string, change func(now Settings) (chosen, error)) error {
	h.choosing.Lock()
	defer h.choosing.Unlock()
	now, err := h.GoesOn(conversation)
	if err != nil {
		return err
	}
	next, err := change(now)
	if err == errNoChange {
		return nil
	}
	if err != nil {
		return err
	}
	if v := next.Second; v != nil && (now.Second == nil || !v.is(Message{Engine: now.Second.Engine, Account: now.Second.Account, Model: now.Second.Model})) {
		if a := h.Advising(v.Engine); !a.Possible {
			return errors.New(a.Text)
		}
	}
	err = h.book.ChangeGoesOn(conversation, func(kept json.RawMessage) (json.RawMessage, error) {
		var with carried
		if len(kept) > 0 && json.Unmarshal(kept, &with) != nil {
			return nil, errors.New("The saved model choices could not be read.")
		}
		if len(kept) > 0 && with.Chosen == nil { // a copy in which nothing was said yet
			with.Settings = next.on(with.Settings)
			return json.Marshal(with)
		}
		return json.Marshal(carried{Chosen: &next})
	})
	if err != nil {
		return err
	}
	queueErr := h.leaveOpen(conversation, now, next.on(now))
	if queueErr != nil {
		_ = h.line.Hold(conversation, true)
	}
	h.leaves(conversation, now, next.on(now))
	h.board.Chosen(conversation)
	h.mu.Lock()
	live := h.running[conversation]
	if live != nil {
		live.chose = true
	}
	h.mu.Unlock()
	if live == nil { // otherwise the end of the turn does it
		h.dropSecond(conversation)
		h.prepareOld(Message{Conversation: conversation})
	}
	if queueErr != nil {
		return errors.New("The model choice was saved, but the waiting messages could not be updated. Check them before continuing.")
	}
	return nil
}

// leaveOpen lets the messages that wait go to who was chosen last: a window names the
// models with each message, and named those from before. With the same engine a message keeps
// the permission mode that it was written with.
func (h *Head) leaveOpen(conversation string, before, lead Settings) error {
	leadVoice := lead.voice()
	return h.line.EditAll(conversation, func(item *waiting.Item) {
		w := read(item.Body)
		if w.WithAnswer {
			return
		}
		if w.Who == SeatSecond {
			if w.Second == nil {
				w.Second = before.Second
			}
			switch {
			case sameRecipient(w.Second, lead.Second):
				// The adviser is still here.
			case lead.Second == nil && sameRecipient(w.Second, before.Second) && sameRecipient(w.Second, &leadVoice):
				// The user explicitly chose this adviser to continue alone.
				w.Who = ""
			default:
				item.Held = true
			}
		}
		if w.Who != SeatSecond {
			w.Second = nil
		}
		if w.Engine == before.Engine && (w.Model == "" || w.Model == before.Model) {
			w.Account, w.Model, w.Effort = "", "", ""
			if lead.Engine != before.Engine {
				w.Engine, w.PermissionMode = "", ""
			}
		}
		changed, err := json.Marshal(w)
		if err != nil {
			return
		}
		item.Body = changed
	})
}

// dropSecond closes the session of the second where there is no second any more. No turn
// may use it.
func (h *Head) dropSecond(conversation string) {
	if !h.seconds.Has(conversation) {
		return
	}
	if now, err := h.GoesOn(conversation); err != nil || now.Second == nil {
		h.closeSecond(conversation)
	}
}

// closeSecond closes the session of the second, also one that is just being made ready.
func (h *Head) closeSecond(conversation string) {
	h.seconds.Unprepare(conversation)
	h.seconds.Drop(conversation)
}

func sameRecipient(a, b *Voice) bool {
	return a != nil && b != nil && a.Engine == b.Engine && a.Account == b.Account && a.Model == b.Model
}

// seated settles who answers a message beside its lead.
func (h *Head) seated(m Message, isNew bool) (Message, error) {
	var before Settings
	if !isNew {
		var err error
		if before, err = h.GoesOn(m.Conversation); err != nil {
			return m, err
		}
	}
	if m.Second == nil {
		m.Second = before.Second
	}
	if m.Second != nil {
		own := h.whole(*m.Second)
		m.Second = &own
	}
	if m.Second != nil && m.Second.is(m) { // it leads now, so the one from before advises
		if m.Who == SeatSecond {
			return m, errors.New("The second model for this message is now the lead.")
		}
		m.Second = nil
		if was := before.voice(); was.Engine != "" && !was.is(m) {
			m.Second = &was
		}
	}
	if m.Second != nil {
		m.Second.keepMode(before.Second)
	}
	if m.Second == nil || m.Second.Engine == "" {
		if m.Who == SeatSecond {
			return m, errors.New("Choose a second model before sending this message.")
		}
		m.Second, m.Who = nil, ""
	}
	if m.Who != SeatLead && m.Who != SeatSecond {
		m.Who = ""
	}
	return m, nil
}

// StopOne stops the reply of one of two models, and the other one goes on. Of the last
// one that still runs it is Stop.
func (h *Head) StopOne(conversation string, who Seat) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if live := h.running[conversation]; live != nil {
		h.stopOneLocked(live, who, true)
	}
}

// StopOneTurn stops a model only in the displayed turn. It returns false if
// the turn or the requested voice has ended. An empty seat stops the whole turn.
func (h *Head) StopOneTurn(conversation, turn string, who Seat) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	live := h.running[conversation]
	if live == nil || live.turn != turn {
		return false
	}
	return h.stopOneLocked(live, who, false)
}

// StopOne also accepts a stop before any voice has started.
func (h *Head) stopOneLocked(live *running, who Seat, allowUnstarted bool) bool {
	live.mu.Lock()
	stop, left := live.stops[who], len(live.stops)
	if stop != nil && left > 1 {
		live.halted[who] = true
	}
	live.mu.Unlock()
	switch {
	case who == "", allowUnstarted && left == 0:
		h.stopLocked(live)
	case stop == nil:
		return false
	case left == 1:
		h.stopLocked(live)
	default:
		stop()
	}
	return true
}

// Advising is what the user should know before a model becomes the second.
type Advising struct {
	// Possible is false when the engine has no permission mode in which it only reads and
	// plans, or when nothing but the model's own word holds it there. SetVoices then refuses
	// it with Text, and as the second of a message it gets nothing.
	Possible bool
	// Text is a plain sentence that says why it is not possible, and "" when it is.
	Text string
}

// canTwo reports whether it can be known what an engine does as the second.
func (h *Head) canTwo() bool { return h.needs.Engine.Modes != nil && h.needs.Engine.Reads != nil }

// Advising tells it of an engine. It opens nothing, so a window can ask while it draws.
func (h *Head) Advising(engine string) Advising {
	if !h.canTwo() {
		return Advising{Text: errNoTwo.Error()}
	}
	title, _ := h.titles(engine, "", "")
	of := h.needs.Engine.Reads(engine)
	_, reads := least(of.Modes)
	switch {
	case len(of.Modes) > 0 && !reads:
		return Advising{Text: pair.Unfit(title)}
	case !of.Holds:
		return Advising{Text: pair.Loose(title)}
	}
	return Advising{Possible: true}
}

func least(modes []Mode) (id string, ok bool) {
	return pair.Least(convert(modes, func(m Mode) pair.Mode { return pair.Mode(m) }))
}

// toldOnce takes out of the earlier turns what the second said last when a message to the
// lead alone ends with it. A window that lets the lead act on a reply sends it so.
func toldOnce(earlier []Turn, m Message) []Turn {
	if m.Who != SeatLead {
		return earlier
	}
	for n, t := range slices.Backward(earlier) {
		if t.SecondReply == nil {
			continue
		}
		if holds(m.Text, t.SecondReply.Reply) {
			r := *t.SecondReply
			r.Reply = []Part{{Text: pair.InMessage}}
			earlier = slices.Clone(earlier)
			earlier[n].SecondReply = &r
		}
		break
	}
	return earlier
}

// holds reports whether a message ends with the whole text of a reply, whatever the spaces
// between the words are.
func holds(message string, reply []Part) bool {
	plain := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	var all []string
	for _, p := range reply {
		all = append(all, p.Text)
	}
	said := plain(strings.Join(all, " "))
	return said != "" && strings.HasSuffix(" "+plain(message), " "+said)
}

// missed is what was said since a model answered last, or "" when that is nothing new to
// it. earlier are the turns before the present one, for the lead after toldOnce.
func (h *Head) missed(who Seat, earlier []Turn) string {
	last := len(earlier) - 1
	for last > 0 && !earlier[last].heardBy(who) {
		last--
	}
	var all []pair.Turn
	for n := max(last, 0); n < len(earlier); n++ {
		t := earlier[n]
		one := pair.Turn{User: toSaid(Turn{Text: t.Text, Files: t.Files, About: t.About}).User}
		if t.heardBy(who) {
			one.User = ""
		}
		if who == SeatSecond {
			one.Reply, one.Other = spoken(t.Reply), pair.Model{Engine: t.Facts.Engine, Name: t.Facts.Model}
		} else if t.SecondReply != nil {
			one.Reply, one.Other = spoken(t.SecondReply.Reply), t.SecondReply.model()
			if one.User == "" && one.Reply == pair.InMessage {
				continue
			}
		}
		if one.Reply != "" {
			all = append(all, one)
		}
	}
	return pair.Missed(all, who == SeatLead)
}

// heardBy reports whether one of the two surely knows the message of a turn.
func (t Turn) heardBy(who Seat) bool {
	state := t.State
	if who == SeatSecond {
		if t.SecondReply == nil {
			return false
		}
		state = t.SecondReply.State
	} else if t.Who == SeatSecond {
		return false
	}
	return state == TurnFinished || state == TurnStopped
}

// unanswered is whom a message that was cut off is sent to once more.
func (t Turn) unanswered() Seat {
	switch {
	case t.Who != "" || t.SecondReply == nil:
		return t.Who
	case t.secondCutOff():
		return SeatSecond
	case !t.SecondReply.CutOff:
		return SeatLead
	}
	return ""
}

func (r SecondReply) model() pair.Model {
	return pair.Model{Engine: r.Facts.Engine, Name: r.Facts.Model}
}
