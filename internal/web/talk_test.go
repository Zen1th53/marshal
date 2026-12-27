package web_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// Words added to a running reply stand there as the user's own.
func TestWordsAddedToAReply(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	events := make(chan web.Event, 4)
	needs.Conversation.Send = func(context.Context, web.Message) <-chan web.Event { return events }
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "send", "text": "Begin"})
	events <- web.Event{Kind: web.TextPiece, Text: "I look.", Conversation: "kept-1"}
	p.shows("thread.turns.0.blocks.0.text", "I look.")
	events <- web.Event{Kind: web.Added, Added: &web.AddedWords{Text: "Only Go"}}
	events <- web.Event{Kind: web.Added, Added: &web.AddedWords{Text: "From the terminal", Files: []web.File{{Name: "a.txt"}}}}
	board := p.shows("thread.turns.0.blocks.2.text", "From the terminal · With a.txt")
	if at(board, "thread.turns.0.blocks.1.kind") != "added" || at(board, "thread.turns.0.blocks.1.text") != "Only Go" || at(board, "thread.turns.0.blocks.3") != nil {
		t.Errorf("the reply is %v", at(board, "thread.turns.0.blocks"))
	}
	b := newBrowser(t)
	feed := b.whole(p)
	for range 4 {
		feed()
		b.run(`timers()`)
	}
	b.says(`document.querySelector("#console-thread").querySelectorAll(".ct-prompt").map(n => n.textContent).join("|")`, "Only Go", "From the terminal", "added to the running reply")
	b.calm()
	close(events)
}

// Going back makes a new conversation, opens it and gives the message back.
func TestCopiesAndTalksFromElsewhere(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	copied := make(chan string, 4)
	needs.Conversation.Copy = func(conversation, before string) (web.Copied, error) {
		copied <- conversation + "/" + before
		return web.Copied{ID: "kept-3", Text: "Old words", Files: []web.File{{Name: "a.txt"}}}, nil
	}
	needs.Conversation.Elsewhere = func(context.Context) ([]web.Talk, []string, error) {
		return []web.Talk{{ID: "out-1", Title: "In the engine itself", Engine: "claude", Last: time.Now()}, {Title: "Closed", Engine: "codex"}}, []string{"One could not be read."}, nil
	}
	_, p := openWith(t, needs)
	p.json("POST", "/api/conversation", fields{"action": "resume", "target": "kept-1"})
	board := p.shows("thread.turns.0.prompt", "Old words")
	if at(board, "conversation.facts.can.copy") != true {
		t.Fatal("the page does not know that it can go back")
	}
	b := newBrowser(t)
	feed := b.whole(p)
	for range 4 {
		feed()
		b.run(`timers()`)
	}
	// The box of the new conversation reads the draft that is kept for the project.
	b.run(`{ const kept = {}; sessionStorage.setItem = (k, v) => { kept[k] = v; }; sessionStorage.getItem = k => k in kept ? kept[k] : "session"; }`)
	b.run(`press(document.querySelector("#console-thread"), "Begin anew from here")`)
	if got := <-copied; got != "kept-1/1" {
		t.Errorf("copied was %s", got)
	}
	feed()
	b.says(`document.querySelector("#feedback").textContent`, "This is a new conversation", "a.txt")
	b.says(`document.querySelector("#console-composer").querySelector("textarea").value`, "Old words")
	// It has been read after a while, and goes by itself.
	b.run(`document.querySelector("#feedback").animate = null; timers()`)
	if got := b.says(`document.querySelector("#feedback").textContent`); strings.Contains(got, "new conversation") {
		t.Errorf("the notice stays: %s", got)
	}

	list := p.json("POST", "/api/conversation", fields{"action": "sessions"})
	if list["others"] != true {
		t.Errorf("the list says %v", list)
	}
	list = p.json("POST", "/api/conversation", fields{"action": "elsewhere"})
	if at(list, "sessions.0.provider") != "claude" || at(list, "sessions.1.id") != "" || at(list, "notes.0") != "One could not be read." {
		t.Errorf("the talks from elsewhere are %v", list)
	}
	p.json("POST", "/api/conversation", fields{"action": "copy", "target": "kept-2"})
	if got := <-copied; got != "kept-2/" {
		t.Errorf("copied was %s", got)
	}
	b.run(`document.querySelector("dialog") && document.querySelector("dialog").remove();
	  globalThis.answers2 = {sessions: {status: "done", others: true, sessions: [{id: "k", title: "One", copy: true}]},
	    elsewhere: {status: "done", others: true, notes: ["One could not be read."], sessions: [{id: "", title: "Closed", provider: "codex", readOnly: true}]}, copy: {status: "done"}}`)
	b.module("talks", "console-sessions.js")
	b.run(`globalThis.slot = document.createElement("div"); globalThis.did = [];
	  const make = (tag, cls, text) => { const el = document.createElement(tag); el.className = cls || ""; if (text) el.textContent = text; return el; };
	  const button = (label, click) => { const el = make("button", "", label); el.addEventListener("click", click); return el; };
	  globalThis.dialog = talks.createConsoleSessions(slot, make, button, async body => { did.push(body.action + (body.target || "")); return answers2[body.action]; });
	  slot.querySelector("dialog").showModal = function () { this.open = true; }; slot.querySelector("dialog").close = function () { this.open = false; };
	  dialog.open("here")`)
	b.run(`press(slot, "Show those held without Marshal")`)
	b.says(`slot.textContent`, "One could not be read.", "Closed", "Codex", "It opens only in that engine")
	b.run(`press(slot, "Back to Marshal's conversations")`)
	b.run(`press(slot, "Copy")`)
	b.says(`did.join()`, "copyk")
	b.calm()
}

