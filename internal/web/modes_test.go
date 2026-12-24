package web_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// modesOutside plays two engines whose modes share an ID, and one that has not
// told its modes yet.
func modesOutside(o *outside) web.Needs {
	needs := o.needs()
	needs.Engines = func(context.Context) ([]web.Engine, error) {
		one := func(id string) []web.Model { return []web.Model{{ID: id, Name: id}} }
		return []web.Engine{
			{ID: "claude", Model: "opus", Models: one("opus"), Modes: []web.Mode{
				{ID: "auto", Name: "Auto", About: "Decides by itself what to ask"},
				{ID: "default", Name: "Always Ask", About: "Asks each time", Start: true},
				{ID: "plan", Name: "Plan Mode", About: "Only plans"}}},
			{ID: "codex", Model: "gpt", Models: one("gpt"), Modes: []web.Mode{
				{ID: "read-only", Name: "Read Only", Start: true}, {ID: "auto", Name: "Agent"}}},
			{ID: "agy", Model: "neon", Models: one("neon")},
		}, nil
	}
	return needs
}

func modeIs(want string) func(frame) bool {
	return func(f frame) bool {
		return f.Conversation.Facts.Mode.Current == want && f.Conversation.Facts.Turn == nil && len(f.Conversation.Facts.Model.Options) > 0
	}
}

func (o *outside) last() web.Message {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.got) == 0 {
		return web.Message{}
	}
	return o.got[len(o.got)-1]
}

// The permission mode is the engine's own: it goes with the next message, counts
// for one conversation and one engine, and follows what the engine changes.
func TestPermissionModes(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := modesOutside(o)
	report := make(chan web.Event)
	needs.Send = func(_ context.Context, m web.Message) <-chan web.Event {
		o.mu.Lock()
		o.got = append(o.got, m)
		o.mu.Unlock()
		out := make(chan web.Event)
		go func() {
			defer close(out)
			for e := range report {
				e.Conversation = "kept-1"
				out <- e
				if e.Kind == web.Finished {
					return
				}
			}
		}()
		return out
	}
	needs.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{ID: "1", Text: "Old", Engine: "claude", State: web.TurnFinished, Mode: "auto"}}, nil
	}
	var mu sync.Mutex
	starts := map[string]string{"codex": "gone"}
	needs.Conversation.StartModes = func() map[string]string { mu.Lock(); defer mu.Unlock(); return starts }
	needs.Settings.Settings = func(context.Context) ([]web.SettingGroup, error) { return nil, nil }
	needs.Settings.Set = func(_ context.Context, id, option string) error {
		mu.Lock()
		defer mu.Unlock()
		starts = map[string]string{id: option}
		return nil
	}
	_, p := openWith(t, needs)
	f := p.until("the start mode", modeIs("default"))
	chat := f.Conversation.ID
	ask := func(action, provider, value string) fields {
		return p.json("POST", "/api/conversation/provider", fields{"conversation": chat, "request": "ask-" + action + provider + value, "action": action, "provider": provider, "value": value})
	}
	say := func(text, mode string) {
		t.Helper()
		o.mu.Lock()
		before := len(o.got)
		o.mu.Unlock()
		if code, r := p.act(p.now(f), "say", map[string]any{"action": "say", "text": text}); code != 200 || r.Status != "done" {
			t.Fatalf("not sent: %d %+v", code, r)
		}
		p.until("the reply", func(f frame) bool { return f.Conversation.Facts.Turn != nil })
		// The page shows the message a moment before the engine has it.
		p.waitFor("the message at the engine", func() bool { o.mu.Lock(); defer o.mu.Unlock(); return len(o.got) > before })
		if got := o.last(); got.Mode != mode {
			t.Fatalf("%q went out in the mode %q, not %q", text, got.Mode, mode)
		}
	}

	// Nobody chose: the engine's own start mode is left to the engine.
	say("one", "")
	report <- web.Event{Kind: web.ModeChanged, Mode: "plan"}
	report <- web.Event{Kind: web.Finished}
	f = p.until("the engine's change", modeIs("plan"))
	say("two", "plan")

	// What is picked meanwhile is for the next message, whatever the engine tells.
	p.says(ask("mode", "claude", "auto"), "done")
	report <- web.Event{Kind: web.ModeChanged, Mode: "default"}
	report <- web.Event{Kind: web.Finished}
	f = p.until("the pick", modeIs("auto"))
	say("three", "auto")
	report <- web.Event{Kind: web.Finished}

	// Another engine has its own modes, also where an ID is the same. A saved mode
	// that it does not have is not used.
	p.says(ask("model", "codex", "gpt"), "done")
	f = p.until("the other engine", modeIs("read-only"))
	p.says(p.json("POST", "/api/conversation/provider", fields{"conversation": chat, "request": "ask-shared-id", "action": "mode", "provider": "claude", "value": "auto"}), "refused", "not offered now")
	p.says(ask("mode", "codex", "plan"), "refused", "not offered now")
	say("four", "read-only")
	report <- web.Event{Kind: web.Finished}
	p.until("its end", modeIs("read-only"))
	p.says(ask("model", "agy", "neon"), "done")
	p.until("no mode", modeIs(""))
	if at(p.json("GET", "/api/board", nil), "conversation.facts.mode.options") != nil {
		t.Error("modes that are not known are listed")
	}

	// A new conversation starts as the settings say, a kept one goes on as it was.
	p.talk("/api/conversation", map[string]any{"action": "new"})
	p.talk("/api/conversation/provider", map[string]any{"conversation": p.until("a new one", func(f frame) bool { return f.Conversation.ID != chat }).Conversation.ID, "action": "model", "provider": "claude", "value": "opus"})
	p.until("nothing carried over", modeIs("default"))
	p.says(p.do("settings", "set", fields{"id": "claude", "option": "plan"}), "done")
	f = p.until("the setting", modeIs("plan"))
	chat = f.Conversation.ID
	say("five", "plan")
	report <- web.Event{Kind: web.Finished}
	p.until("its end", modeIs("plan"))
	p.talk("/api/conversation", map[string]any{"action": "resume", "target": "kept-7"})
	f = p.until("the kept mode", modeIs("auto"))
	chat = f.Conversation.ID
	say("six", "auto")
	report <- web.Event{Kind: web.Finished}

	// A changed setting leaves a conversation as it is, until its engine changes.
	to := func(engine, model string) {
		p.talk("/api/conversation/provider", map[string]any{"conversation": chat, "action": "model", "provider": engine, "value": model})
	}
	p.until("its end", modeIs("auto"))
	to("codex", "gpt")
	f = p.until("the other engine", modeIs("read-only"))
	say("seven", "")
	report <- web.Event{Kind: web.Finished}
	p.until("its end", modeIs("read-only"))
	p.says(p.do("settings", "set", fields{"id": "codex", "option": "auto"}), "done")
	if got := at(p.json("GET", "/api/board", nil), "conversation.facts.mode.current"); got != "read-only" {
		t.Errorf("the setting changed the conversation to %v", got)
	}
	to("claude", "opus")
	to("codex", "gpt")
	p.shows("conversation.facts.provider", "codex")
	p.shows("conversation.facts.mode.current", "auto")
}

