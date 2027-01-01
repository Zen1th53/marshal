package web_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// section mounts one section on a page that is not drawn. What it asks for
// stands in answers by its address, what its buttons send comes to sent.
func (b *browser) section(id, file string) {
	b.t.Helper()
	b.module("made", file)
	b.run(`
	  globalThis.sent = []; globalThis.answers = globalThis.answers || {}; globalThis.replies = {}; globalThis.gone = [];
	  globalThis.slot = document.createElement("div");
	  document.body.replaceChildren(slot);
	  globalThis.view = {now: Date.parse("2026-01-02T10:00:00Z"), offline: false};
	  globalThis.board = {id: "` + id + `", now: () => view.now, feedback: (kind, text) => gone.push(kind + " " + text), show: (...to) => gone.push(to.join("/")),
	    get: async path => { const d = answers[Object.keys(answers).find(k => path.startsWith(k))]; return d ? {ok: true, code: 200, d} : {ok: false, code: 404, d: {}}; },
	    press: async (b, place, action, fields) => { if (action !== "reload") sent.push(JSON.stringify([place, action, fields || {}])); return action in replies ? replies[action] : {status: "done"}; }};
	  globalThis.page = made.mountConsoleView(slot, board);
	  globalThis.show = places => page.update({places, settings: {engines: {claude: {model: {options: [{id: "opus", name: "Opus"}, {id: "haiku", name: "Haiku"}]}, level: {options: [{id: "high", name: "High"}]}}, codex: {model: {options: [{id: "gpt", name: "GPT"}]}, level: {options: []}}}},
	    marshal: {provider: "claude", model: "opus", effort: "high"}}, view);
	  show({});`)
}

// last is the last thing that a button sent.
func (b *browser) last(words ...string) {
	b.t.Helper()
	b.says(`sent.at(-1)`, words...)
}

func TestSettingsPage(t *testing.T) {
	b := newBrowser(t)
	b.section("settings", "console-settings.js")
	b.says(`slot.textContent`, "No settings here yet")
	b.run(`show({settings: {ready: true, loading: false, trouble: "The file could not be read.", groups: [], can: {}}})`)
	b.says(`slot.textContent`, "The file could not be read.", "Try again")

	// Any list is drawn, a seventh setting too.
	b.run(`globalThis.one = {ready: true, trouble: "", can: {set: true, items: true, move: true, here: true, reset: true}, groups: [{heading: "Work", settings: [
	  {id: "s1", title: "First", kind: "choose", parts: [{title: "", options: [{id: "a", name: "A", chosen: true}, {id: "b", name: "B", chosen: false}]}], default: true, from: "default"},
	  ...[2, 3, 4, 5].map(n => ({id: "s" + n, title: "Setting " + n, kind: "on-off", parts: [{title: "", options: [{id: "on", name: "On", chosen: false}, {id: "off", name: "Off", chosen: true}]}], default: true})),
	  {id: "s6", title: "Status line", kind: "items", items: [{id: "x", name: "Model", on: true, earlier: false, later: true}, {id: "y", name: "Effort", on: false, earlier: true, later: false}], default: true},
	  {id: "modes", title: "Permissions a new conversation starts with", why: "What the engine asks about.", kind: "choose", perProject: true, from: "user", default: false, parts: [{title: "Claude", about: {"c/plan": "Only plans", "c/default": "Asks each time"}, options: [{id: "c/plan", name: "Plan Mode", chosen: false}, {id: "c/default", name: "Always Ask", chosen: true}]},
	    {title: "Codex", about: null, options: [{id: "x/read", name: "Read Only", chosen: true}]}]}]}]};
	  show({settings: one})`)
	b.says(`slot.textContent`, "Permissions a new conversation starts with", "Always Ask", "Codex", "Read Only", "Set by you")
	b.run(`press(slot, "Claude: Always Ask")`)
	b.says(`slot.textContent`, "Asks each time", "Plan ModeOnly plans")
	b.run(`slot.querySelectorAll("[role=radio]").find(n => n.textContent.startsWith("Plan Mode")).click()`)
	b.last(`"settings","set"`, `"id":"modes"`, `"option":"c/plan"`)
	b.run(`press(slot, "Setting 3")`)
	b.last(`"id":"s3"`, `"option":"on"`)
	b.run(`press(slot, "Effort")`)
	b.last(`"item"`, `"id":"y"`, `"on":true`)
	b.run(`press(slot, "Move Effort earlier")`)
	b.last(`"move"`, `"on":true`)
	b.run(`press(slot, "Only in this project")`)
	b.last(`"here"`, `"on":true`)
	b.run(`press(slot, "Bring everything back to default"); press(slot, "Yes, bring all back")`)
	b.last(`"reset"`, `"id":""`)
	b.run(`const find = slot.querySelector("input"); find.value = "status"; find.oninput(); page.open("s6")`)
	if got := b.says(`slot.textContent`, "Status line", "Terminal only"); strings.Contains(got, "Permissions") {
		t.Errorf("the search shows everything: %s", got)
	}
	b.calm()
}