// A notice that comes while the window is open is shown, once, and stays when it came
// after the ones that the user closed.
func TestNoticesThatCome(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	news := make(chan string)
	needs.Conversation.News = func(context.Context) <-chan string { return news }
	_, p := openWith(t, needs)
	news <- "First."
	news <- "First."
	news <- "Second."
	if board := p.shows("notices.1", "Second."); at(board, "notices.2") != nil {
		t.Errorf("the notices are %v", board["notices"])
	}
	p.json("POST", "/api/conversation", fields{"action": "noticed", "value": "1"})
	p.shows("notices", []any{"Second."})
}

// A computer without degrees says its heat in words, and a warning is told as it came.
func TestHeatAndLoad(t *testing.T) {
	b := newBrowser(t)
	b.module("health", "console-health.js")
	b.run(`globalThis.slot = document.createElement("div");
	  health.renderHealth(slot, {view: "host", now: Date.now(), frame: {system: {at: new Date().toISOString(), cpuPct: 97, heat: "raised", history: [],
	    warnings: [{kind: "load", reason: "The processor is full", reading: "97%", advice: "Let one worker end first"}]}}})`)
	b.says(`slot.textContent`, "The processor is full: 97%.", "Let one worker end first.", "Raised", "This computer tells no degrees")
	b.calm()

	needs := newOutside().needs()
	needs.Computer.Read = func(context.Context) (web.Reading, error) {
		return web.Reading{Heat: "high", Devices: []web.ComputerDevice{{Name: "RTX 4090", Busy: number(40), Temperature: number(62), Space: &web.Space{Used: 3e9, Total: 24e9}}, {Name: "/Volumes/Films"}}, Warnings: []web.ComputerWarning{{Kind: "load", Reason: "Busy"}}}, nil
	}
	_, p := openWith(t, needs)
	if board := p.shows("system.heat", "high"); at(board, "system.warnings.0.reason") != "Busy" {
		t.Errorf("the computer says %v", board["system"])
	} else {
		said, _ := json.Marshal(board)
		b.run(`health.renderHealth(slot, {view: "host", now: Date.now(), frame: ` + string(said) + `})`)
		b.says(`slot.textContent`, "RTX 409062 °C · 40% in use · 3 of 24 GB", "/Volumes/FilmsIt does not say more")
	}
	if strings.TrimSpace(b.says(`slot.textContent`)) == "" {
		t.Error("nothing is drawn")
	}
}
