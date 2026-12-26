package web_test

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// What holds of an engine as the second is told before it is added, and one that has no
// way to only read is not offered.
func TestWhoOnlyAdvises(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	needs := o.needs()
	needs.Conversation.Two.Advising = func(engine string) web.Advising {
		if engine == "codex" {
			return web.Advising{Text: "Codex cannot only read, so it cannot advise."}
		}
		return web.Advising{Possible: true}
	}
	_, p := openWith(t, needs)
	f := p.shows("conversation.facts.can.two", true)
	if at(f, "conversation.facts.adds.model") != "Sonnet" || at(f, "conversation.facts.adds.says") != "" {
		t.Errorf("it would add %v", at(f, "conversation.facts.adds"))
	}
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.shows("conversation.facts.second.provider", "claude")
	p.says(p.press(fields{"action": "model", "provider": "codex", "value": "gpt", "seat": "second"}), "refused", "cannot only read")
	p.shows("conversation.facts.second.provider", "claude")

	// Where nobody told it, the page says before the press that it is not certain.
	_, p = openWith(t, (&pairs{}).needs())
	p.shows("conversation.facts.can.two", true)
	b := newBrowser(t)
	feed := b.whole(p)
	for range 3 {
		feed()
	}
	b.run(`document.querySelector(".cp-pick-model").click()`)
	b.says(`document.querySelector(".cp-adding").textContent`, "+ Add a model that advises", "Codex", "not")
	b.calm()
}

// A step that Marshal answered with No is not a failure of the adviser.
func TestTheSecondIsDeclined(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	_, p := openWith(t, o.needs())
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.sendTo(o, "Look at it")
	step := func(state web.Activity) web.Event {
		state.ID, state.Title = "a", "Change a.go"
		return web.Event{Kind: web.ActivityStep, Second: true, Activity: state}
	}
	o.say(step(web.Activity{State: web.ActivityStarted}), step(web.Activity{State: web.ActivityFailed, Declined: true}))
	p.shows("thread.turns.0.second.blocks.0.state", "declined")
	o.say(words("Fine.", false), web.Event{Kind: web.Failed, Second: true, Text: "Codex stopped"}, finished(false))
	o.end()
	f := p.shows("thread.turns.0.second.state", "failed")
	p.shows("console.run", "ready")
	// Under a reply that failed there is nothing to act on.
	id := at(f, "thread.turns.0.second.id")
	if act := at(p.json("GET", "/api/board", nil), "thread.turns.0.second.act"); act == true {
		t.Errorf("the lead is offered to act on a failure: %v", act)
	}
	if got := p.press(fields{"action": "act-on", "turn": id}); got["status"] != "refused" {
		t.Errorf("the lead acts on a failure: %v", got)
	}
}

// The second only reads: a change that its own mode refused did not go wrong. What it could
// not read is a failure, and so is a change of the lead.
func TestTheSecondCannotChange(t *testing.T) {
	t.Parallel()
	failed := func(id, title string, second bool) web.Event {
		return web.Event{Kind: web.ActivityStep, Second: second, Activity: web.Activity{ID: id, Title: title, State: web.ActivityFailed, Output: "In this mode it only reads."}}
	}
	o := &pairs{}
	_, p := openWith(t, o.needs())
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.sendTo(o, "Look at it")
	o.say(failed("a", "Change a.go", false), failed("a", "Change a.go", true), failed("b", "Read b.go", true))
	f := p.shows("thread.turns.0.second.blocks.1.state", "failed")
	if at(f, "thread.turns.0.second.blocks.0.state") != "declined" || at(f, "thread.turns.0.blocks.0.state") != "failed" {
		t.Errorf("the steps are %v and %v", at(f, "thread.turns.0.second.blocks"), at(f, "thread.turns.0.blocks"))
	}
	o.say(web.Event{Kind: web.Finished, Second: true}, finished(false))
	o.end()

	// The same after a restart.
	step := func(title, why string) web.Part {
		return web.Part{Activity: &web.Activity{ID: title, Title: title, State: web.ActivityFailed, Output: why}}
	}
	c := &cutOff{turn: web.Turn{ID: "t1", Text: "Build it", Engine: "claude", State: web.TurnFinished, Who: web.Both, Reply: []web.Part{step("Change a.go", "No.")},
		Second: &web.Turn{Engine: "codex", Model: "gpt", State: web.TurnFinished, Reply: []web.Part{step("Delete a.go", "No."), step("Read a.go", "No."), step("Change b.go", "")}}}}
	needs := c.needs()
	needs.Conversation.Two = (&pairs{}).needs().Conversation.Two
	_, p = openWith(t, needs)
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	f = p.shows("thread.turns.0.second.blocks.0.state", "declined")
	if at(f, "thread.turns.0.second.blocks.1.state") != "failed" || at(f, "thread.turns.0.second.blocks.2.state") != "failed" || at(f, "thread.turns.0.blocks.0.state") != "failed" {
		t.Errorf("the kept steps are %v and %v", at(f, "thread.turns.0.second.blocks"), at(f, "thread.turns.0.blocks"))
	}
	b, _ := drawn(t, p)
	b.says(`document.querySelector("#console-thread").textContent`, "declined")
	b.calm()
}

// Marshal was closed when only the second was still writing: that is said, and it can be
// sent again.
func TestTheSecondWasCutOff(t *testing.T) {
	t.Parallel()
	c := &cutOff{turn: web.Turn{ID: "t1", Text: "Build it", Engine: "claude", State: web.TurnFinished, Who: web.Both, Reply: []web.Part{{Text: "Built."}},
		Second: &web.Turn{Engine: "codex", Model: "gpt", State: web.TurnStopped, CutOff: true, EndedByMarshal: true, Reply: []web.Part{{Text: "I would"}}}}}
	needs := c.needs()
	needs.Conversation.Two = (&pairs{}).needs().Conversation.Two
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	p.shows("conversation.queue.0.onlySecond", true)
	b := newBrowser(t)
	feed := b.whole(p)
	b.turns(feed)
	text := b.says(`document.querySelector(".console-delivery").textContent`, "Send this message again?", "before the second model was done", "Send again")
	if strings.Contains(text, "a part of it already") {
		t.Errorf("it is told as if the lead had been cut off: %s", text)
	}
	b.calm()

	// The user had stopped the lead, also when the flag of the turn stands for either.
	c.set(func() { c.turn.State, c.turn.CutOff = web.TurnStopped, true })
	_, p = openWith(t, needs)
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	p.shows("conversation.queue.0.onlySecond", true)
	p.shows("thread.turns.0.cut", "Stopped by you")
	// Marshal ended both.
	c.set(func() { c.turn.EndedByMarshal = true })
	_, p = openWith(t, needs)
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	p.shows("conversation.queue.0.onlySecond", false)
	p.shows("thread.turns.0.cut", "Marshal was closed before the reply was done")
}

func TestAnEngineWithoutANameIsWrittenLikeOne(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("names", "console-engines.js")
	b.says(`names.engineName("played") + "."`, "Played.")
}