func TestWorkPage(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.says(`slot.textContent`, "No tasks yet", "not connected")
	b.run(`globalThis.can = {plan: true, build: true, review: true, diff: true, accept: true, decline: true, prepare: true, text: true};
	  show({work: {ready: true, loaded: true, trouble: "", version: 1, functions: [], tasks: [], runs: [], jobs: [], can: {}}})`)
	b.says(`slot.textContent`, "No tasks yet")

	b.run(`globalThis.work = {ready: true, loaded: true, trouble: "", version: 2, can,
	  functions: [{id: "plan", name: "Plan", does: "Makes a plan.", ready: true, why: "", prepare: null}, {id: "build", name: "Build", does: "Builds a task.", ready: false, why: "This folder keeps no history.", prepare: {button: "Keep a history here", does: "It starts git."}}],
	  tasks: [{id: "t1", title: "Greeting", do: "Say hello", done: "It says hello"}],
	  runs: [{id: "r1", title: "Button", engine: "codex", model: "gpt", state: "finished", yours: true, why: "", button: {}, started: "2026-01-02T09:00:00Z", ended: "2026-01-02T09:05:00Z", branch: "work/button", into: "main", reviewed: false, busy: false},
	    {id: "r2", title: "Old", engine: "claude", model: "opus", state: "failed", why: "The sign-in ended.", button: {title: "Sign in", address: "https://example.org/in"}, started: "2026-01-01T09:00:00Z", branch: "", into: "", reviewed: false, busy: false}],
	  jobs: [{id: "job-1", kind: "plan", title: "Add a page", run: "", task: "", state: "running", engine: "claude", model: "opus", text: "Looking", thinking: true, progress: "", steps: [{title: "Read a.go", state: "started"}], failure: "", button: {}, started: "2026-01-02T09:59:00Z",
	    question: {id: "ask-2", text: "Which page?", choices: [{id: "1", label: "The first"}, {id: "2", label: "The second"}]}}]};
	  show({work})`)
	b.says(`slot.textContent`, "This folder keeps no history. It starts git.", "Which page?", "Greeting", "Ready for you", "The sign-in ended.")
	b.run(`press(slot, "Keep a history here")`)
	b.last(`"work","prepare"`)
	b.run(`press(slot, "The second")`)
	b.last(`"answer"`, `"id":"job-1"`, `"question":"ask-2"`, `"choice":"2"`)
	b.run(`press(slot, "Stop")`)
	b.last(`"stop"`, `"job-1"`)
	b.run(`work.functions[1].ready = true; show({work}); press(slot, "Build")`)
	b.last(`"build",{"id":"t1"}`)
	b.run(`const box = slot.querySelector("textarea"); box.value = "A new page"; box.oninput(); press(slot, "Make a plan")`)
	b.last(`"plan",{"text":"A new page"}`)
	b.run(`slot.querySelector('[data-id="codex"]').click(); press(slot, "Build")`)
	b.last(`"engine":"codex"`, `"model":"gpt"`)

	// One run with what its worker says, its review and its changes.
	b.run(`answers["/api/places/work?run=r1"] = {status: "done", run: {id: "r1", task: {do: "Make a button"}, report: "The button is there.", branch: "work/button", into: "main",
	  review: {engine: "claude", model: "opus", at: "2026-01-02T09:30:00Z", findings: [{place: "a.go:3", wrong: "It is not checked.", serious: "high"}]}},
	  diff: {added: 1, removed: 1, files: [{path: "a.go", was: "", change: "changed", added: 1, removed: 1, lines: [{kind: "removed", old: 3, text: "old line"}, {kind: "added", new: 3, text: "new line"}]}]}};
	  slot.querySelectorAll(".ct-toggle").find(n => n.textContent.includes("Button")).click()`)
	b.says(`slot.textContent`, "The button is there.", "High · a.go:3", "It is not checked.", "new line")
	b.run(`press(slot, "Accept into main")`)
	b.last(`"accept",{"id":"r1"}`)
	b.says(`slot.textContent`, "“Button” is in main now.")
	b.run(`press(slot, "Decline")`)
	b.last(`"decline"`)
	b.run(`press(slot, "Review")`)
	b.last(`"review"`, `"id":"r1"`)
	b.run(`answers["/api/places/work?what=text"] = {status: "done", text: "- one", revision:"a"}; press(slot, "Edit the plan as text")`)
	b.run(`slot.querySelector(".ct-text textarea").value = "- two"; show({work}); press(slot, "Save")`)
	b.last(`"text",{"text":"- two","revision":"a"}`)
	b.run(`page.open("function:deliver"); view.offline = true; show({work})`)
	b.calm()

	b.section("reviews", "console-tasks.js")
	b.run(`show({work})`)
	b.says(`slot.textContent`, "Not reviewed", "Button")
	b.run(`view.offline = false; page.update({places: {work}, settings: {engines: {claude: {}, codex: {}}}, marshal: {provider: "claude"}}, view); slot.querySelector('[data-id="codex"]').click(); press(slot, "Review")`)
	b.last(`"review"`, `"id":"r1"`, `"engine":"codex"`)
	b.calm()
}

