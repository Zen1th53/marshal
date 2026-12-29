package conversation

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/web/sections/conversation/pair"
)

const twoEvery = time.Second

// second is the model that advises in a conversation.
type second struct {
	engine, model, effort string
	chosen, leveled       bool // the user picked the model, the effort
}

func secondOf(v *Voice) *second {
	if v == nil || v.Engine == "" {
		return nil
	}
	return &second{engine: v.Engine, model: v.Model, effort: v.Effort, chosen: v.Model != "", leveled: v.Effort != ""}
}

// These need mu.

func (c *Chat) engineNamed(id string) Engine {
	for _, e := range c.engines {
		if e.ID == id {
			return e
		}
	}
	return Engine{ID: id}
}

// voices are the lead and the second of t as a message goes out with them.
func (c *Chat) voices(t *talk) (lead Voice, advises *Voice) {
	lead.Engine, lead.Model, lead.Effort = c.settled(t)
	if s := t.second; s != nil {
		advises = &Voice{}
		advises.Engine, advises.Model, advises.Effort = settle(c.engineNamed(s.engine), s.model, s.effort)
	}
	return lead, advises
}

// nameOf is the short name of a model beside the other one.
func (c *Chat) nameOf(engine, model, other string) string {
	e := c.engineNamed(engine)
	m := modelOf(e, model)
	return pair.Name(engine, cmp.Or(realModel(e, m.ID), m.Name, m.ID), engine == other)
}

func (c *Chat) addTwo(t *talk, m *Message, with goods) {
	if _, s := c.voices(t); s != nil {
		m.Second, m.Who = s, cmp.Or(with.who, Both)
		m.Discuss = with.discuss && m.Who == Both
	}
}

func (c *Chat) leadOnly(t *talk) Who {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.second == nil {
		return ""
	}
	return OnlyLead
}

// goesTo says in the list of what waits that a message goes to one of the two, or that they
// are to discuss it.
func (c *Chat) goesTo(t *talk, m Queued) string {
	lead, s := c.voices(t)
	switch {
	case s == nil:
		return ""
	case m.Discuss:
		return " · To be discussed with " + c.nameOf(s.Engine, s.Model, lead.Engine)
	case m.Who == OnlyLead:
		return " · Only to " + c.nameOf(lead.Engine, lead.Model, s.Engine)
	case m.Who == OnlySecond:
		return " · Only to " + c.nameOf(s.Engine, s.Model, lead.Engine)
	}
	return ""
}

// askSecond gives the turn r of a message that goes out the reply of the second.
func (c *Chat) askSecond(t *talk, r *turn, m Message) {
	if m.Second == nil || m.Who == OnlyLead {
		return
	}
	// As with the lead, what the user did not pick stays as it was at the first message.
	s := *t.second
	s.engine, s.model, s.effort = m.Second.Engine, m.Second.Model, m.Second.Effort
	t.second = &s
	r.second = &turn{id: c.number("turn"), engine: s.engine, model: s.model, real: realModel(c.engineNamed(s.engine), s.model), advises: true, state: "running", started: r.started}
	if m.Who == OnlySecond {
		r.absent, r.state = true, "complete"
	}
}

// takeSecond adds one event to the reply of the second. Nothing of it concerns the
// conversation itself: its question, its mode and its fill are those of the lead.
func (c *Chat) takeSecond(t *talk, r *turn, event Event) {
	switch event.Kind {
	case Asked, Answered, ModeChanged, ContextFigure, CommandsTold:
		return
	}
	if r.second == nil {
		// Another window sent the message, and the kept turn did not say who answers.
		r.second = &turn{id: c.number("turn"), engine: event.Facts.Engine, model: event.Facts.Model, advises: true, state: "running", started: time.Now()}
		if _, v := c.voices(t); v != nil && r.second.engine == "" {
			r.second.engine, r.second.model = v.Engine, v.Model
		}
	}
	c.take(&talk{}, r.second, event)
	r.second.onlyAdvised()
	if event.Kind == Exchanged && r.goes() {
		r.passesOn()
	}
}

// changing are the first words of the steps that change the project.
var changing = []string{"Change", "Delete", "Move"}

