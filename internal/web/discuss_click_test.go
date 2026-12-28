package web_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// Whoever wants the two to discuss a message says so with one click at the message box, and
// for this message only.
func TestAMessageIsDiscussed(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	needs := o.needs()
	needs.Conversation.Queue = waitingList()
	needs.Conversation.Follow = func(context.Context, string) (<-chan web.Event, bool) { return nil, false }
	needs.Conversation.GetReady = func(m web.Message) {
		if m.Discuss {
			t.Errorf("an engine is made ready for a discussion: %+v", m)
		}
	}
	_, p := openWith(t, needs)
	p.shows("conversation.facts.can.two", true)
	if p.says(p.press(fields{"action": "who", "value": "discuss"}), "refused"); o.last().Text != "" {
		t.Error("something went out")
	}
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.shows("conversation.facts.who", "both")
	answered := func() {
		t.Helper()
		o.say(finished(false), finished(true))
		o.end()
		p.shows("console.run", "ready")
	}

	if m := p.sendTo(o, "As always"); m.Discuss || m.Who != web.Both {
		t.Errorf("sent %+v", m)
	}
	answered()

	p.says(p.press(fields{"action": "who", "value": "discuss"}), "done")
	p.shows("conversation.facts.who", "discuss")
	p.says(p.press(fields{"action": "send", "text": " "}), "refused")
	p.shows("conversation.facts.who", "discuss") // nothing went out with it yet
	if m := p.sendTo(o, "Round once"); !m.Discuss || m.Who != web.Both || m.Second == nil {
		t.Errorf("sent %+v", m)
	}
	p.shows("conversation.facts.who", "both")

	// It waits behind a running reply, and says there what it asks for.
	p.says(p.press(fields{"action": "who", "value": "discuss"}), "done")
	p.says(p.press(fields{"action": "send", "text": "Then this"}), "done")
	p.says(p.press(fields{"action": "send", "text": "And that"}), "done")
	p.waitFor("both", func() bool { return p.waits() == "Then this · To be discussed with Codex | And that" })
	f := p.shows("conversation.facts.who", "both")
	// Taken out and brought back it is the same message.
	first := at(f, "conversation.queue.0")
	p.tell(fields{"action": "remove", "message": at(first, "id"), "revision": at(first, "revision")})
	p.waitFor("the other one", func() bool { return p.waits() == "And that" })
	p.tell(fields{"action": "bring-back", "message": at(first, "id")})
	p.waitFor("both again", func() bool { return p.waits() == "Then this · To be discussed with Codex | And that" })
	answered()

	// Another window takes the adviser away, and with it the discussion.
	p.says(p.press(fields{"action": "who", "value": "discuss"}), "done")
	o.mu.Lock()
	had := o.second
	o.second = nil
	o.mu.Unlock()
	p.shows("conversation.facts.second", nil)
	o.mu.Lock()
	o.second = had
	o.mu.Unlock()
	p.shows("conversation.facts.who", "both")

	// The standing choice is only passed over, and any other choice takes the discussion back.
	for value, want := range map[string]web.Who{"lead": web.OnlyLead, "second": web.OnlySecond, "both": web.Both} {
		p.says(p.press(fields{"action": "who", "value": value}), "done")
		p.says(p.press(fields{"action": "who", "value": "discuss"}), "done")
		p.shows("conversation.facts.who", "discuss")
		p.says(p.press(fields{"action": "who", "value": value}), "done")
		p.shows("conversation.facts.who", string(want))
	}
}

// After the message the choice is again what it was.
func TestADiscussionIsAskedForOnce(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	_, p := openWith(t, o.needs())
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.says(p.press(fields{"action": "who", "value": "lead"}), "done")
	p.shows("conversation.facts.who", "lead")
	b := newBrowser(t)
	feed := b.whole(p)
	for range 3 {
		feed()
	}
	b.run(`document.querySelector(".cp-who").click()`)
	choices := b.run(`document.querySelectorAll(".cp-who-one").map(n => n.textContent).join("|")`).String()
	if choices != "with the adviser|discuss with the adviser|only Opus|only GPT" {
		t.Errorf("the choices are %s", choices)
	}
	b.run(`press(document.querySelector(".cp-dialog"), "discuss with the adviser")`)
	p.shows("conversation.facts.who", "discuss")
	feed()
	b.says(`document.querySelector(".cp-who").textContent`, "discuss with the adviser")
	b.run(`const box = document.querySelector(".cc-input"); box.value = "Round once"; box.dispatchEvent(new Event("input", {bubbles: true}));
	  press(document.getElementById("console-composer"), "Send")`)
	p.waitFor("the message", func() bool { return strings.HasSuffix(o.last().Text, "Round once") })
	if m := o.last(); !m.Discuss || m.Who != web.Both || m.Second == nil {
		t.Errorf("sent %+v", m)
	}
	p.shows("conversation.facts.who", "lead")
	feed()
	b.says(`document.querySelector(".cp-who").textContent`, "only Opus")
	o.say(finished(false), finished(true))
	o.end()
	p.shows("console.run", "ready")
	// The adviser is gone, and with it the discussion that was asked for.
	p.says(p.press(fields{"action": "who", "value": "discuss"}), "done")
	p.says(p.press(fields{"action": "second", "value": "remove"}), "done")
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.shows("conversation.facts.who", "both")
	if m := p.sendTo(o, "Hello"); m.Discuss {
		t.Errorf("sent %+v", m)
	}
	o.say(finished(false), finished(true))
	o.end()
}
