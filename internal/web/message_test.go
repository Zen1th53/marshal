package web_test

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// Remove counts with the first press, and one more brings the message back to its place.
func TestARemovedMessageComesBack(t *testing.T) {
	t.Parallel()
	o := newOutside()
	_, p := openWith(t, o.needs())
	b := newBrowser(t)
	feed := b.whole(p)
	feed()
	p.tell(map[string]any{"action": "send", "text": "wait"})
	p.shows("thread.turns.0.thinking", true)
	p.tell(map[string]any{"action": "send", "text": "first"})
	p.tell(map[string]any{"action": "send", "text": "then"})
	p.waitFor("both messages", func() bool { return p.waits() == "first | then" })
	feed()
	b.turns(feed)
	b.run(`press(document.querySelector(".console-delivery"), "Remove: first")`)
	p.waitFor("the message to go", func() bool { return p.waits() == "then" })
	b.says(`document.querySelector(".console-delivery").textContent`, "Removed.", "Bring it back")
	b.run(`press(document.querySelector(".console-delivery"), "Bring it back")`)
	p.waitFor("the message to come back", func() bool { return p.waits() == "first | then" })
	b.calm()
}

// A message that the user sends brings the page to its end, wherever it was read.
func TestASentMessageShowsTheEnd(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("consoleNames", "console-engines.js")
	b.script("console-marks.js", "console-ask.js", "console-particles.js", "console-living.js", "console-level.js", "console-thread-turn.js", "console-reading.js", "console-thread.js")
	b.run(`globalThis.host = document.createElement("div"); globalThis.thread = createConsoleThread(); host.append(thread.element); document.body.append(host);
	  thread.update({turns: [{id: "t1", state: "complete", prompt: "Hello", blocks: []}]});
	  globalThis.port = host.querySelector(".ct-viewport"); Object.defineProperty(port, "scrollHeight", {value: 900, configurable: true}); Object.defineProperty(port, "clientHeight", {value: 100, configurable: true});
	  port.scrollTop = 800; port.dispatchEvent(new Event("scroll")); port.scrollTop = 200; port.dispatchEvent(new Event("scroll"));
	  thread.update({turns: [{id: "t1", state: "complete", prompt: "Hello", blocks: []}, {id: "t2", state: "streaming", prompt: "Other", blocks: []}]})`)
	b.says(`port.scrollTop`, "200")
	b.run(`thread.sent("More")`)
	b.says(`port.scrollTop`, "900")
	b.calm()
}

// A conversation opens at its end also when the page takes its place anew around it: the
// view gets more room, which moves it up, and then less. What the reader moves stays.
func TestAConversationOpensAtItsEnd(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("consoleNames", "console-engines.js")
	b.script("console-marks.js", "console-ask.js", "console-particles.js", "console-living.js", "console-level.js", "console-thread-turn.js", "console-reading.js", "console-thread.js")
	b.run(`globalThis.host = document.createElement("div"); globalThis.thread = createConsoleThread(); host.append(thread.element); document.body.append(host);
	  globalThis.port = host.querySelector(".ct-viewport"); globalThis.top = 0; globalThis.long = 900; globalThis.high = 300;
	  globalThis.most = () => long - high;
	  Object.defineProperty(port, "scrollHeight", {get: () => long}); Object.defineProperty(port, "clientHeight", {get: () => high});
	  Object.defineProperty(port, "scrollTop", {get: () => top = Math.min(top, most()), set: to => { top = Math.max(0, Math.min(to, most())); }});
	  globalThis.turns = [{id: "t1", state: "complete", prompt: "Hello", blocks: []}];
	  thread.update({turns})`)
	b.says(`port.scrollTop`, "600")
	b.run(`high = 400; port.scrollTop; high = 340; port.dispatchEvent(new Event("scroll")); long = 960; thread.update({turns})`)
	b.says(`port.scrollTop + " " + host.querySelector(".ct-jump").hidden`, "620 true")
	b.run(`port.scrollTop = 200; port.dispatchEvent(new Event("scroll")); long = 1000; thread.update({turns})`)
	b.says(`port.scrollTop + " " + host.querySelector(".ct-jump").hidden`, "200 false")
	b.calm()
}