// onlyAdvised calls the changes declined that the second tried and that did not come
// about: it only reads, so its own mode refused them. Mostly the engine tells that as a
// failure of the step, with its reason. What was only cut off has none and stays a failure,
// and so does what it could not read or run.
func (r *turn) onlyAdvised() {
	for _, b := range r.blocks {
		what, _, _ := strings.Cut(b.text, " ")
		if b.kind == "tool_use" && b.state == "failed" && b.output != "" && slices.Contains(changing, what) {
			b.state = "declined"
		}
	}
}

// changed reports whether something of the project was changed before the reply ended.
func (r *turn) changed() bool {
	return slices.ContainsFunc(r.blocks, func(b *block) bool {
		what, _, _ := strings.Cut(b.text, " ")
		return b.kind == "tool_use" && b.state == "complete" && slices.Contains(changing, what)
	})
}

// keptSecond adds what is kept of the reply of the second.
func (c *Chat) keptSecond(r *turn, k Turn) {
	r.absent = k.Who == OnlySecond
	if r.absent {
		r.state, r.cut, r.failure, r.finished = "complete", "", "", time.Time{}
	}
	if k.Second == nil {
		return
	}
	s := *k.Second
	s.ID, s.Text, s.About, s.Files, s.Who, s.Second, s.CutOff = "", "", "", nil, "", nil, k.Second.CutOff
	r.second = c.keptTurn(s)
	r.second.advises = true
	r.second.onlyAdvised()
	r.live = r.live || r.second.live
}

// undecided reports whether Marshal closed before a reply of the turn came, and nobody
// has said what becomes of its message. In a discussion the message was the lead's: when
// only a look at its result was cut off, there is nothing to send again.
func (k Turn) undecided() bool {
	if k.discussed() {
		return k.cutsLead()
	}
	return k.CutOff || k.Second != nil && k.Second.CutOff
}

func (k Turn) discussed() bool {
	return k.Second != nil && slices.ContainsFunc(k.Second.Reply, func(p Part) bool { return p.Exchange != nil })
}

// cutsLead reports whether the reply of the lead is undecided. CutOff can stand for either
// of the two; then a lead that Marshal did not end came to its own end.
func (k Turn) cutsLead() bool {
	return k.CutOff && (k.EndedByMarshal || k.Second == nil || !k.Second.CutOff)
}

// cutsSecond reports whether only the reply of the second is undecided, so that the
// message goes to it alone when it is sent again.
func (k Turn) cutsSecond() bool {
	return k.Who == Both && k.Second != nil && k.Second.CutOff && !k.cutsLead()
}

// secondOfTurn takes over who answered beside the lead in a kept turn.
func (c *Chat) secondOfTurn(t *talk, k Turn) {
	if c.needs.Two == nil {
		return
	}
	if k.Second != nil {
		t.second = secondOf(&Voice{Engine: k.Second.Engine, Model: k.Second.Model, Effort: k.Second.Effort})
	} else if k.Who == "" {
		t.second = nil
	}
}

func (r *turn) allBlocks() []*block {
	if r.second == nil {
		return r.blocks
	}
	return append(slices.Clone(r.blocks), r.second.blocks...)
}

// keptTwo is what Two.Kept told.
type keptTwo struct {
	lead   Voice
	second *Voice
	known  bool
}

func (k keptTwo) key() string {
	if k.second == nil {
		return fmt.Sprintf("%q", k.lead)
	}
	return fmt.Sprintf("%q %q", k.lead, *k.second)
}

// askTwo asks outside, so it is called without mu.
func (c *Chat) askTwo(kept string) (k keptTwo) {
	if c.needs.Two != nil && kept != "" {
		k.lead, k.second, k.known = c.needs.Two.Kept(kept)
	}
	return k
}

