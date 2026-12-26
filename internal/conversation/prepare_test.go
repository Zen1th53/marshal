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
