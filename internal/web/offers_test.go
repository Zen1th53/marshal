package web_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// A page that begins offers the conversation that was used last, by its name, and one
// press opens it. A pinned one that is older is not the last one.
func TestGoOnWithTheLastConversation(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	var gone atomic.Bool
	long := "Write the opening hours of the shop for phones first"
	needs.Conversation.Conversations = func() ([]web.Summary, error) {
		all := []web.Summary{{ID: "pinned", Title: "Kept at the top", Last: time.Unix(1, 0), Pinned: true}}
		if !gone.Load() {
			all = append(all, web.Summary{ID: "kept-1", Title: long, Last: time.Unix(9, 0)}, web.Summary{ID: "kept-2", Last: time.Unix(10, 0)})
		}
		return all, nil
	}
	_, p := openWith(t, needs)
	p.shows("conversation.last.id", "kept-1")
	b, draw := drawn(t, p)
	b.says(`document.querySelector("#console-starts").firstChild.textContent`, "Go on with: Write the opening hours of the shop for…")
	b.says(`document.querySelector(".go-on").title`, long)
	b.run(`document.querySelector(".go-on").click()`)
	p.shows("thread.turns.0.prompt", "Old words")
	p.shows("conversation.last", nil)
	draw()
	b.says(`document.querySelector("#console-starts").hidden`, "true")

	gone.Store(true)
	p.json("POST", "/api/conversation", fields{"action": "new", "request": "r-new"})
	p.shows("conversation.last.id", "pinned")
	draw()
	b.says(`document.querySelectorAll(".go-on").map(n => n.textContent).join()`, "Go on with: Kept at the top")
	b.calm()
}

// Work that waits stands first, whenever it was told, and what became of the settings last.
func TestWorkIsToldFirst(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	notices := make(chan web.Notice)
	needs.Conversation.Told = func(context.Context) <-chan web.Notice { return notices }
	_, p := openWith(t, needs)
	notices <- web.Notice{ID: "settings", Text: "The settings came along.", Place: web.ToSettings}
	notices <- web.Notice{ID: "memory", Text: "1 waits.", Place: web.ToMemory}
	notices <- web.Notice{ID: "open", Text: "Another one is open."}
	notices <- web.Notice{ID: "work", Text: "Finished work waits.", Place: web.ToBranches}
	board := p.shows("told.3.text", "The settings came along.")
	for i, want := range []string{"Finished work waits.", "1 waits.", "Another one is open."} {
		if got := at(board, "told."+string(rune('0'+i))+".text"); got != want {
			t.Errorf("notice %d is %v, not %q", i, got, want)
		}
	}
}

// What was refused or failed is not listed like what was done, and the same step of both
// models is there twice.
func TestStepsSayWhatBecameOfThem(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	_, p := openWith(t, o.needs())
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.sendTo(o, "Change it")
	step := func(second bool, a web.Activity) web.Event {
		return web.Event{Kind: web.ActivityStep, Second: second, Activity: a}
	}
	// Both within one second.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	o.say(step(false, web.Activity{ID: "1", Title: "Change a.md", State: web.ActivityDone}),
		step(true, web.Activity{ID: "1", Title: "Change a.md", State: web.ActivityFailed, Declined: true}),
		step(false, web.Activity{ID: "2", Title: "Run it", State: web.ActivityFailed}), finished(false), finished(true))
	o.end()
	board := p.shows("steps.items.2.at", at(p.shows("console.run", "ready"), "steps.items.2.at"))
	if at(board, "steps.items.2") == nil || at(board, "steps.items.3") != nil {
		t.Fatalf("the steps are %v", at(board, "steps.items"))
	}

	b, _ := drawn(t, p)
	b.js.Set("steps", at(board, "steps"))
	b.module("logs", "console-logs.js")
	b.module("activity", "console-activity.js")
	b.run(`globalThis.host = document.createElement("div"); logs.mountConsoleLogs(host, {steps})`)
	b.says(`host.textContent`, "Change a.md, refused", "Run it, failed")
	b.says(`activity.stream({steps}).map(one => one.text + ":" + one.said + ":" + one.tone).sort().join("|")`, "Change a.md::|Change a.md:It was refused:|Run it:It failed:warn")
	b.says(`String(new Set(activity.stream({steps}).map(one => one.key)).size)`, "3")
	b.calm()
}

// The heading does not send the user away from a question that is answered right here.
func TestTheHeadingSaysWhereToAnswer(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("cards", "console-waits.js")
	b.run(`globalThis.host = document.createElement("div"); document.body.append(host);
	  const box = cards.mountWaits(host, () => {}, () => {}), word = {place: "memory", id: "m", name: "Phones first"};
	  globalThis.title = wait => { box.update([wait, word], {lead: "", talking: false, card: false}); return host.querySelector("h2").textContent; };`)
	b.says(`title({place: "tasks", id: "r", name: "Page", text: "Run it?", blocks: true, choices: [{id: "y", label: "Yes"}]})`, "1 question waits for your answer, 1 more waits for your word")
	b.says(`title({place: "chat", id: "c", name: "Page", text: "Run it?", blocks: true})`, "1 question waits in another place, 1 more waits for your word")
	b.calm()
}

// A quotation is drawn as one, with what stands in it, and its signs are not shown.
func TestAQuotationIsRead(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.script("console-reading.js")
	b.run(`globalThis.tree = list => list.map(n => n.tag ? n.tag + "(" + (n.children ? tree(n.children) : n.text) + ")" : n.text).join("")`)
	for raw, want := range map[string]string{
		"It says:\n> We **open**.\n> - bread\n>\n> > Again\n\nEnd": "blockquote(We strong(open).",
		"> one\n> two":         "blockquote(one\ntwo)",
		"a > b":                "a > b",
		"```\n> code\n```":     "> code",
		">":                    "",
		"> > > > > > too deep": "too deep",
	} {
		b.js.Set("raw", raw)
		got := b.says(`tree(consoleReading(raw))`, want)
		if strings.HasPrefix(raw, "It says") && (strings.Contains(got, ">") || strings.Count(got, "blockquote(") != 2 || !strings.HasSuffix(got, "End")) {
			t.Errorf("it reads %q", got)
		}
	}
	b.calm()
}

// After the list of conversations is closed the keys belong to the message box again, and
// stay there when another conversation is opened: Esc stops its reply.
func TestTheKeysComeBackFromTheList(t *testing.T) {
	t.Parallel()
	_, p := openWith(t, newOutside().needs())
	b, draw := drawn(t, p)
	b.run(`document.querySelector("#console-composer").querySelector("textarea").focus()`)
	p.json("POST", "/api/conversation", fields{"action": "resume", "target": "kept-1"})
	p.shows("thread.turns.0.prompt", "Old words")
	draw()
	box := `document.activeElement === document.querySelector("#console-composer").querySelector("textarea")`
	b.says(box, "true")

	b.module("list", "console-sessions.js")
	b.run(`globalThis.at = document.createElement("div"); document.body.append(at);
	  const make = (tag, cls, text) => { const n = document.createElement(tag); if (cls) n.className = cls; if (text) n.textContent = text; return n; };
	  const talks = list.createConsoleSessions(at, make, (text, press) => { const b = make("button", "", text); b.onclick = press; return b; }, async () => ({sessions: []}));
	  document.activeElement.blur(); talks.open("x"); press(at, "Close")`)
	b.says(box, "true")
	b.calm()
}