// adopt takes over the two that are kept, when they are others than before. It needs mu.
func (c *Chat) adopt(t *talk, k keptTwo) (fresh bool) {
	if !k.known || k.key() == t.seen {
		return false
	}
	t.seen = k.key()
	lead, advises := c.voices(t)
	if k.lead == lead && (k.second == advises || k.second != nil && advises != nil && *k.second == *advises) {
		return false // who picked it stays as it is
	}
	if v := k.lead; v.Engine != "" {
		if v.Engine != lead.Engine && t.modes[v.Engine].id == "" {
			delete(t.modes, v.Engine) // as when another engine is picked
		}
		c.named(t, cmp.Or(lead.Engine, v.Engine))
		t.engine, t.model, t.effort, t.chosen, t.leveled = v.Engine, v.Model, v.Effort, v.Model != "", v.Effort != ""
	}
	t.second, t.picked = secondOf(k.second), true
	t.discuss = t.discuss && t.second != nil
	return true
}

// watchTwo looks whether another window has changed the two of the open conversation.
func (c *Chat) watchTwo() {
	defer c.running.Done()
	tick := time.NewTicker(twoEvery)
	defer tick.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-tick.C:
		}
		c.mu.Lock()
		t := c.open
		kept, before := t.kept, t.changes
		c.mu.Unlock()
		k := c.askTwo(kept)
		news := c.askAdvising()
		c.mu.Lock()
		// What was read before a press here is older than the press.
		fresh := !t.pairing && !t.unkept && t.changes == before && c.adopt(t, k)
		c.mu.Unlock()
		if fresh || news {
			c.changed()
		}
	}
}

// changeTwo changes the models of a conversation and keeps them. f runs with mu and says
// why not. When two cannot be kept nothing is changed; one model goes out with the next
// message all the same, so its change stays here.
func (c *Chat) changeTwo(t *talk, f func() (why string)) reply {
	c.mu.Lock()
	if t.pairing {
		c.mu.Unlock()
		return refused("The change before this one is still being kept. Press again.")
	}
	was := *t
	why := f()
	if why != "" {
		c.mu.Unlock()
		return refused(why)
	}
	t.picked = true
	t.changes++
	t.unkept = t.kept == "" && len(t.turns) > 0
	if t.kept != "" {
		kept := t.kept
		lead, advises := c.voices(t)
		t.pairing = true
		c.mu.Unlock()
		err := c.needs.Two.Keep(kept, lead, advises)
		var old keptTwo
		if err != nil {
			old = c.askTwo(kept)
		}
		c.mu.Lock()
		t.pairing = false
		t.changes++
		switch {
		case err == nil:
		case was.second != nil || t.second != nil:
			why = err.Error()
			t.engine, t.model, t.effort, t.chosen, t.leveled, t.second, t.who, t.discuss = was.engine, was.model, was.effort, was.chosen, was.leveled, was.second, was.who, was.discuss
		case old.known:
			t.seen = old.key() // what is still kept is no news, and does not undo the change
		}
	}
	c.nudge()
	c.mu.Unlock()
	c.changed()
	return outcome(why)
}

// candidate suggests a second model: the usual one of another
// engine, or another one of the same engine. An engine that surely only reads goes
// before one of which that is not certain. Nil when there is none. It needs mu.
func (c *Chat) candidate(t *talk) *second {
	lead, _ := c.voices(t)
	if lead.Engine == "" {
		return nil
	}
	engines := slices.DeleteFunc(slices.Clone(c.engines), func(e Engine) bool { return c.unfit(e.ID) != "" })
	slices.SortStableFunc(engines, func(a, b Engine) int {
		return cmp.Compare(min(len(c.advisingOf(a.ID).Text), 1), min(len(c.advisingOf(b.ID).Text), 1))
	})
	for _, e := range engines {
		if e.ID == lead.Engine || len(e.Models) == 0 {
			continue
		}
		m := modelOf(e, "")
		if _, offered := c.offered(e.ID, m.ID); !offered {
			m = e.Models[0]
		}
		return &second{engine: e.ID, model: m.ID}
	}
	for _, m := range c.engineNamed(lead.Engine).Models {
		if c.unfit(lead.Engine) != "" {
			break
		}
		if m.ID != lead.Model {
			return &second{engine: lead.Engine, model: m.ID}
		}
	}
	return nil
}