func TestMemoryPage(t *testing.T) {
	b := newBrowser(t)
	b.section("memory", "console-memory.js")
	b.says(`slot.textContent`, "not connected")
	b.run(`answers["/api/places/memory"] = {entries: [], trouble: ""}; globalThis.kept = {ready: true, waiting: [], trouble: "", version: 1, can: {choose: true, propose: true, edit: true, delete: true}}; show({memory: kept})`)
	b.says(`slot.textContent`, "Nothing to remember yet")
	b.run(`answers["/api/places/memory"] = {entries: [{id: "m1", title: "Tabs", body: "Use tabs.", kind: "preference", by: "user", conversation: "c1", made: "2026-01-01T09:00:00Z", changed: "2026-01-01T09:00:00Z"}], trouble: ""};
	  kept = {...kept, version: 2, waiting: [{id: "w1", title: "Port", body: "It listens on 80.", kind: "fact", by: "agent", conversation: "c2", made: "2026-01-02T09:00:00Z", choices: [{id: "keep", label: "Keep it"}, {id: "no", label: "No"}]}]}; show({memory: kept})`)
	b.says(`slot.textContent`, "Waits for your word", "It listens on 80.", "Preferences", "Tabs")
	b.run(`press(slot, "No: Port")`)
	b.last(`"memory","choose"`, `"id":"w1"`, `"choice":"no"`)
	b.run(`press(slot, "Open Tabs")`)
	b.says(`slot.querySelector(".pl-inside").textContent`, "Use tabs.", "You said it")
	b.run(`press(slot, "Edit"); const area = slot.querySelector("textarea"); area.value = "Use spaces."; area.oninput(); show({memory: {...kept, version: 3}})`)
	b.run(`press(slot, "Save")`)
	b.last(`"edit"`, `"id":"m1"`, `"body":"Use spaces."`, `"kind":"preference"`)
	b.run(`answers = {"/api/places/memory?what=stays": {status: "refused", text: "This is not offered here."}, ...answers}; press(slot, "Forget it")`)
	b.says(`slot.querySelector(".me-why").textContent`, "Marshal takes this memory out of any saved copies of this project too, and tells you which it cannot clean. The files that the engines keep on this computer can still hold these words, and are not Marshal's to clean.")
	b.run(`press(slot, "Keep it"); answers["/api/places/memory?what=stays"] = {status: "done", stays: "2 saved copies of this project still have it.", trouble: ""}; press(slot, "Forget it")`)
	b.says(`slot.querySelector(".me-why").textContent`, "2 saved copies of this project still have it.")
	if got := b.says(`slot.querySelector(".me-why").textContent`); strings.Contains(got, "can still hold these words") {
		t.Errorf("both sentences stand there: %s", got)
	}
	b.says(`slot.querySelector(".me-why").textContent`, "will not send this to any engine again", "Marshal also stops sending engines what was said in this project before now, in every conversation.", "Your conversations stay", "cannot take back", "provider", "Yes, forget it", "Keep it")
	b.run(`press(slot, "Yes, forget it")`)
	b.last(`"delete"`, `"m1"`)
	b.says(`slot.textContent`, "Forgotten. Earlier messages in this project will no longer go to engines.")
	if got := b.says(`slot.textContent`); strings.Contains(got, "rest of the project") {
		t.Errorf("the page promises too much: %s", got)
	}
	b.run(`press(slot, "Add a memory"); slot.querySelector(".me-edit input").value = "T"; const words = slot.querySelector(".me-edit textarea"); words.value = "B"; words.oninput(); slot.querySelector('.me-edit [data-id="warning"]').click(); press(slot, "Propose it")`)
	b.last(`"propose"`, `"title":"T"`, `"kind":"warning"`)
	b.calm()
}

