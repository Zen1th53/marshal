package web_test

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// A question in a conversation that is not open is told, opened with one press
// and answered there.
func TestWaitsElsewhere(t *testing.T) {
	t.Parallel()
	o, ended := newOutside(), time.Now()
	needs := o.needs()
	needs.Conversation.Waiting = func() ([]web.Waiting, error) {
		return []web.Waiting{{Conversation: "kept-1", Title: "Older words", Question: "Older?"}, {Conversation: "kept-9", Title: "The other window", Question: "Which port?"}}, nil
	}
	needs.Work = web.WorkNeeds{Accept: func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil },
		Runs: func() ([]web.Run, error) {
			return []web.Run{{ID: "r1", Task: web.Task{Title: "Greeting"}, State: web.RunFinished, Ended: ended},
				{ID: "r2", Task: web.Task{Title: "Farewell"}, State: web.RunFailed, Ended: ended}}, nil
		}}
	needs.Map = web.MapNeeds{
		Show: func(web.MapLook) (web.Drawing, error) {
			return web.Drawing{Revision: 2, Digest: "two", Parts: []web.MapBox{{ID: "store", Name: "Store"}}}, nil
		},
		Accept: func(int, string) error { return nil },
	}
	_, p := openWith(t, needs)
	// A failure before the answer must not hold the window open.
	t.Cleanup(func() {
		select {
		case o.answered <- "n":
		case <-time.After(100 * time.Millisecond):
		}
	})
	first := p.until("the engines", func(f frame) bool { return f.Conversation.Facts.Provider == "claude" })
	p.talk("/api/conversation/provider", map[string]any{"conversation": first.Conversation.ID, "action": "send", "text": "First words\nand more"})
	p.shows("decision.lines.0.text", "Change it?")
	p.shows("console.attention.remaining", 1)
	p.talk("/api/conversation", map[string]any{"action": "new"})
	p.shows("waits.0.id", "kept-1")
	board := p.shows("waits.3.id", "r1")
	for path, want := range map[string]any{"waits.0.name": "First words", "waits.0.text": "Change it?", "waits.0.blocks": true, "waits.1.id": "kept-9",
		"waits.2.place": "architecture", "waits.2.blocks": false} {
		if got := at(board, path); got != want {
			t.Errorf("%s is %v, not %v", path, got, want)
		}
	}

	b := newBrowser(t)
	feed := b.whole(p)
	for range 4 {
		feed()
		b.run(`timers()`)
	}
	b.says(`document.querySelector("#console-waits").textContent`, "2 questions wait in another place, 2 more wait for your word", "First words", "Which port?", "Show all 4")
	b.says(`document.title`, "2 need you")
	b.says(`document.querySelector('[data-section="architecture"]').getAttribute("aria-label")`, "waits for your Accept")
	b.run(`press(document.querySelector("#console-waits"), "Open the conversation: First words")`)
	p.shows("decision.lines.0.text", "Change it?")
	feed()
	b.says(`document.querySelector("#console-attention").textContent`, "Change it?")
	b.calm()
	o.answered <- "y"
	p.shows("ended.0.name", "First words")
}

// A card with others behind it says how many wait. One press shows that there are more, the
// next one brings the card back, and neither answers anything.
func TestOthersBehindTheCard(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	needs.Conversation.Waiting = func() ([]web.Waiting, error) {
		return []web.Waiting{{Conversation: "kept-8", Title: "One window", Question: "Which name?"}, {Conversation: "kept-9", Title: "The other window", Question: "Which port?"}}, nil
	}
	_, p := openWith(t, needs)
	t.Cleanup(func() {
		select {
		case o.answered <- "n":
		case <-time.After(100 * time.Millisecond):
		}
	})
	first := p.until("the engines", func(f frame) bool { return f.Conversation.Facts.Provider == "claude" })
	p.talk("/api/conversation/provider", map[string]any{"conversation": first.Conversation.ID, "action": "send", "text": "First words"})
	p.shows("decision.lines.0.text", "Change it?")
	p.shows("console.attention.remaining", 2)

	b := newBrowser(t)
	feed := b.whole(p)
	for range 4 {
		feed()
		b.run(`timers()`)
	}
	card := `document.querySelector("#console-attention").textContent`
	b.says(card, "Change it?", "3 wait for you")
	b.run(`press(document.querySelector("#console-attention"), "3 wait for you")`)
	b.says(card, "Everything that waits on you", "Marshal asks · Change it?", "Answer the first card. The next one then takes its place.")
	b.run(`press(document.querySelector("#console-attention"), "Back to the first card")`)
	b.says(card, "Change it?", "3 wait for you")
	b.calm()
	select {
	case o.answered <- "y":
	case <-time.After(5 * time.Second):
		t.Error("the question was answered by a look at the others")
	}
}

// While nobody looks, an end and a question are told once, and counted for the
// way back.
func TestAwayAndNotices(t *testing.T) {
	b := newBrowser(t)
	b.run(`write('<div id="console-return" hidden><span></span><button></button></div><div id="console-news"><span></span><button></button></div><button id="console-inbox"><span></span></button><div id="console-views"></div><div id="console-attention"></div><div id="console-waits"></div>');
	  globalThis.notes = [];
	  globalThis.Notification = class { constructor(title, more) { notes.push(more.body); } close() {} };
	  Notification.permission = "granted";
	  localStorage.getItem = key => key === "marshal-visit" || key.startsWith("marshal-visit-") ? null : key.endsWith("-sound") ? null : "on";`)
	b.module("made", "console-return.js")
	b.run(`globalThis.at = s => new Date(Date.parse("2026-01-02T10:00:00Z") + s * 1000).toISOString();
	  globalThis.tell = (s, more) => made.update({now: at(s), top: {project: "p", run: ""}, console: {}, activity: [], ended: [], waits: [], ...more});
	  tell(0, {ended: [{id: "old", kind: "build", state: "done", at: at(-60)}]});
	  document.hidden = true; document.dispatchEvent(new Event("visibilitychange"));
	  globalThis.later = {ended: [{id: "a", kind: "build", state: "done", at: at(5)}, {id: "b", kind: "build", state: "failed", at: at(6)}, {id: "c", kind: "reply", state: "done", at: at(7)}, {id: "old", kind: "build", state: "done", at: at(-60)}],
	    activity: [{at: at(8), kind: "merge", tone: "bad", text: "Merge failed: there is a conflict."}, {at: at(6), kind: "build", tone: "bad", text: "Build failed: no."}],
	    waits: [{place: "tasks", id: "r", text: "Run it?", blocks: true}]};
	  tell(9, later); tell(10, later)`)
	b.says(`notes.join("|") + "!"`, "A task is finished.|A task failed.|A reply is finished.|An error was reported. See Activity.|A question waits for your answer.!")
	b.run(`document.hidden = false; document.dispatchEvent(new Event("visibilitychange"))`)
	b.says(`document.querySelector("#console-return").textContent`, "While you were away: 1 reply finished, 1 task finished, 1 task failed, 1 error, 1 thing waits for you.")
	b.calm()
}