// noneFit is why no engine here can be the second; empty when it is for another reason
// that there is none. It needs mu.
func (c *Chat) noneFit() string {
	why, more := "", false
	for _, e := range c.engines {
		one := c.unfit(e.ID)
		if one == "" {
			return ""
		}
		why, more = one, more || why != "" && why != one
	}
	if more {
		return "No engine here can only read and advise, so none of them can be the second model."
	}
	return why
}

// lastName is the name under which a model answered here last. It is all that is known of
// one whose engine does not tell its models any more. The entry for an engine's default is
// called by the model that stands behind it. Empty: the model has its own name. It needs mu.
func (c *Chat) lastName(t *talk, e Engine, m Model) string {
	if m.Name != "" {
		return realModel(e, m.ID)
	}
	for _, r := range slices.Backward(t.turns) {
		for _, one := range []*turn{r, r.second} {
			if one != nil && one.engine == e.ID && one.model == m.ID && one.facts.Model != "" {
				return one.facts.Model
			}
		}
	}
	return ""
}

// discuss is the choice, beside those of Who, that holds for one message.
const discuss = "discuss"

const noTwo = "There is no second model in this conversation any more."

// two answers what the user presses about the two models.
func (c *Chat) two(t *talk, q request) reply {
	if c.needs.Two == nil {
		return refused("This is not offered here.")
	}
	switch q.Action + " " + q.Value {
	case "second add":
		return c.changeTwo(t, func() string {
			if t.second != nil {
				return ""
			}
			if q.Provider != "" {
				return c.setSecond(t, second{}, q.Provider, q.Target)
			}
			if t.second = c.candidate(t); t.second == nil {
				return "No other model can be used here now."
			}
			return ""
		})
	case "second remove":
		return c.alone(t, OnlyLead)
	}
	switch q.Action {
	case "alone":
		if who, known := pair.Of(q.Value); known && who != Both {
			return c.alone(t, who)
		}
	case "swap":
		return c.changeTwo(t, func() string {
			if t.second == nil {
				return noTwo
			}
			if why := c.unfit(c.engineOf(t).ID); why != "" {
				return why
			}
			c.lead(t, *t.second, &second{engine: c.engineOf(t).ID, model: t.model, effort: t.effort, chosen: t.chosen, leveled: t.leveled})
			return ""
		})
	case "who":
		who, known := pair.Of(q.Value)
		c.mu.Lock()
		known = (known || q.Value == discuss) && t.second != nil
		if known {
			t.discuss = q.Value == discuss
		}
		if known && !t.discuss {
			t.who = who
		}
		c.mu.Unlock()
		if !known {
			return refused(noTwo)
		}
		c.changed()
		return done()
	case "act-on":
		return c.actOn(t, q.Turn)
	}
	return refused("This is not offered here.")
}

// lead makes s the lead and other the second. It needs mu.
func (c *Chat) lead(t *talk, s second, other *second) {
	if s.engine != c.engineOf(t).ID && t.modes[s.engine].id == "" {
		delete(t.modes, s.engine) // as when another engine is picked
	}
	t.engine, t.model, t.effort, t.chosen, t.leveled = s.engine, s.model, s.effort, s.chosen, s.leveled
	t.second = other
	// A swap changes the roles, but the selected model still gets the messages.
	switch {
	case other == nil:
		t.who = ""
	case t.who == OnlyLead:
		t.who = OnlySecond
	case t.who == OnlySecond:
		t.who = OnlyLead
	}
}

// alone goes on with one of the two.
func (c *Chat) alone(t *talk, who Who) reply {
	return c.changeTwo(t, func() string {
		if t.second == nil {
			return noTwo
		}
		if who == OnlySecond {
			c.lead(t, *t.second, nil)
		}
		t.second, t.who, t.discuss = nil, "", false
		return ""
	})
}

// actOn sends a reply of the second to the lead as the next message.
func (c *Chat) actOn(t *talk, id string) reply {
	c.mu.Lock()
	text := ""
	for _, r := range t.turns {
		if s := r.second; s != nil && s.id == id && !s.goes() {
			if said := s.toActOn(); said != "" {
				text = pair.Order(c.nameOf(s.engine, s.model, c.engineOf(t).ID), said)
			}
		}
	}
	two := t.second != nil
	c.mu.Unlock()
	if !two {
		return refused(noTwo)
	}
	if text == "" {
		return refused("There is nothing in this reply to act on.")
	}
	why, waits := c.sendWith(t, text, goods{who: OnlyLead, passed: true})
	out := outcome(why)
	out.Waits = waits
	return out
}