// A kept memory that engines are not told says why, and one press tells it again.
func TestWithheldMemory(t *testing.T) {
	needs := newOutside().needs()
	changed := time.Date(2026, 1, 2, 9, 0, 0, 123456789, time.UTC)
	var told kept[bool]
	needs.Memory = web.MemoryNeeds{
		Waiting: func() ([]web.Candidate, error) { return nil, nil },
		Search: func(string) ([]web.Memory, error) {
			return []web.Memory{{ID: "m1", Title: "Port", Body: "It listens on 80.", Kind: web.MemoryFact, Changed: changed, Withheld: !told.get()},
				{ID: "m2", Title: "Tabs", Body: "Use tabs.", Kind: web.MemoryPreference, Changed: changed}}, nil
		},
		TellAgain: func(id string, seen time.Time) error {
			if id != "m1" || !seen.Equal(changed) {
				return errors.New("It was changed since you saw it.")
			}
			told.set(true)
			return nil
		},
	}
	_, p := openWith(t, needs)
	board := p.shows("places.memory.can.tellagain", true)
	p.says(p.do("memory", "tellagain", fields{"id": "m1", "seen": "2026-01-02T08:00:00Z"}), "refused", "changed since")

	const why = "Engines are not told this, because it may repeat something you forgot."
	b := newBrowser(t)
	b.section("memory", "console-memory.js")
	read := func() {
		t.Helper()
		entries, _ := json.Marshal(p.json("GET", "/api/places/memory?find=", nil))
		place, _ := json.Marshal(at(board, "places.memory"))
		b.run(`answers["/api/places/memory"] = ` + string(entries) + `; show({memory: ` + string(place) + `})`)
	}
	read()
	b.says(`slot.querySelector(".me-body").textContent.split("`+why+`").length`, "2")
	b.says(`slot.querySelectorAll(".me-card").find(c => c.textContent.includes("Port")).textContent`, why, "Tell engines again")
	b.run(`press(slot, "Open Port")`)
	b.says(`slot.querySelector(".pl-inside").textContent`, why, "Tell engines again")
	b.run(`press(slot, "Tell engines again: Port")`)
	b.last(`"memory","tellagain",{"id":"m1","seen":"2026-01-02T09:00:00.123456789Z"}`)
	version := at(p.json("GET", "/api/board", nil), "places.memory.version")
	p.says(p.do("memory", "tellagain", fields{"id": "m1", "seen": changed}), "done")
	board = p.json("GET", "/api/board", nil)
	if at(board, "places.memory.version") == version {
		t.Fatal("the page is not told to read the memories again")
	}
	read()
	if got := b.says(`slot.textContent`, "Port"); strings.Contains(got, why) || strings.Contains(got, "Tell engines again") {
		t.Errorf("it still says %s", got)
	}
	b.calm()
}

func TestReportPage(t *testing.T) {
	b := newBrowser(t)
	b.section("report", "console-report.js")
	b.says(`slot.textContent`, "Nothing here yet.")
	b.run(`globalThis.install = {version: "1.2", checked: true, checking: false, checks: [{name: "Git", ready: true, sentence: ""}, {name: "Codex", ready: false, sentence: "It is not signed in."}],
	  update: {newer: true, version: "1.3", page: "https://example.org/new", sentence: ""}, looking: false, installing: false, line: null, outcome: null,
	  question: {id: "c1", sentence: "Marshal ended by itself.", fields: [{name: "Version", value: "1.2"}], choices: [{id: "send", label: "Send it"}, {id: "never", label: "Never"}]}, can: {look: true, install: true, report: true, contact: true, answer: true}}; show({install})`)
	b.last(`"install","check"`)
	b.says(`slot.textContent`, "Marshal 1.2", "It is not signed in.")
	b.run(`press(slot, "Update to 1.3")`)
	b.last(`"install","install"`)
	b.run(`replies.prepare = {status: "done", report: {id: "p1", fields: [{name: "What went wrong", value: "It stopped"}], button: "Send it"}}; replies.send = {status: "done", outcome: {sentence: "It was sent.", sent: true}};
	  slot.querySelector("textarea").value = "It stopped"; slot.querySelector('input[autocomplete="email"]').value="reach me"; press(slot, "Show the report")`)
	b.last(`"prepare",{"words":"It stopped","contact":"reach me"}`)
	b.says(`slot.textContent`, "This is all that is sent:", "What went wrong")
	b.run(`press(slot, "Send it")`)
	b.last(`"send",{"id":"p1"}`)
	b.says(`slot.textContent`, "It was sent.")

	// What is typed stays when another place is opened, until it is sent.
	b.run(`globalThis.type = (what, text) => { const n = slot.querySelector(what); n.value = text; n.oninput?.(); };
	  globalThis.again = () => { page.dispose(); page = made.mountConsoleView(slot, board); show({install}); };
	  type("textarea", "It lost my words"); type('input[autocomplete="email"]', "reach me"); again()`)
	b.says(`slot.querySelector("textarea").value + "|" + slot.querySelector('input[autocomplete="email"]').value`, "It lost my words|reach me")
	b.run(`press(slot, "Show the report")`)
	b.run(`press(slot, "Send it")`)
	b.run(`again()`)
	if left := b.run(`slot.querySelector("textarea").value`).String(); left != "" {
		t.Errorf("what was sent is still there: %s", left)
	}

	// Where a report was written is said once.
	b.run(`replies.send = {status: "done", outcome: {sentence: "It was written to /tmp/r.json.", sent: false, file: "/tmp/r.json"}}; slot.querySelector("textarea").value = "It stopped"; slot.querySelector('input[autocomplete="email"]').value="reach me"; press(slot, "Show the report")`)
	b.run(`press(slot, "Send it")`)
	b.says(`String(slot.textContent.split("/tmp/r.json").length - 1) + " time"`, "1 time")

	// What has to be known first stands over the conversation.
	b.run(`globalThis.over = document.createElement("div"); document.body.append(over); globalThis.first = made.mountFirst(over, board); first.update(install, false)`)
	b.says(`over.textContent`, "Codex", "Marshal ended by itself.", "What would be sent")
	b.run(`press(over, "Never")`)
	b.last(`"crash"`, `"id":"c1"`, `"choice":"never"`)
	b.run(`first.update({...install, checks: [], question: null}, false)`)
	if got := b.says(`over.textContent`); got != "" {
		t.Errorf("something stands over a conversation that is ready: %s", got)
	}
	b.calm()
}