// On a phone what waits elsewhere takes one line of a conversation, and the box does not
// repeat the heading.
func TestWhatWaitsIsOneLineOnAPhone(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.script("console-ask.js")
	b.run(`globalThis.matchMedia = q => ({matches: q.includes("719"), addEventListener() {}, removeEventListener() {}})`)
	b.module("cards", "console-waits.js")
	b.run(`globalThis.host = document.createElement("div"); document.body.append(host);
	  globalThis.box = cards.mountWaits(host, () => {}); globalThis.one = {place: "tasks", id: "r", name: "Greeting", text: "Finished."};
	  globalThis.hid = s => host.querySelector(s).hidden;
	  box.update([one], {lead: "One thing waits for your word.", talking: true})`)
	b.says(`[hid("ul"), hid("h2"), hid(".cw-fold"), host.querySelector(".cw-fold").textContent].join()`, "true,true,false,Show what waits for your word")
	b.run(`press(host, "Show what waits for your word")`)
	b.says(`[hid("ul"), host.querySelector(".cw-fold").textContent].join()`, "false,Hide what waits for your word")
	b.run(`box.update([one, {place: "chat", id: "c", name: "Other", text: "Which?", blocks: true}], {lead: "Marshal is working.", talking: false})`)
	b.says(`[hid("ul"), hid("h2"), hid(".cw-fold")].join()`, "false,false,true")
	b.run(`globalThis.many = [{...one, blocks:true, start:true, choices:[{label:"Start"}]}, {...one, id:"two", blocks:true}, one];
	  box.update(many, {talking:true}); timers()`)
	b.says(`host.querySelectorAll("li").filter(n => !n.hidden).length + ":" + hid("ul")`, "1:false")
	b.run(`press(host, "Show all 3")`)
	b.says(`host.querySelectorAll("li").filter(n => !n.hidden).length`, "3")
	b.run(`press(host, "Show fewer"); box.update(many, {talking:true, card:true})`)
	b.says(`hid("ul")`, "true")
	b.calm()
}

// A plan does not name the engine's own folder, and no tool has a raw name.
func TestAPlanNamesNoFolderOfTheEngine(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.script("console-ask.js")
	b.js.Set("plan", "# Prices\n- Change price.go\n- Notes in /home/a/.claude/plans/quiet-tea.md.")
	b.says(`consoleAsk.read("Claude wants to go on with this plan:", plan).plan`, "# Prices", "its own notes.")
	b.says(`consoleAsk.title("Task") + "|" + consoleAsk.title("Skill")`, "Give a piece of work to a helper|Use one of its skills")
}

// While the engine is being set up, nothing says that it has no models.
func TestAnEmptyListIsStillComing(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Conversation.Engines = func(context.Context) ([]web.Engine, error) {
		return []web.Engine{{ID: "claude", Models: []web.Model{}, Coming: "Marshal is installing the adapter."}}, nil
	}
	_, p := openWith(t, needs)
	p.shows("conversation.facts.coming", "Marshal is installing the adapter.")
}

// In the list that every window sees the message is added anew and moved to
// its place, and without a running reply its words go back to the message box.
func TestARemovedMessageComesBackToTheSharedList(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "send", "text": "wait"})
	p.shows("thread.turns.0.thinking", true)
	p.tell(map[string]any{"action": "send", "text": "first"})
	p.tell(map[string]any{"action": "send", "text": "then"})
	p.waitFor("both messages", func() bool { return p.waits() == "first | then" })
	revision := func() any {
		return p.json("GET", "/api/board", nil)["conversation"].(fields)["queue"].([]any)[0].(fields)["revision"]
	}
	if r := p.tell(map[string]any{"action": "remove", "message": "m1", "revision": revision()}); r.Status != "done" {
		t.Fatalf("not removed: %+v", r)
	}
	p.waitFor("the message to go", func() bool { return p.waits() == "then" })
	if r := p.tell(map[string]any{"action": "bring-back", "message": "m1"}); r.Status != "done" || r.Message != "" {
		t.Fatalf("not brought back: %+v", r)
	}
	p.waitFor("the message in its place", func() bool { return p.waits() == "first | then" })
	open := at(p.json("GET", "/api/board", nil), "conversation.id")
	p.says(p.json("POST", "/api/conversation", fields{"action": "bring-back", "message": "m1", "request": "again", "conversation": open}), "refused", "any more")

	p.tell(map[string]any{"action": "remove", "message": "m3", "revision": revision()})
	p.waitFor("the message to go again", func() bool { return p.waits() == "then" })
	o.stopped <- ""
	p.shows("console.run", "ready")
	p.rests()
	if r := p.tell(map[string]any{"action": "bring-back", "message": "m3"}); r.Status != "done" || r.Message != "first" {
		t.Errorf("without a reply it is not given back to the box: %+v", r)
	}
	if p.waits() != "then" {
		t.Errorf("there waits %s", p.waits())
	}
}