func (r *turn) said() string { return saidIn(r.blocks) }

func saidIn(blocks []*block) string {
	var all []string
	for _, b := range blocks {
		if b.kind == "text" && strings.TrimSpace(b.text) != "" {
			all = append(all, b.text)
		}
	}
	return strings.Join(all, "\n\n")
}

// stopOne ends one of two running replies.
func (c *Chat) stopOne(t *talk, who Who, id string) string {
	const ended = "The reply has already ended."
	c.mu.Lock()
	r := t.running()
	if r == nil || id != "" && r.id != id {
		c.mu.Unlock()
		return ended
	}
	mine, other := r, r.second
	if who == OnlySecond {
		mine, other = r.second, r
	}
	if mine == nil || !mine.goes() {
		c.mu.Unlock()
		return ended
	}
	if other == nil || !other.goes() {
		c.mu.Unlock()
		return c.stop(t, r.id)
	}
	if t.kept == "" || c.needs.Two == nil || c.needs.Two.StopTurn != nil && r.kept == "" {
		c.mu.Unlock()
		return "The reply has only just begun. Press again in a moment."
	}
	mine.stopping = true
	kept, turnID := t.kept, r.kept
	c.mu.Unlock()
	c.changed()
	var err error
	if stop := c.needs.Two.StopTurn; stop != nil {
		err = stop(kept, turnID, who)
	} else {
		err = c.needs.Two.Stop(kept, who)
	}
	if err != nil {
		c.mu.Lock()
		mine.stopping = false
		c.mu.Unlock()
		c.changed()
		return err.Error()
	}
	return ""
}

// pickSecond chooses the model of the second.
func (c *Chat) pickSecond(t *talk, engine, id string) reply {
	out := c.changeTwo(t, func() string {
		if t.second == nil {
			return noTwo
		}
		if engine == "" {
			engine = t.second.engine
		}
		return c.setSecond(t, *t.second, engine, id)
	})
	if out.Status == "done" {
		out.Current = id
	}
	return out
}

// setSecond checks a new or changed adviser before saving the pair. It needs mu.
func (c *Chat) setSecond(t *talk, s second, engine, id string) string {
	m, offered := c.offered(engine, id)
	if !offered {
		return "This model is not offered now."
	}
	if lead, _ := c.voices(t); lead.Engine == engine && lead.Model == id {
		return "It is the lead of this conversation already."
	}
	if why := c.unfit(engine); why != "" {
		return why
	}
	s.engine, s.model, s.chosen = engine, id, true
	if s.leveled && c.engineNamed(engine).levels(m) && effortOf(m, s.effort) != s.effort {
		s.effort, s.leveled = "", false
	}
	t.second = &s
	return ""
}

// levelSecond chooses the thinking level of the second.
func (c *Chat) levelSecond(t *talk, id string) reply {
	out := c.changeTwo(t, func() string {
		if t.second == nil {
			return noTwo
		}
		s := *t.second
		efforts := modelOf(c.engineNamed(s.engine), s.model).Efforts
		if id == "" || effortOf(Model{Efforts: efforts}, id) != id {
			return "This thinking level is not offered now."
		}
		s.effort, s.leveled = id, true
		t.second = &s
		return ""
	})
	if out.Status == "done" {
		out.Current = id
	}
	return out
}