// A mode that was picked in an empty conversation keeps its engine there, whatever
// new conversations start with from now on.
func TestAPickedModeKeepsItsEngine(t *testing.T) {
	t.Parallel()
	needs := modesOutside(newOutside())
	var mu sync.Mutex
	engine := "claude"
	needs.Conversation.Start = func() (string, string, string) { mu.Lock(); defer mu.Unlock(); return engine, "", "" }
	needs.Settings.Settings = func(context.Context) ([]web.SettingGroup, error) { return nil, nil }
	needs.Settings.Set = func(_ context.Context, _, option string) error {
		mu.Lock()
		defer mu.Unlock()
		engine = option
		return nil
	}
	_, p := openWith(t, needs)
	f := p.until("the start mode", modeIs("default"))
	p.talk("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "mode", "provider": "claude", "value": "plan"})
	p.says(p.do("settings", "set", fields{"id": "engine", "option": "codex"}), "done")
	board := p.json("GET", "/api/board", nil)
	if at(board, "conversation.facts.provider") != "claude" || at(board, "conversation.facts.mode.current") != "plan" {
		t.Errorf("the pick is gone: %v", at(board, "conversation.facts"))
	}
}

// The menu shows the engine's words and nothing else; Marshal's own Auto stands
// locked in Functions.
func TestPermissionMenu(t *testing.T) {
	t.Parallel()
	o := newOutside()
	_, p := openWith(t, modesOutside(o))
	p.until("the engines", modeIs("default"))
	b := newBrowser(t)
	feed := b.whole(p)
	draw := func() {
		for range 3 {
			feed()
			b.run(`timers()`)
		}
	}
	draw()
	b.run(`globalThis.entry = document.querySelector(".cp-pick-mode"); globalThis.menu = () => document.querySelector(".cp-dialog[data-kind=mode]")`)
	b.says(`entry.querySelector(".cp-value").textContent + entry.hidden`, "Always Askfalse")
	b.run(`entry.click()`)
	b.says(`menu().querySelectorAll(".cp-row").map(n => n.querySelector("strong").textContent + ":" + n.querySelector(".cp-meaning").textContent + ":" + n.getAttribute("aria-selected")).join("|") + "|" + menu().querySelector(".cp-hint").textContent`,
		"Auto:Decides by itself what to ask:false|Always Ask:Asks each time:true|Plan Mode:Only plans:false|It counts for this conversation only.")
	if got := b.says(`menu().textContent`); strings.Contains(got, "Marshal") || strings.Contains(got, "Soon") {
		t.Errorf("the menu shows something of Marshal's: %s", got)
	}
	b.run(`menu().querySelectorAll(".cp-row")[2].click()`)
	draw()
	b.says(`entry.querySelector(".cp-value").textContent + menu().open`, "Plan Modefalse")

	// Another engine: its own modes, and nothing where they are not known.
	id := at(p.json("GET", "/api/board", nil), "conversation.id")
	pick := func(engine, model string) {
		p.talk("/api/conversation/provider", map[string]any{"conversation": id, "action": "model", "provider": engine, "value": model})
		draw()
	}
	pick("codex", "gpt")
	b.says(`entry.querySelector(".cp-value").textContent`, "Read Only")
	b.run(`entry.click()`)
	b.says(`menu().querySelectorAll(".cp-row").map(n => n.querySelector("strong").textContent).join()+"."`, "Read Only,Agent.")
	b.run(`menu().dispatchEvent(new Event("cancel"))`)
	pick("agy", "neon")
	b.says(`"[" + entry.querySelector(".cp-value").textContent + "]" + entry.hidden`, "[]true")

	b.run(`document.querySelector(".cc-functions").click(); globalThis.auto = document.querySelectorAll(".console-functions dialog button").filter(n => n.hasAttribute("data-locked"))`)
	b.says(`auto.length + auto[0].getAttribute("aria-label")`, "1Marshal's Auto · Soon")
	b.run(`auto[0].click()`)
	b.says(`document.querySelector("#feedback").textContent`, "Marshal's Auto is coming soon.")
	b.calm()
}
