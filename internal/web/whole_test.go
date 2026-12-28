package web_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"
	"github.com/evanw/esbuild/pkg/api"

	"github.com/Zen1th53/marshal/internal/web"
)

// whole starts the page itself, with every script that it loads, and lets it
// speak to the window p. feed brings what the window shows now to the page.
func (b *browser) whole(p *page) (feed func()) {
	b.t.Helper()
	page, err := web.New().Describe().Nodes.Open("shell/index.html")
	if err != nil {
		b.t.Fatal(err)
	}
	defer page.Close()
	info, _ := page.Stat()
	html := make([]byte, info.Size())
	if _, err := page.Read(html); err != nil {
		b.t.Fatal(err)
	}
	modules := map[string]goja.Value{}
	b.js.Set("module", func(name string) goja.Value {
		name, _, _ = strings.Cut(strings.TrimPrefix(name, "/"), "?")
		if b.files["/"+name] == "" {
			panic(b.js.NewGoError(errors.New("there is no script " + name)))
		}
		if modules[name] == nil {
			b.program(b.build("import * as m from '/"+name+"'; globalThis.loaded = m;", api.FormatIIFE, true))
			modules[name] = b.js.Get("loaded")
		}
		return modules[name]
	})
	b.js.Set("plain", func(src string) { b.script(strings.TrimPrefix(src, "/")) })
	b.js.Set("ask", func(method, path, body string) map[string]any {
		code, text := p.raw(method, path, body)
		return map[string]any{"code": code, "text": text}
	})
	b.js.Set("html", string(html))
	b.js.Set("late", b.late)
	b.run(`
	  write(html);
	  // In a browser a script that was put into the page runs later: at any time, or
	  // after the ones before it when it is not async. A module can come at any time.
	  const due = [];
	  globalThis.arrive = () => {
	    const first = due.findIndex(one => one.ordered), can = due.filter((one, i) => !one.ordered || i === first);
	    const one = late === "newest" ? can.at(-1) : can[0];
	    if (!one) return "";
	    due.splice(due.indexOf(one), 1);
	    one.go();
	    return one.name;
	  };
	  globalThis.bring = late ? name => new Promise((done, failed) => due.push({name, go() { try { done(module(name)); } catch (error) { failed(error); } }})) : async name => module(name);
	  const append = document.head.appendChild;
	  document.head.appendChild = node => {
	    append.call(document.head, node);
	    if (late && node.localName === "script") {
	      due.push({name: node.src, ordered: node.async === false, go() {
	        if (globalThis.lost === node.src) { globalThis.lost = ""; node.onerror?.(); return; }
	        plain(node.src);
	        node.onload?.();
	      }});
	      return node;
	    }
	    if (node.localName === "script") plain(node.src);
	    Promise.resolve().then(() => node.onload?.());
	    return node;
	  };
	  Object.assign(location, {search: "", pathname: "/", replace() {}});
	  globalThis.history = {state: null, replaceState(state, _, to) { this.state = state; if (to) location.hash = to.includes("#") ? to.slice(to.indexOf("#")) : ""; }, pushState(...all) { this.replaceState(...all); }};
	  sessionStorage.getItem = () => "session";
	  globalThis.TextDecoder = class { decode(x) { return x; } };
	  globalThis.requests = [];
	  let deliver = null;
	  const waiting = [];
	  globalThis.ringRest = () => { const go = deliver; deliver = null; go({value: "event: rest\ndata: {}\n\n"}); };
	  globalThis.cut = () => { const go = deliver; deliver = null; go({done: true}); };
	  globalThis.feed = () => { const block = "event: board\ndata: " + ask("GET", "/api/board", "").text + "\n\n"; if (deliver) { const go = deliver; deliver = null; go({value: block}); } else waiting.push({value: block}); };
	  globalThis.fetch = async (path, {method = "GET", body = ""} = {}) => {
	    if (path === "/api/events") return {ok: true, status: 200, headers: {get: () => ""}, body: {getReader: () => ({cancel() {}, read: () => waiting.length ? Promise.resolve(waiting.shift()) : new Promise(done => { deliver = done; })})}};
	    const r = ask(method, path, body);
	    requests.push(method + " " + path + " " + body + " -> " + r.code);
	    return {ok: r.code >= 200 && r.code < 300, status: r.code, headers: {get: () => ""}, text: async () => r.text, json: async () => JSON.parse(r.text)};
	  };`)
	b.run(b.first)
	b.script("app.js")
	b.run(`document.dispatchEvent(new Event("DOMContentLoaded")); feed()`)
	return func() { b.t.Helper(); b.run(`feed()`); b.run(`feed()`) }
}

