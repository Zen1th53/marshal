package web_test

import (
	"strings"
	"testing"
)

// What is written and not sent stays with its conversation.
func TestAnUnsentTextStaysWithItsConversation(t *testing.T) {
	t.Parallel()
	_, p := openWith(t, newOutside().needs())
	b := newBrowser(t)
	feed := b.whole(p)
	b.run(`for (const [name, first] of [["sessionStorage", "session"], ["localStorage", null]]) {
		const kept = {}, store = globalThis[name];
		store.setItem = (k, v) => { kept[k] = String(v); }; store.removeItem = k => { delete kept[k]; };
		store.getItem = k => k in kept ? kept[k] : k.includes("draft") ? null : first;
	}`)
	b.turns(feed)
	box := `document.querySelector("#console-composer").querySelector("textarea")`
	write := func(text string) {
		b.run(`{ const box = ` + box + `; box.value = "` + text + `"; box.dispatchEvent(new Event("input", {bubbles: true})); }`)
	}
	stands := func(where, want string) {
		t.Helper()
		b.turns(feed)
		if got := b.says(box + `.value`); got != want {
			t.Errorf("%s: the box has %q, not %q", where, got, want)
		}
	}
	open := func(id string) { p.json("POST", "/api/conversation", fields{"action": "resume", "target": id}) }
	fresh := func(id string) {
		p.json("POST", "/api/conversation", fields{"action": "new", "request": id})
	}

	write("")
	open("kept-1")
	stands("a conversation", "")
	write("A draft that I did not send.")
	fresh("r1")
	stands("the new one", "")
	open("kept-2")
	stands("another one", "")
	open("kept-1")
	stands("the one it was written in", "A draft that I did not send.")

	// One in which nothing was said is not come back to: its text goes to the drafts.
	fresh("r2")
	stands("the next new one", "")
	write("Said nowhere")
	open("kept-2")
	stands("a conversation after it", "")
	b.says(`document.querySelector("#console-composer").textContent`, "was set aside", "Drafts (1)")
	fresh("r3")
	stands("a new one after that", "")
	b.run(`press(document.querySelector("#console-composer"), "Drafts (1)"); press(document.querySelector("#console-composer"), "Use: Said nowhere")`)
	stands("a used draft", "Said nowhere")
	b.calm()
}

// The box stays the same when its first message is kept or another engine goes on in it,
// and what was given back waits for the conversation it belongs to.
func TestTheTextGoesOnWithItsBox(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("consoleNames", "console-engines.js")
	b.script("console-marks.js", "console-ask.js", "console-particles.js", "console-living.js", "console-level.js", "console-thread-turn.js", "console-reading.js", "console-thread.js",
		"console-composer.js", "console-provider.js", "console-conversation.js")
	b.run(`globalThis.files = {}; globalThis.kept = {};
		createConsoleProvider.fileStore = () => ({load: async at => files[at], save: async (all, at) => { files[at] = all; }});`)
	b.run(strings.Replace(talkPage, `draft: () => ""`, `draft: (at, text) => text === undefined ? kept[at] || "" : (kept[at] = text)`, 1))
	b.run(`const show = (id, kept) => { const f = frame([]); f.conversation.id = id; if (kept) f.conversation.kept = kept; talk.update(f); };
		const area = () => at.dock.querySelector("textarea");
		const type = text => { area().value = text; area().dispatchEvent(new Event("input", {bubbles: true})); };
		files[""] = [{name: "a.txt", type: "text/plain", size: 3}];
		show("chat-1"); type("The next one")`)
	b.run(`show("chat-1", "k1")`)
	b.says(`JSON.stringify([area().value, kept])`, `["The next one",{"/p":"","/p k1":"The next one"}]`)
	b.says(`JSON.stringify([files[""], files[" k1"].length])`, `[[],1]`)
	b.run(`at.dock.dispatchEvent(new CustomEvent("marshal-draft", {detail: {text: "Given back", to: "chat-2"}}))`)
	b.says(`area().value`, "The next one")
	b.run(`show("chat-2", "k2")`)
	b.says(`JSON.stringify([area().value, kept["/p k1"], at.dock.textContent.includes("a.txt")])`, `["Given back","The next one",false]`)
	// The answer to a message comes when another conversation is shown already.
	b.run(`show("chat-3", "k1"); board.composer = {mount() {}, update: (f, state) => talkBox.update(state), dispose() {}}; globalThis.talkBox = null;
		const making = createConsoleComposer; createConsoleComposer = () => talkBox = making();
		let answer; board.provider.post = body => body.action === "send" ? new Promise(done => {
          if (body.conversation !== "chat-4") throw Error("Wrong conversation");
          answer = () => done({status: "done"});
        }) : Promise.resolve({status:"done"});
		show("chat-4", "k3"); type("Sent"); at.dock.querySelector(".cc-submit").click()`)
	b.run(`show("chat-5", "k2")`)
	b.run(`answer()`)
	b.says(`JSON.stringify([area().value, kept["/p k2"], kept["/p k3"]])`, `["Given back","Given back",""]`)
	// Marshal was started again, and counts from the beginning.
	b.run(`show("chat-2")`)
	b.says(`JSON.stringify([area().value, kept["/p k2"]])`, `["","Given back"]`)
	b.calm()
}

// Only what went into the project is counted as a merge.
func TestOnlyMergesAreCounted(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("activity", "console-activity.js")
	b.run(`const slot = document.createElement("div"), now = Date.parse("2026-01-02T10:00:00Z"); document.body.append(slot);
		const view = activity.mountConsoleView(slot, {now: () => now, show() {}});
		globalThis.count = (...lines) => {
			view.update({activity: lines.map(([text, kind], i) => ({id: "l" + i, at: "2026-01-02T09:5" + i + ":00Z", kind: kind || "merge", tone: "", text}))}, {now});
			const box = slot.querySelector(".av-merges");
			return box.hidden ? "none" : box.textContent;
		}`)
	declined := `["The work of “Write about tea.” was declined."], ["The work of “Say that it was merged into main.” was declined."], ["Putting aside of “A” finished."], ["The work of “B” was declined.", "decline"], ["Merge of “A” started."]`
	b.says(`count(`+declined+`) + "."`, "none.")
	b.says(`slot.textContent`, "Finished")
	b.says(`count(`+declined+`, ["The work of “A” was merged into main."], ["Merge of “B” finished."])`, "2 merges in the last hour")
	b.says(`count(["The work of “A” was merged into main."])`, "1 merge in")
	b.calm()
}

// Before any engine is known the window of the models says so, and names none.
func TestNoEngineIsNamedBeforeOneIsKnown(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("consoleNames", "console-engines.js")
	b.script("console-marks.js", "console-ask.js", "console-particles.js", "console-living.js", "console-level.js", "console-thread-turn.js", "console-reading.js", "console-thread.js",
		"console-composer.js", "console-provider.js", "console-conversation.js")
	b.run(talkPage)
	b.run(`const none = frame([]); none.marshal = {}; none.conversation.facts = {generation: 1, model: {}, level: {}, can: {}}; talk.update(none);
		at.dock.querySelector(".cp-pick-model").click()`)
	said := b.says(`at.dock.querySelector("dialog").textContent`, "No engine is ready yet.")
	if strings.Contains(said, "provider") {
		t.Errorf("it names an engine that is none: %s", said)
	}
	b.calm()
}