// mountMap draws the map m as the frame board tells it.
func mountMap(t *testing.T, m, board fields) *browser {
	t.Helper()
	return mountOn(t, m, board, 800, 400)
}

// mountOn is mountMap where the drawing has wide and high pixels.
func mountOn(t *testing.T, m, board fields, wide, high int) *browser {
	t.Helper()
	b := newBrowser(t)
	b.run(fmt.Sprintf(`Element.prototype.getBoundingClientRect = () => ({left: 0, top: 0, right: %[1]d, bottom: %[2]d, width: %[1]d, height: %[2]d, x: 0, y: 0})`, wide, high))
	b.module("component", "console-architecture.js")
	b.module("adapter", "console-architecture-adapter.js")
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	b.run(`globalThis.snapshot = ` + string(data) + `; globalThis.code = 204; globalThis.sent = []; globalThis.asked = []; globalThis.reply = {status: "done"}; globalThis.gone = [];
	  globalThis.nav = document.createElement("div"); globalThis.slot = document.createElement("div"); document.body.append(nav, slot);
	  globalThis.found = {};
	  globalThis.outside = {feedback: (kind, text) => gone.push(text), chat: () => gone.push("chat"),
	    get: async path => { asked.push(path); return path === "/api/architecture" ? {ok: code === 200, code, d: code === 200 ? snapshot : {}} : {ok: true, code: 200, d: found}; },
	    press: async (b, action, fields) => { sent.push(JSON.stringify([action, fields || {}])); return reply; }};
	  globalThis.map = adapter.mountConsoleArchitecture(slot, component, outside);
	  globalThis.version = 0;
	  globalThis.show = (place, again = true) => map.update({folder: "/p", places: {map: place && {version: again ? ++version : version, trouble: "", busy: "", indexed: true, can: {}, ...place}}}, {current: "architecture"});
	  globalThis.all = {index: true, create: true, accept: true, point: true, conform: true, find: true, uses: true, search: true, related: true, overview: true, lines: true};
`)
	place, err := json.Marshal(at(board, "places.map"))
	if err != nil {
		t.Fatal(err)
	}
	b.run(`code = 200; version = 100; show(` + string(place) + `)`)
	return b
}