// TestWholePage starts the page on a window where everything is there, opens
// each section and presses one button in it.
func TestWholePage(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	set, look := make(chan string, 4), make(chan web.Look, 1)
	look <- web.Look{Appearance: "dark", Navigation: "menu"}
	needs.Settings = web.SettingsNeeds{
		Settings: func(context.Context) ([]web.SettingGroup, error) {
			return []web.SettingGroup{{Heading: "Work", Settings: []web.Setting{{ID: "permissions", Title: "Permissions a new conversation starts with", Kind: web.SettingChoose,
				Parts: []web.SettingPart{{Options: []web.SettingOption{{ID: "plan", Name: "Plan Mode", Chosen: true}, {ID: "default", Name: "Always Ask"}}}}}}}}, nil
		},
		Set:  func(_ context.Context, id, option string) error { set <- id + "=" + option; return nil },
		Look: func(context.Context) <-chan web.Look { return look },
	}
	needs.Work = web.WorkNeeds{
		Functions: func(context.Context) []web.Function {
			return []web.Function{{ID: "build", Name: "Build", Does: "Builds a task.", Ready: true}}
		},
		Runs: func() ([]web.Run, error) {
			return []web.Run{{ID: "r1", Task: web.Task{Title: "Greeting"}, Engine: "codex", State: web.RunFinished, Started: time.Now(), Into: "main"}}, nil
		},
		Accept: func(context.Context, string, string, string) (web.Delivery, error) {
			return web.Delivery{Into: "main"}, nil
		},
	}
	needs.Map = web.MapNeeds{
		Show: func(web.MapLook) (web.Drawing, error) {
			return web.Drawing{Revision: 1, Digest: "one", Accepted: true, Parts: []web.MapBox{{ID: "store", Name: "Store"}, {ID: "shop", Name: "Shop"}}}, nil
		},
		Point: func(context.Context, web.Selection, string) (web.Pointed, error) {
			return web.Pointed{Text: "part store"}, nil
		},
	}
	needs.Memory = web.MemoryNeeds{
		Search: func(string) ([]web.Memory, error) {
			return []web.Memory{{ID: "m1", Title: "Tabs", Body: "Use tabs.", Kind: web.MemoryPreference}}, nil
		},
	}
	needs.Install = web.InstallNeeds{
		Version: func() string { return "1.2" },
		FirstUse: func(context.Context) []web.Check {
			return []web.Check{{Name: "Git", Sentence: "It is not installed.", Button: web.InstallButton{Label: "Get Git", Web: "https://example.org/git"}}}
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.settings.groups.0.settings.0.id", "permissions")
	p.shows("look.appearance", "dark")
	p.shows("places.work.loaded", true)
	p.shows("places.map.state", "map")
	p.shows("places.install.checked", true)

	b := newBrowser(t)
	feed := b.whole(p)
	for range 4 {
		feed()
		b.run(`timers()`)
	}
	b.calm()
	b.says(`document.querySelector("#console-first").textContent`, "Git", "It is not installed.")
	b.says(`document.documentElement.dataset.theme`, "dark")
	open := func(section, words string) {
		t.Helper()
		b.run(`location.hash = "#console/` + section + `"; dispatchEvent(new Event("hashchange"))`)
		feed()
		feed()
		b.says(`document.body.querySelectorAll("#console-map, #console-section, #console-logs, #console-health").filter(n => !n.hidden).map(n => n.textContent).join(" ")`, words)
		b.calm()
	}
	// Security is there, locked: a press says one line and opens nothing.
	b.run(`location.hash = ""; document.querySelector('[data-section="security"]').click()`)
	b.says(`document.querySelector("#feedback").textContent + "|" + location.hash + "|" + document.querySelector("#console-section").hidden`, "Security is coming soon.||true")
	b.says(`document.querySelector('[data-section="security"]').textContent + "|" + document.querySelector('[data-section="security"]').getAttribute("aria-label") + "|" + document.querySelectorAll(".cn-lock").length`, "SecuritySoon|Security, soon|1")
	b.calm()

	open("settings", "Permissions a new conversation")
	b.run(`press(document.querySelector("#console-section"), "Always Ask")`)
	select {
	case got := <-set:
		if got != "permissions=default" {
			t.Errorf("the page set %s", got)
		}
	default:
		t.Error("the press in Settings went nowhere")
	}
	open("tasks", "Ready for you")
	b.run(`press(document.querySelector("#console-section"), "Accept into main")`)
	b.says(`document.querySelector("#console-section").textContent`, "is in main now.")
	open("reviews", "Not reviewed")
	open("memory", "Use tabs.")
	open("report", "Marshal 1.2")
	open("logs", "Nothing happened yet")
	open("activity", "Nothing has happened yet")
	open("team", "The Marshal")
	open("limits", "No engine reported yet")
	open("architecture", "Store")
	b.run(`press(document.querySelector("#console-map"), "Select Store");
	  const question=document.querySelector(".ca-beside textarea"); question.value="Which files belong here?"; question.oninput(); press(document.querySelector("#console-map"), "Ask the Marshal about this: Store")`)
	feed()
	b.says(`String(document.querySelector("#console-chat").hidden)`, "false")
	b.says(`document.querySelector("#console-about").textContent`, "About Store")
	b.says(`document.querySelector(".cc-input").value`, "session", "Which files belong here?")
	b.run(`press(document.querySelector("#console-about"), "Do not send this place")`)
	feed()
	b.says(`String(document.querySelector("#console-about").hidden)`, "true")
	open("architecture", "Store")
	if b.run(`document.querySelector(".ca-beside textarea")?.value`).String() != "" {
		t.Error("the transferred question remains on the map")
	}
	b.calm()
}

func TestRemoveMarshal(t *testing.T) {
	n := newOutside().needs()
	var attempts kept[int]
	n.Install.Uninstall = func() error {
		attempts.set(attempts.get() + 1)
		if attempts.get() == 1 {
			return errors.New("Marshal is still installed.")
		}
		return nil
	}
	_, p := openWith(t, n)
	p.says(p.do("install", "uninstall", fields{}), "refused")
	b, draw := drawn(t, p)
	b.run(`document.querySelector('[data-section="settings"]').click()`)
	draw()
	b.run(`globalThis.settingsPane = document.querySelector("#console-section")
	  globalThis.removeApp = () => press(settingsPane, "Remove Marshal from this computer")
	  removeApp(); press(settingsPane, "Keep Marshal"); removeApp()`)
	draw()
	b.says("settingsPane.textContent", "Remove Marshal from this computer?", "local reports", "Your project and conversations stay")
	if attempts.get() != 0 {
		t.Fatal("removed before confirmation")
	}
	b.run(`press(settingsPane, "Yes, remove Marshal")`)
	b.says("settingsPane.textContent", "Remove Marshal from this computer")
	b.run(`removeApp(); press(settingsPane, "Yes, remove Marshal")`)
	draw()
	b.says("settingsPane.textContent", "Marshal was removed.")
	b.run(`if (deliver) cut(); timers()`)
	b.says(`document.querySelector("#console-offline").textContent`, "Marshal was removed.")
	b.says(`document.querySelector("#console-retry-now").hidden`, "true")
	p.says(p.do("install", "uninstall", fields{"confirmed": true}), "refused")
	if attempts.get() != 2 {
		t.Fatal(attempts.get())
	}
}

func TestChoosePlaceAgain(t *testing.T) {
	n := newOutside().needs()
	updates := make(chan web.TreeState, 1)
	updates <- web.TreeState{Version: 1, Stale: true, StaleRun: "price", Failure: "This place changed. Choose it again."}
	n.Tree.Watch = func(context.Context) <-chan web.TreeState { return updates }
	n.Tree.Act = func(context.Context, web.TreeAction) error { return nil }
	n.Work.Runs = func() ([]web.Run, error) {
		return []web.Run{{ID: "other", Decision: "other-version", State: web.RunFinished}, {ID: "price", Decision: "reviewed", State: web.RunFinished, Task: web.Task{Title: "Tax"}}}, nil
	}
	n.Map.Show = func(web.MapLook) (web.Drawing, error) {
		return web.Drawing{Revision: 2, Digest: "map", Accepted: true, Parts: []web.MapBox{{ID: "price", Name: "Price calculation"}}}, nil
	}
	selected := make(chan web.Selection, 1)
	n.Map.Point = func(_ context.Context, s web.Selection, _ string) (web.Pointed, error) {
		selected <- s
		return web.Pointed{Text: "Tax"}, nil
	}
	_, p := openWith(t, n)
	p.shows("places.map.state", "map")
	p.shows("places.tree.Stale", true)
	p.shows("places.work.loaded", true)
	b, draw := drawn(t, p)
	b.run(`press(document.querySelector("#console-tree"),"Open the map")`)
	draw()
	b.run(`const map=document.querySelector("#console-map");press(map,"Select Price calculation");press(map,"Ask the Marshal about this: Price calculation")`)
	select {
	case s := <-selected:
		if s.Run != "price" || s.Decision != "reviewed" || s.Revision != 2 {
			t.Fatalf("selection %+v", s)
		}
	default:
		t.Fatal("no place chosen")
	}
}

func TestSuggestionKeepsTheMessage(t *testing.T) {
	n := newOutside().needs()
	n.Conversation.Send = func(context.Context, web.Message) <-chan web.Event {
		out := make(chan web.Event, 1)
		out <- web.Event{Kind: web.Finished}
		close(out)
		return out
	}
	_, p := openWith(t, n)
	b, draw := drawn(t, p)
	draw()
	b.run(`const input=document.querySelector(".cc-input");
 input.value="My idea"; input.dispatchEvent(new Event("input",{bubbles:true}));
 press(document.querySelector("#console-starts"),"Plan the next feature with me")`)
	b.says("input.value", "My idea", "Plan the next feature with me")
	b.says(`String(requests.filter(x=>x.includes('"action":"send"')).length)`, "0")
}