// drawTwo adds what the page shows of two models. With one model it adds nothing but
// that a second can be added. It needs mu.
func (c *Chat) drawTwo(t *talk, facts, marshal fields) {
	if c.needs.Two == nil {
		return
	}
	s := t.second
	if s == nil {
		if would := c.candidate(t); would == nil {
			if why := c.noneFit(); why != "" {
				facts["adds"] = fields{"says": why}
			}
		} else {
			facts["can"].(fields)["two"] = true
			facts["adds"] = fields{"provider": would.engine, "id": would.model, "model": cmp.Or(modelOf(c.engineNamed(would.engine), would.model).Name, would.model), "says": c.advisingOf(would.engine).Text}
		}
		return
	}
	lead, v := c.voices(t)
	e := c.engineNamed(s.engine)
	m := modelOf(e, s.model)
	one := fields{
		"provider": e.ID, "name": c.nameOf(v.Engine, v.Model, lead.Engine),
		"model": fields{"current": m.ID, "chosenBy": chosenBy(s.chosen), "options": modelOptions(e)},
		"level": fields{"current": v.Effort, "chosenBy": chosenBy(s.leveled), "options": levelsOf(e, m)},
	}
	if coming := c.coming(e); coming != "" {
		one["coming"] = coming
	}
	if name := c.lastName(t, e, m); name != "" {
		one["model"].(fields)["name"] = name
	}
	one["swapSays"] = c.advisingOf(lead.Engine).Text
	facts["second"], facts["leads"], facts["who"] = one, c.nameOf(lead.Engine, lead.Model, v.Engine), cmp.Or(t.who, Both)
	if t.discuss {
		facts["who"] = discuss
	}
	marshal["second"] = fields{"provider": v.Engine, "model": v.Model, "effort": v.Effort}
}

// drawSecond adds the reply of the second to the drawn turn.
func (c *Chat) drawSecond(r *turn, out map[string]any) {
	if r.absent {
		// The words of the user stand alone: the lead was not asked.
		out["absent"] = true
		delete(out, "engine")
		delete(out, "model")
	}
	s := r.second
	if s == nil {
		return
	}
	below := drawTurn(s)
	if r.followed {
		below["atOnce"] = true
	}
	if s.state == "failed" && s.changed() {
		below["advice"] = ended(s.why()) // sent again, it could do once more what is done
	}
	out["second"] = below
	if r.absent || (r.state == "failed") == (s.state == "failed") {
		return
	}
	silent, other, at := r, s, out
	if s.state == "failed" {
		silent, other, at = s, r, below
	}
	why := ended(silent.why())
	if s.exchange() != nil || silent.held {
		// They speak in turn, so neither has answered in the place of the other one. And whom
		// Marshal did not ask did not fall silent.
		if silent.toldWhy() {
			why = ""
		}
		at["advice"] = why
		return
	}
	at["advice"] = why + " " + pair.Silent(c.nameOf(silent.engine, silent.model, other.engine),
		c.nameOf(other.engine, other.model, silent.engine), other.goes(), other.state == "complete")
}

// drawPresses adds the buttons that belong to two models: under the newest reply of the
// second, and under a reply that failed last. drawn are the last turns of t. It needs mu.
func (c *Chat) drawPresses(t *talk, drawn []map[string]any) {
	lead, v := c.voices(t)
	if v == nil || len(drawn) == 0 || c.needs.Two == nil {
		return
	}
	turns := t.turns[len(t.turns)-len(drawn):]
	for i, r := range slices.Backward(turns) {
		if r.second == nil {
			continue
		}
		if !r.second.goes() {
			below := drawn[i]["second"].(map[string]any)
			below["swap"], below["swapSays"] = true, c.advisingOf(lead.Engine).Text
			below["act"] = r.second.toActOn() != ""
		}
		break
	}
	r, last := turns[len(turns)-1], drawn[len(drawn)-1]
	first, below := !r.absent && r.state == "failed", r.second != nil && r.second.state == "failed"
	if first == below {
		return
	}
	silent, at := r, last
	if below {
		silent, at = r.second, last["second"].(map[string]any)
	}
	if silent.held { // Marshal kept the message back, so there is no reply to go on with
		return
	}
	is := func(one, other Voice) bool {
		return one.Engine == silent.engine && (one.Model == silent.model || one.Engine != other.Engine)
	}
	stays, name := Who(""), ""
	switch {
	case is(lead, *v):
		stays, name = OnlySecond, c.nameOf(v.Engine, v.Model, lead.Engine)
	case is(*v, lead):
		stays, name = OnlyLead, c.nameOf(lead.Engine, lead.Model, v.Engine)
	default:
		return // other models are chosen now
	}
	at["alone"] = fields{"who": stays, "name": name}
}