// pressMap presses what stands on the map that Marshal gives.
func pressMap(t *testing.T, m fields) {
	b := mountMap(t, m, fields{})
	b.run(`map.dispose(); slot.replaceChildren(); code = 204;
	  globalThis.map = adapter.mountConsoleArchitecture(slot, component, outside);
	  show(null)`)
	b.says(`slot.textContent`, "No architecture here yet")
	b.run(`show({ready: true, state: "none", indexed: false, can: all, index: {text: "Reading the code", done: 3, total: 9}})`)
	b.says(`slot.textContent`, "First the code is read", "3 of 9")
	b.run(`press(slot, "Read the code")`)
	b.last(`"index"`)
	b.run(`show({ready: true, state: "none", can: all})`)
	b.run(`press(slot, "Draw it from the code")`)
	b.last(`"create",{"words":""}`)
	b.run(`show({ready: true, state: "none", can: all, drawing: {state: "running", progress: "Naming the parts", steps: [{title: "Read main.go", state: "done"}], question: {id: "q1", text: "May it read more?", choices: [{id: "yes", label: "Yes"}]}}})`)
	b.says(`slot.textContent`, "Naming the parts", "Read main.go", "May it read more?")
	b.run(`press(slot, "Yes")`)
	b.last(`"answer"`, `"question":"q1"`, `"choice":"yes"`)
	b.run(`press(slot, "Stop drawing")`)
	b.last(`"stop"`)
	b.run(`show({ready: true, state: "none", can: all, drawing: {state: "failed", failure: "The sign-in ended.", steps: []}})`)
	b.says(`slot.textContent`, "The sign-in ended.")

	b.run(`code = 200; globalThis.there = {ready: true, state: "map", can: all}; show(there)`)
	b.says(`slot.textContent`, "Draft of revision 1 waits for you", "Shop", "Store", "Back")
	b.run(`press(slot, "Accept revision 1")`)
	b.last(`"accept",{"revision":1,"digest":"one"}`)
	b.run(`press(slot, "Say what should be different"); const words = slot.querySelector("textarea"); words.value = "Fewer parts"; words.oninput(); press(slot, "Draw it anew")`)
	b.last(`"create",{"words":"Fewer parts"}`)

	// A part, a line and an area go to the chat as exact ids of this revision.
	b.run(`press(slot, "Select Store"); press(slot, "Ask the Marshal about this: Store")`)
	b.last(`"point"`, `"kind":"part"`, `"id":"store"`, `"name":"Store"`, `"revision":1`, `"digest":"one"`)
	b.says(`gone.at(-1)`, "chat")
	b.run(`press(slot, "Close details"); slot.querySelectorAll(".ca-edge").find(e => e.getAttribute("aria-label") === "Shop to Store").onclick(); press(slot, "Ask the Marshal about this: Shop → Store")`)
	b.last(`"kind":"line"`, `"id":"l1"`)
	b.run(`press(slot, "Close details"); slot.querySelector(".ca-group").onclick(); press(slot, "Ask the Marshal about this: Back")`)
	b.last(`"kind":"area"`, `"id":"a"`, `"parts":["store"]`)
	b.run(`press(slot, "Close details"); slot.querySelectorAll(".ca-node").find(e => e.getAttribute("aria-label") === "Store").onclick({shiftKey: true}); slot.querySelectorAll(".ca-node").find(e => e.getAttribute("aria-label") === "Shop").onclick({shiftKey: true}); slot.querySelector(".ca-ask").click()`)
	b.last(`"kind":"area"`, `"parts":["store","shop"]`, `"lines":["l1"]`)

	// The marks, the parts inside a part, the code, and the look at what was before.
	b.run(`press(slot, "Show areas"); slot.querySelector(".ca-canvas").getAttribute("data-layers")`)
	if got := b.says(`slot.querySelector(".ca-canvas").getAttribute("data-layers")`); strings.Contains(got, "areas") {
		t.Errorf("the areas are still shown: %s", got)
	}
	b.run(`press(slot, "Close details"); slot.querySelectorAll(".ca-node").find(e => e.getAttribute("aria-label") === "Shop").onclick()`)
	b.says(`slot.textContent`, "Price")
	b.run(`found = {status: "done", answer: {places: [{file: "a.go", from: 3, to: 5, name: "Buy", kind: "function", text: "func Buy()"}], total: 40, next: 20, note: ""}};
	  press(slot, "Look in the code"); const box = slot.querySelector('[aria-label="What to look for"]'); box.value = "Buy"; box.oninput(); press(slot, "Look")`)
	b.says(`asked.at(-1)`, "what=find", "text=Buy")
	b.says(`slot.textContent`, "a.go:3")
	b.run(`press(slot, "More")`)
	b.says(`asked.at(-1)`, "offset=20")
	b.run(`press(slot, "What belongs with a.go"); press(slot, "Where something is defined")`)
	b.says(`asked.join(" ")`, "what=related&text=a.go")
	b.run(`found = {status: "done", place: {file: "a.go", from: 3, to: 5, text: "func Buy() {}"}}; press(slot, "Buy")`)
	b.says(`asked.at(-1)`, "what=lines", "from=3")
	b.says(`slot.textContent`, "func Buy() {}")
	b.run(`snapshot = {...snapshot, accepted: true, proposal: undefined, revisions: [{number: 1, made: "2026-01-02T09:00:00Z", why: "The first map", accepted: true, parts: 2, lines: 1}],
	  conform: {matches: false, differences: 1, unknown: 2}, findings: {price: [{id: "d1", title: "Its file is gone.", severity: "warning", status: "open", evidence: "price.go"}]}}; show(there)`)
	b.says(`slot.textContent`, "Revision 1 is accepted", "Compared with the code: 1 difference, 2 places could not be checked.")
	// Progress is told over the map, and the drawing under it stays as it is.
	b.run(`there.drawing = {state: "running", progress: "Naming the parts", steps: []}; show(there); globalThis.canvas = slot.querySelector(".ca-canvas"); show({...there, drawing: {...there.drawing, progress: "Drawing the lines"}}, false)`)
	b.says(`slot.textContent + (canvas === slot.querySelector(".ca-canvas"))`, "Drawing the lines", "true")
	b.run(`there.drawing = null; show(there); press(slot, "Earlier revisions")`)
	b.says(`slot.textContent`, "The first map")
	b.run(`press(slot, "Compare with the code")`)
	b.last(`"conform"`)
	// A draft is not compared: only an accepted map says how the code should be.
	b.run(`snapshot = {...snapshot, proposal: {revision: 2}}; show(there)`)
	b.says(`[...slot.querySelectorAll("button")].some(n => n.textContent === "Compare with the code") + ""`, "false")
	b.run(`snapshot = {...snapshot, proposal: undefined}; show(there)`)

	// A press on a map that has changed meanwhile says so and reads it again.
	b.run(`press(slot, "All parts"); reply = {status: "refused", state: "changed", text: "The map has changed."}; press(slot, "Select Store"); press(slot, "Ask the Marshal about this: Store")`)
	b.says(`gone.at(-1) + asked.at(-1)`, "The map has changed.", "/api/architecture")
	b.run(`map.deepLink("#arch-price"); map.dispose()`)
	b.calm()
}

