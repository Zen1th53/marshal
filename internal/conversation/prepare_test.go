package conversation

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// places are the sessions that were opened, in any order, each with its mode and whether it
// goes on in an earlier one.
func (d *duo) places() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var all []string
	for _, s := range d.opened {
		one := s.place() + " " + s.PermissionMode
		if s.Resume != "" {
			one += " again"
		}
		all = append(all, one)
	}
	slices.Sort(all)
	return strings.Join(all, ", ")
}

func (d *duo) shut() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closed
}

// The second of two models is open before the message too, in its reading mode, in a new
// conversation and in an earlier one, and it goes when it is not wanted any more.
func TestTheSecondIsReadyBeforeTheMessage(t *testing.T) {
	d := newDuo()
	d.Engine.Reads = func(string) Reading { return Reading{Holds: true, Modes: d.modes} }
	h := connected(d.Needs)
	are := func(want string, shut int) {
		t.Helper()
		eventually(t, "the sessions are "+want, func() bool { return d.places() == want && d.shut() == shut })
	}
	two := Message{Engine: "a", Model: "a1", Second: &Voice{Engine: "b", Model: "b1"}}
	h.Prepare(Message{Engine: "a", Model: "a1"})
	are("lead a auto", 0)
	h.PrepareFor(two)
	are("lead a auto, second b plan", 0)
	h.PrepareFor(Message{Engine: "a", Model: "a1"}) // the second is taken away again
	are("lead a auto, second b plan", 1)
	h.PrepareFor(two)
	are("lead a auto, second b plan, second b plan", 1)

	two.Text = "one"
	events := h.Take(context.Background(), two)
	_, lead := d.got(t, "lead a", 1)
	text, second := d.got(t, "second b", 1)
	contains(t, text, "second b in plan", "The user's message:\n\none")
	lead.reply("x")
	second.reply("y")
	all := rest(t, events)
	if slices.ContainsFunc(all, func(e Event) bool { return strings.HasPrefix(e.Text, "Starting ") }) {
		t.Error("a start was told")
	}
	are("lead a auto, second b plan, second b plan", 1)
	id := all[0].Conversation
	h.Close()

	d.opened, d.closed = nil, 0
	h = connected(d.Needs)
	h.PrepareFor(Message{Conversation: id})
	are("lead a auto again, second b plan again", 0)
	must(t, h.SetVoices(id, Voice{Engine: "a", Model: "a1"}, nil))
	are("lead a auto again, second b plan again", 1)

	// One that may not advise is not opened, and nothing is left open.
	h.PrepareFor(two)
	are("lead a auto, lead a auto again, second b plan, second b plan again", 1)
	h.Unprepare()
	eventually(t, "both are closed", func() bool { return !h.seconds.Has(id) && d.shut() >= 3 })
	h.Close()
	d.opened, d.closed = nil, 0
	d.Engine.Reads = func(string) Reading { return Reading{} }
	h = connected(d.Needs)
	h.PrepareFor(two)
	are("lead a auto", 0)
	h.Close()
	are("lead a auto", 1)
}

// A window that has not heard of the choice in another one names the models from before; its
// message goes to those that are chosen. What is chosen again counts.
func TestAWindowThatHasNotHeardOfAChoice(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	n := map[string]int{}
	ends := func(place, words string) string {
		n[place]++
		text, s := d.got(t, place, n[place])
		contains(t, text, words)
		s.reply("Yes.")
		return s.Model
	}
	old := Message{Text: "one", Engine: "a", Model: "a1", Effort: "low", PermissionMode: "ask"}
	events := h.Take(context.Background(), old)
	ends("lead a", "one")
	id := rest(t, events)[0].Conversation
	old.Conversation = id

	must(t, h.SetVoices(id, Voice{Engine: "b", Model: "b1"}, nil))
	old.Text = "two"
	events = h.Take(context.Background(), old)
	_, err := h.Queue(Message{Conversation: id, Text: "three", Engine: "a", Model: "a1"}) // the choice is used up when it goes out
	must(t, err)
	for _, words := range []string{"two", "three"} {
		if model := ends("lead b", words); model != "b1" {
			t.Errorf("%s went to %s", words, model)
		}
	}
	rest(t, events)
	eventually(t, "it is over", func() bool { _, runs := h.Follow(context.Background(), id); return !runs })
	if now := last(t, h, id); now.PermissionMode != "auto" {
		t.Errorf("another engine got the mode %q", now.PermissionMode)
	}

	must(t, h.SetVoices(id, Voice{Engine: "a", Model: "a1", Effort: "low"}, nil))
	old.Text = "four"
	events = h.Take(context.Background(), old)
	ends("lead a", "four")
	rest(t, events)
	if now := last(t, h, id); now.Engine != "a" || now.Effort != "low" || now.PermissionMode != "ask" {
		t.Errorf("what was chosen again: %+v", now)
	}
}

// What waits when a reply fails is held. What the user writes after they were told of the
// failure is not, also when the turn goes on.
func TestWhatIsWrittenAfterAFailureGoesOut(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	events := h.Take(context.Background(), Message{Text: "one", Engine: "a", Model: "a1", Second: &Voice{Engine: "b", Model: "b1"}})
	_, lead := d.got(t, "lead a", 1)
	_, second := d.got(t, "second b", 1)
	id := until(t, events, VoiceStarted)[0].Conversation
	_, err := h.Queue(Message{Conversation: id, Text: "before", Who: SeatLead})
	must(t, err)
	lead.says <- Event{Kind: Failed, Text: "Broken."}
	until(t, events, VoiceEnded)
	_, err = h.Queue(Message{Conversation: id, Text: "after", Who: SeatLead})
	must(t, err)
	second.reply("y")
	rest(t, events)
	text, lead := d.got(t, "lead a", 2)
	contains(t, text, "after")
	if got := texts(t, h, id); got != "before*" {
		t.Errorf("waiting: %s", got)
	}
	lead.reply("x")
}

// GoesOn says the same as the whole conversation, also where the last turn is damaged.
func TestGoesOnIsThatOfTheConversation(t *testing.T) {
	store := memoryStore()
	h := connected(Needs{Engine: scripted(Event{Kind: Finished}), Store: store,
		Titles:    func(string, string) (string, string) { return "asked", "asked" },
		TitlesFor: func(engine, account, model string) (string, string) { return "", account + "'s " + model }})
	defer h.Close()
	id := rest(t, h.Take(context.Background(), Message{Text: "one", Engine: "a", Account: "work", Model: "a1"}))[0].Conversation
	rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "two", Model: "a2"}))
	if f := last(t, h, id).Facts; f.Engine != "a" || f.Model != "work's a2" {
		t.Errorf("named by another account: %+v", f)
	}
	same := func(model string) {
		t.Helper()
		c, err := h.Open(id)
		must(t, err)
		now, err := h.GoesOn(id)
		must(t, err)
		if now != c.GoesOn || now.Model != model {
			t.Errorf("%+v, and the conversation says %+v", now, c.GoesOn)
		}
	}
	same("a2")
	must(t, h.SetVoices(id, Voice{Engine: "a", Model: "a3"}, nil))
	same("a3")
	rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "three"}))
	must(t, store.Save(Record{Kind: "turn", Key: id + "." + last(t, h, id).ID, Data: []byte("{")}))
	same("a2")
	copied, err := h.Copy(id, "")
	must(t, err)
	if now, err := h.GoesOn(copied.ID); err != nil || now != copied.GoesOn {
		t.Errorf("a copy: %+v %v", now, err)
	}
	if _, err := h.GoesOn("none"); err == nil {
		t.Error("a conversation that is not there goes on")
	}
}
