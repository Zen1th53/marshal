package conversation

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/conversation/pair"
)

// Who answers in a conversation: one model, or two of which one leads. What the user
// chooses here counts from the next message on, also while a reply runs, and is saved at
// once; every window hears NewsVoices, and Conversation.GoesOn has it. For a conversation
// that is not there yet, Message.Second does it. The errors are sentences the user can read.

var (
	errNoModel   = errors.New("Choose a model first.")
	errSameModel = errors.New("This model answers here already. Choose another one.")
	errNoSecond  = errors.New("Only one model answers here now.")
	errNoTwo     = errors.New("Two models at once are not possible here.")
	errNoChange  = errors.New("This is chosen already.") // never told to the user
	errNoAdvice  = errors.New("There is nothing in this reply to act on.")
)

// chosen is what was chosen for the next message of a conversation.
type chosen struct {
	Lead   *Settings `json:"lead,omitempty"` // nil when the lead stays
	Second *Voice    `json:"second,omitempty"`
	// ModeStays says that Lead works in the permission mode of the last turn, also when the
	// engine or the user changes that one before the next message.
	ModeStays bool `json:"modeStays,omitempty"`
}

func (c *chosen) on(now Settings) Settings {
	if c.Lead != nil {
		lead := *c.Lead
		if c.ModeStays && lead.Engine == now.Engine {
			lead.PermissionMode, lead.ModeUnknown = now.PermissionMode, now.ModeUnknown
		}
		now = lead
	}
	now.Second = c.Second
	return now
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
		if c, err := h.Open(conversation); err == nil {
			now := c.GoesOn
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
		PermissionMode: v.PermissionMode, ModeUnknown: v.PermissionMode == "", FileChanges: from.FileChanges}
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
	if second != nil && h.needs.Engine.Modes == nil {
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
		next := chosen{Lead: &to, ModeStays: to.Engine == now.Engine && to.PermissionMode == now.PermissionMode}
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

// SetSecond lets a second model answer beside the present one, which is the lead then, or
// puts another one in the place of the second.
func (h *Head) SetSecond(conversation string, v Voice) error {
	if h.needs.Engine.Modes == nil {
		return errNoTwo
	}
	if v.Engine == "" {
		return errNoModel
	}
	return h.choose(conversation, func(now Settings) (chosen, error) {
		if v.is(Message{Engine: now.Engine, Account: now.Account, Model: now.Model}) {
			return chosen{}, errSameModel
		}
		v.keepMode(now.Second)
		v = h.whole(v)
		return chosen{Second: &v}, nil
	})
}

// RemoveSecond lets the lead answer alone.
func (h *Head) RemoveSecond(conversation string) error {
	return h.choose(conversation, func(Settings) (chosen, error) { return chosen{}, nil })
}

// Swap makes the second the lead and the lead the second. The permission
// mode stays with the same engine. Another one works in the mode that it had when it led
// before, or in the one that new conversations begin in with it.
func (h *Head) Swap(conversation string) error {
	return h.choose(conversation, func(now Settings) (chosen, error) {
		if now.Second == nil {
			return chosen{}, errNoSecond
		}
		lead, second := now.Second.lead(now), now.voice()
		return chosen{Lead: &lead, Second: &second}, nil
	})
}

// GoOnWithOne lets only one of the two answer from now on, such as after the other one
// fell silent. It is the lead then, and so the Marshal.
func (h *Head) GoOnWithOne(conversation string, keep Seat) error {
	if keep != SeatSecond {
		return h.RemoveSecond(conversation)
	}
	return h.choose(conversation, func(now Settings) (chosen, error) {
		if now.Second == nil {
			return chosen{}, errNoSecond
		}
		lead := now.Second.lead(now)
		return chosen{Lead: &lead}, nil
	})
}

// choose changes who answers from the next message on.
func (h *Head) choose(conversation string, change func(now Settings) (chosen, error)) error {
	h.choosing.Lock()
	defer h.choosing.Unlock()
	c, err := h.Open(conversation)
	if err != nil {
		return err
	}
	next, err := change(c.GoesOn)
	if err == errNoChange {
		return nil
	}
	if err != nil {
		return err
	}
	if v := next.Second; v != nil && (c.GoesOn.Second == nil || !v.is(Message{Engine: c.GoesOn.Second.Engine, Account: c.GoesOn.Second.Account, Model: c.GoesOn.Second.Model})) {
		if a := h.Advising(v.Engine); !a.Possible {
			return errors.New(a.Text)
		}
	}
	lead := next.Lead // nil when it stays
	err = h.book.ChangeGoesOn(conversation, func(kept json.RawMessage) (json.RawMessage, error) {
		var with carried
		if len(kept) > 0 && json.Unmarshal(kept, &with) != nil {
			with = carried{}
		}
		if len(kept) > 0 && with.Chosen == nil { // a copy in which nothing was said yet
			with.Settings = next.on(with.Settings)
			return json.Marshal(with)
		}
		if next.Lead == nil && with.Chosen != nil { // one that was chosen before stays
			next.Lead, next.ModeStays = with.Chosen.Lead, with.Chosen.ModeStays
		}
		return json.Marshal(carried{Chosen: &next})
	})
	if err != nil {
		return err
	}
	h.leaveOpen(conversation, c.GoesOn, lead)
	h.board.Chosen(conversation)
	h.mu.Lock()
	live := h.running[conversation]
	if live != nil && lead != nil {
		live.chose = true
	}
	h.mu.Unlock()
	if live == nil { // otherwise the end of the turn does it
		h.dropSecond(conversation)
		if lead != nil {
			h.prepareOld(Message{Conversation: conversation})
		}
	}
	return nil
}

// leaveOpen lets the messages that wait go to who was chosen last: a window names the
// models with each message, and named those from before. With the same engine a message keeps
// the permission mode that it was written with.
func (h *Head) leaveOpen(conversation string, before Settings, lead *Settings) {
	_ = h.line.EditAll(conversation, func(body json.RawMessage) json.RawMessage {
		w := read(body)
		w.Second = nil
		if lead != nil && w.Engine == before.Engine && (w.Model == "" || w.Model == before.Model) {
			w.Account, w.Model, w.Effort = "", "", ""
			if lead.Engine != before.Engine {
				w.Engine, w.PermissionMode = "", ""
			}
		}
		changed, err := json.Marshal(w)
		if err != nil {
			return body
		}
		return changed
	})
}

// dropSecond closes the session of the second where there is no second any more. No turn
// may use it.
func (h *Head) dropSecond(conversation string) {
	if !h.seconds.Has(conversation) {
		return
	}
	if c, err := h.Open(conversation); err != nil || c.GoesOn.Second == nil {
		h.seconds.Drop(conversation)
	}
}

// seated settles who answers a message beside its lead.
func (h *Head) seated(m Message, isNew bool) (Message, error) {
	var before Settings
	if !isNew {
		c, err := h.Open(m.Conversation)
		if err != nil {
			return m, err
		}
		before = c.GoesOn
	}
	if m.Second == nil {
		m.Second = before.Second
	}
	if m.Second != nil && m.Second.is(m) { // it leads now, so the one from before advises
		m.Second = nil
		if was := before.voice(); was.Engine != "" && !was.is(m) {
			m.Second = &was
		}
	}
	if m.Second != nil {
		own := h.whole(*m.Second)
		own.keepMode(before.Second)
		m.Second = &own
	}
	if m.Second == nil || m.Second.Engine == "" {
		m.Second, m.Who = nil, ""
	}
	if m.Who != SeatLead && m.Who != SeatSecond {
		m.Who = ""
	}
	return m, nil
}

// LetLeadAct sends what the second said in a turn to the lead as the next message, before
// all that waits, and returns the id of the turn that it becomes. It goes out at once
// when nothing runs. A second click, while the first one waits or runs, sends nothing more.
func (h *Head) LetLeadAct(conversation, turn string) (id string, err error) {
	h.choosing.Lock()
	defer h.choosing.Unlock()
	h.mu.Lock()
	live := h.running[conversation]
	h.mu.Unlock()
	if live != nil && live.actsOn == turn && turn != "" {
		return live.turn, nil
	}
	waits, err := h.line.List(conversation)
	if err != nil {
		return "", err
	}
	for _, i := range waits {
		if read(i.Body).ActsOn == turn && turn != "" {
			if i.Held && live == nil { // it waits for a click, and this is one
				return i.ID, h.SendNow(conversation, i.ID)
			}
			return i.ID, nil
		}
	}
	c, err := h.Open(conversation)
	if err != nil {
		return "", err
	}
	for _, t := range c.Turns {
		if t.ID != turn || t.SecondReply == nil {
			continue
		}
		said := spoken(t.SecondReply.Reply)
		if said == "" {
			break
		}
		who := t.SecondReply.model()
		id, err = h.wait(Message{
			Conversation: conversation, Who: SeatLead, actsOn: turn,
			About: pair.ActOn(who, said), AboutName: "What " + who.Whole() + " said",
		}, true, false)
		if err != nil {
			return "", err
		}
		h.next(conversation)
		return id, nil
	}
	return "", errNoAdvice
}

// StopOne stops the reply of one of two models, and the other one goes on. Of the last
// one that still runs it is Stop.
func (h *Head) StopOne(conversation string, who Seat) {
	h.mu.Lock()
	live := h.running[conversation]
	h.mu.Unlock()
	if live == nil {
		return
	}
	live.mu.Lock()
	stop, left := live.stops[who], len(live.stops)
	if stop != nil && left > 1 {
		live.halted[who] = true
	}
	live.mu.Unlock()
	switch {
	case who == "":
		h.Stop(conversation)
	case left < 2 && (stop != nil || left == 0):
		h.Stop(conversation)
	case stop != nil:
		stop()
	}
}

// Advising is what the user should know before a model becomes the second.
type Advising struct {
	// Possible is false when the engine has no permission mode in which it only reads and
	// plans, or when nothing but the model's own word holds it there. SetSecond, SetVoices
	// and Swap then refuse it with Text, and as the second of a message it gets nothing.
	Possible bool
	// Text is what to show before the model is added, in plain sentences: why it is not
	// possible, or that it is not certain that the engine changes nothing. "" is nothing to say.
	Text string
}

// Advising tells it of an engine. It opens nothing, so a window can ask while it draws.
func (h *Head) Advising(engine string) Advising {
	if h.needs.Engine.Modes == nil {
		return Advising{Text: errNoTwo.Error()}
	}
	title, _ := h.titles(engine, "")
	var of Reading
	if h.needs.Engine.Reads != nil {
		of = h.needs.Engine.Reads(engine)
	}
	_, reads := least(of.Modes)
	switch {
	case len(of.Modes) > 0 && !reads:
		return Advising{Text: pair.Unfit(title)}
	case h.needs.Engine.Reads == nil:
		return Advising{Possible: true, Text: pair.NotSure(title)}
	case !of.Holds:
		return Advising{Text: pair.Loose(title)}
	}
	return Advising{Possible: true}
}

func least(modes []Mode) (id string, ok bool) {
	return pair.Least(convert(modes, func(m Mode) pair.Mode { return pair.Mode(m) }))
}

// toldOnce takes out of the earlier turns what the second said and the message to the lead
// says again: the reply that it is to act on, or the second's last one when a message to
// the lead alone ends with it. A window that lets the lead act on a reply sends it so.
func toldOnce(earlier []Turn, m Message) []Turn {
	last := true
	for n, t := range slices.Backward(earlier) {
		if t.SecondReply == nil {
			continue
		}
		if m.actsOn != "" && t.ID == m.actsOn || last && m.actsOn == "" && m.Who == SeatLead && holds(m.Text, t.SecondReply.Reply) {
			r := *t.SecondReply
			r.Reply = []Part{{Text: pair.InMessage}}
			earlier = slices.Clone(earlier)
			earlier[n].SecondReply = &r
			break
		}
		last = false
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