func TestEditImmediatelyAfterKeep(t *testing.T) {
	b := newBrowser(t)
	b.section("memory", "console-memory.js")
	b.run(`const proposal = {id:"fact",kind:"fact",title:"Warehouse",body:"4417",changed:"2026-01-01T09:00:00Z",choices:[{id:"keep",label:"Keep"}]};
	const memory = {ready:true,version:1,waiting:[proposal],can:{choose:true,edit:true}};
	answers["/api/places/memory"]={entries:[]}; show({memory})`)
	b.run(`press(slot,"Keep: Warehouse")`)
	b.run(`answers["/api/places/memory"]={entries:[{...proposal,changed:"2026-01-01T09:00:01Z"}]}; show({memory:{...memory,waiting:[],version:2}})`)
	b.run(`press(slot,"Open Warehouse"); press(slot,"Edit"); const area=slot.querySelector("textarea"); area.value="5528"; area.oninput(); press(slot,"Save")`)
	b.last(`"edit"`, `"body":"5528"`, `"seen":"2026-01-01T09:00:01Z"`)
}

func TestEditFromReplacementCard(t *testing.T) {
	t.Run("before refresh", func(t *testing.T) { editReplacement(t, true) })
	t.Run("after refresh", func(t *testing.T) { editReplacement(t, false) })
}

func editReplacement(t *testing.T, early bool) {
	b := newBrowser(t)
	b.section("memory", "console-memory.js")
	b.run(`const old = {id:"hours",kind:"decision",title:"Closing time",body:"18:20",changed:"2026-01-02T06:23:00Z"};
	const proposal = {id:"proposal",kind:"decision",title:"New closing time",body:"19:00",changed:"2026-01-02T06:23:55Z",
	  replaces:old,choices:[{id:"keep",label:"Keep instead"}]};
	const memory = {ready:true,version:1,waiting:[proposal],can:{choose:true,edit:true}};
	answers["/api/places/memory"]={entries:[old]}; show({memory})`)
	b.run(`press(slot,"Keep instead: New closing time")`)
	open := `press(slot.querySelector(".me-group"),"Open New closing time")`
	if early {
		b.run(open)
		if strings.Contains(b.run(`slot.textContent`).String(), "Edit") {
			t.Fatal("offered to edit the previous closing time before the kept words arrived")
		}
	}
	b.run(`answers["/api/places/memory"]={entries:[{...old,title:proposal.title,body:proposal.body,changed:"2026-01-02T06:24:00Z"}]};
	show({memory:{...memory,waiting:[],version:2}})`)
	if !early {
		b.run(open)
	}
	b.says(`slot.textContent`, "Edit")
	b.run(`press(slot,"Edit")`)
	b.says(`slot.querySelector("textarea").value`, "19:00")
	b.run(`const area=slot.querySelector("textarea"); area.value="19:15"; area.oninput(); press(slot,"Save")`)
	b.last(`"edit"`, `"id":"hours"`, `"body":"19:15"`, `"seen":"2026-01-02T06:24:00Z"`)
}

func TestWideMapOpensInFull(t *testing.T) {
	nodes := []any{}
	parts := fields{}
	for _, part := range []struct {
		name string
		x    int
	}{{"Hooks", 0}, {"Reports", 2250}} {
		nodes = append(nodes, fields{"id": part.name, "x": part.x, "y": 0, "width": 150, "height": 60})
		parts[part.name] = fields{"name": part.name}
	}
	layout := fields{"width": 2400, "height": 200, "nodes": nodes, "edges": []any{}}
	m := fields{"layouts": fields{"architecture": layout}, "groups": fields{}, "connections": fields{}, "parts": parts, "revision": 1, "digest": "one"}
	b := mountMap(t, m, fields{"places": fields{"map": fields{"ready": true, "state": "map"}}})
	if !b.run(`const bounds = slot.querySelector(".ca-canvas").getAttribute("viewBox").split(" ").map(Number);
		const lefts = slot.querySelectorAll(".ca-node").map(n => Number(n.getAttribute("transform").match(/[\d.]+/)[0])), widths = slot.querySelectorAll(".ca-box").map(n => Number(n.getAttribute("width")));
		lefts.length === 2 && lefts.every((x, i) => bounds[0] <= x && bounds[0] + bounds[2] >= x + widths[i])`).ToBoolean() {
		t.Fatal("the opening view cuts off part of the map")
	}
	b.calm()
}

// What a Forget leaves is asked of the root when the page asks for it, and is not offered without it.
func TestWhatAForgetLeavesIsRead(t *testing.T) {
	const says = "1 saved copy of this project can still hold these words."
	needs := newOutside().needs()
	needs.Memory = web.MemoryNeeds{Search: func(string) ([]web.Memory, error) { return nil, nil }, Stays: func() string { return says }}
	_, p := openWith(t, needs)
	got := p.json("GET", "/api/places/memory?what=stays", nil)
	if at(got, "status") != "done" || at(got, "stays") != says {
		t.Errorf("%v", got)
	}
	needs = newOutside().needs()
	needs.Memory = web.MemoryNeeds{Search: func(string) ([]web.Memory, error) { return nil, nil }}
	_, p = openWith(t, needs)
	if got = p.json("GET", "/api/places/memory?what=stays", nil); at(got, "status") == "done" {
		t.Errorf("%v", got)
	}
}

func TestFirstInstall(t *testing.T) {
	b := newBrowser(t)
	b.section("report", "console-report.js")
	b.run(`globalThis.over = document.createElement("div");
	  globalThis.first = made.mountFirst(over, board);
	  globalThis.draw = (reason, checking) => {
	    const checks = ["Claude Code", "Codex", "Antigravity"].map(name => ({name, sentence: "Not installed on this computer.", button: {label: "Get " + name, web: "https://example.org"}}));
	    const workers = ["claude", "codex", "agy"].map((provider, i) => ({provider, installed: false, canInstall: true, button: {title: "Install " + checks[i].name}, reason: i === 1 ? reason : "", checking: i === 1 && checking}));
	    const install = {checked: true, checks, can: {}};
	    first.update(install, false, workers);
	    page.update({places: {install}, workers}, view);
	  }; draw("", false)`)
	for _, host := range []string{"over", "slot"} {
		b.says(host+".textContent", "Install Claude Code", "Install Codex", "Install Antigravity")
		b.run(`press(` + host + `, "Install Antigravity")`)
		b.last(`"team","install",{"engine":"agy"}`)
	}
	b.run(`draw("Installing Codex, 5 seconds so far.", true)`)
	for _, host := range []string{"over", "slot"} {
		b.says(host+".textContent", "Installing…", "Installing Codex, 5 seconds so far.")
		b.says(host+`.querySelectorAll(".rp-check button")[1].disabled + ""`, "true")
	}
	b.run(`draw("Could not install Codex. Try again.", false)`)
	for _, host := range []string{"over", "slot"} {
		b.says(host+".textContent", "Could not install Codex. Try again.", "Install Codex")
	}
	b.calm()
}

func TestInstallAtFailedRun(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`const button = {title: "Install Codex", address: "https://example.org/codex"};
	  const work = {ready: true, loaded: true, functions: [], tasks: [], jobs: [], can: {},
	    runs: [{id: "r1", title: "Build", engine: "codex", state: "failed", why: "Codex is missing.", button, started: "2026-01-01T09:00:00Z"}]};
	  globalThis.draw = reason => page.update({places: {work}, workers: [{provider: "codex", installed: false, canInstall: true, reason, button}]}, view);
	  draw(""); press(slot, "Install Codex")`)
	b.last(`"team","install",{"engine":"codex"}`)
	b.run(`draw("Could not install Codex. Try again.")`)
	b.says("slot.textContent", "Could not install Codex. Try again.")
}
