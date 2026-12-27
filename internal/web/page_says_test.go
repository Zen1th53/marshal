package web_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// A reply that another window starts in the open conversation comes to this one
// by itself, with its question, and so does one that has ended already.
func TestFollowsTheOtherWindow(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	var mu sync.Mutex
	turns := []web.Turn{{ID: "1", Text: "Old words", Engine: "codex", State: web.TurnFinished, Reply: []web.Part{{Text: "Old reply"}}}}
	last := time.Now()
	var events chan web.Event
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(turns), nil
	}
	needs.Conversation.Conversations = func() ([]web.Summary, error) {
		mu.Lock()
		defer mu.Unlock()
		return []web.Summary{{ID: "kept-9", Title: "Shared", Last: last}}, nil
	}
	needs.Conversation.Follow = func(_ context.Context, id string) (<-chan web.Event, bool) {
		mu.Lock()
		defer mu.Unlock()
		return events, events != nil && id == "kept-9"
	}
	answered := make(chan string, 1)
	needs.Conversation.Answer = func(_, _, choice string) error { answered <- choice; return nil }
	_, p := openWith(t, needs)
	p.talk("/api/conversation", map[string]any{"action": "resume", "target": "kept-9"})
	f := p.until("the kept words", func(f frame) bool { return len(f.Thread.Turns) == 1 })
	chat, first := f.Conversation.ID, f.Thread.Turns[0].ID

	running := make(chan web.Event)
	mu.Lock()
	turns = append(turns, web.Turn{ID: "2", Text: "From the terminal", Engine: "codex", State: web.TurnRunning})
	events = running
	mu.Unlock()
	ask := web.Question{ID: "q", Text: "Go on?", Choices: []web.Choice{{ID: "y", Label: "Yes"}}}
	running <- web.Event{Kind: web.TextPiece, Text: "I will."}
	running <- web.Event{Kind: web.Asked, Question: ask}
	f = p.until("its question", func(f frame) bool { return f.Decision != nil })
	if f.Conversation.ID != chat || len(f.Thread.Turns) != 2 || f.Thread.Turns[0].ID != first || f.Thread.Turns[1].Prompt != "From the terminal" {
		t.Fatalf("not the same conversation with one reply more: %+v", f)
	}

	// An answer that did not reach the engine brings the question back.
	ask.Answer = "y"
	running <- web.Event{Kind: web.Asked, Question: ask}
	p.until("the card settled", func(f frame) bool { return f.Decision == nil })
	running <- web.Event{Kind: web.Answered, Question: web.Question{ID: "q"}}
	f = p.until("the question again", func(f frame) bool { return f.Decision != nil })
	yes := f.Decision.Choices[0]
	if code, out := p.act(f, "choice:"+yes.ID+"/"+yes.Value, map[string]any{"action": "decide", "choice": yes.ID, "value": yes.Value}); code != 200 || <-answered != "y" {
		t.Fatalf("not answered from here: %d %+v", code, out)
	}
	mu.Lock()
	events = nil
	turns[1].State, turns[1].Reply = web.TurnFinished, []web.Part{{Text: "I will."}}
	mu.Unlock()
	running <- web.Event{Kind: web.Finished}
	close(running)
	p.until("the end", func(f frame) bool { return f.Thread.Turns[1].State == "complete" })

	// One that began and ended between two looks.
	mu.Lock()
	turns = append(turns, web.Turn{ID: "3", Text: "A quick one", Engine: "codex", State: web.TurnFinished, Reply: []web.Part{{Text: "Done."}}})
	last = last.Add(time.Minute)
	mu.Unlock()
	var got frame
	for end := time.Now().Add(9 * time.Second); len(got.Thread.Turns) != 3 && time.Now().Before(end); {
		select {
		case got = <-p.frames:
		case <-time.After(100 * time.Millisecond):
		}
	}
	if len(got.Thread.Turns) != 3 || got.Thread.Turns[2].Prompt != "A quick one" {
		t.Fatalf("the quick one never came: %+v", got.Thread.Turns)
	}
}

// A changed setting reaches the conversation that is still empty, until the
// user picks something in it.
func TestAChangedSettingReachesTheEmptyConversation(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	var mu sync.Mutex
	engine := "claude"
	needs.Conversation.Start = func() (string, string, string) {
		mu.Lock()
		defer mu.Unlock()
		return engine, "", ""
	}
	needs.Settings.Settings = func(context.Context) ([]web.SettingGroup, error) { return nil, nil }
	needs.Settings.Set = func(_ context.Context, _, option string) error {
		mu.Lock()
		defer mu.Unlock()
		engine = option
		return nil
	}
	_, p := openWith(t, needs)
	f := p.until("the engines", func(f frame) bool { return f.Conversation.Facts.Provider == "claude" })
	p.says(p.do("settings", "set", fields{"id": "engine", "option": "codex"}), "done")
	f = p.until("the new start", func(f frame) bool { return f.Conversation.Facts.Provider == "codex" })
	p.talk("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "level", "value": "high"})
	p.says(p.do("settings", "set", fields{"id": "engine", "option": "claude"}), "done")
	// The answer to the press comes after the conversation has heard of it.
	if got := p.now().Conversation.Facts.Provider; got != "codex" {
		t.Errorf("the setting took the pick away: %s", got)
	}
}

// A browser that had the page opens it again after Marshal was started anew, at
// the same address; without the record it is not known.
func TestOpenAgainAfterRestart(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var record []byte
	needs := newOutside().needs()
	needs.Browsers = web.Browsers{
		Kept: func() ([]byte, error) { mu.Lock(); defer mu.Unlock(); return record, nil },
		Keep: func(data []byte) error { mu.Lock(); defer mu.Unlock(); record = slices.Clone(data); return nil },
	}
	w, err := web.New().Serve(0, needs)
	if err != nil {
		t.Fatal(err)
	}
	link, _ := w.Link()
	base, secret, _ := strings.Cut(link, "/?t=")
	_, session := (&page{t: t, base: base, bearer: secret}).ask("POST", "/api/session", "", "", nil)
	key, _ := session.Again.(string)
	w.Close()
	http.DefaultClient.CloseIdleConnections() // they lead to the window that is gone
	if key == "" || strings.Contains(string(record), key) {
		t.Fatalf("the record %s of the key %q", record, key)
	}

	w, err = web.New().Serve(0, needs)
	if err != nil {
		t.Fatal(err)
	}
	link, _ = w.Link()
	code, out := (&page{t: t, base: base, bearer: key}).ask("POST", "/api/again", "", "", nil)
	w.Close()
	if !strings.HasPrefix(link, base+"/") || code != 200 || out.Link == "" {
		t.Fatalf("at %s the old page of %s gets %d %+v", link, base, code, out)
	}

	http.DefaultClient.CloseIdleConnections()
	needs.Browsers = web.Browsers{}
	w, err = web.New().Serve(0, needs)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	link, _ = w.Link()
	base, _, _ = strings.Cut(link, "/?t=")
	if code, _ := (&page{t: t, base: base, bearer: key}).ask("POST", "/api/again", "", "", nil); code != 401 {
		t.Fatalf("without the record the key answers %d", code)
	}
}

// news tells one sentence that belongs to no reply.
func news(text string) func(context.Context) <-chan string {
	return func(context.Context) <-chan string {
		out := make(chan string, 1)
		out <- text
		return out
	}
}

// What belongs to no reply is told until it is closed, and a conversation can
// say of itself that it is only to be read.
func TestNoticesAndNotes(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Conversation.News = news("The sound file is gone.")
	needs.Conversation.Conversations = func() ([]web.Summary, error) {
		return []web.Summary{{ID: "old", Title: "Older", Note: "From Marshal 1.0", ReadOnly: true, Last: time.Now()}}, nil
	}
	_, p := openWith(t, needs)
	p.shows("notices.0", "The sound file is gone.")
	b := newBrowser(t)
	feed := b.whole(p)
	feed()
	b.says(`document.querySelector("#console-notice").textContent + document.querySelector("#console-notice").hidden`, "The sound file is gone.", "false")
	b.run(`document.querySelector("#console-notice button").onclick()`)
	p.shows("notices", []any{})
	b.calm()

	list := p.json("POST", "/api/conversation", fields{"request": "list-0001", "action": "sessions"})
	if at(list, "sessions.0.note") != "From Marshal 1.0" || at(list, "sessions.0.readOnly") != true {
		t.Fatalf("the list says %v", list)
	}
}

// Saved choices for the old line must not bring it back.
func TestThemeInSections(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	look := make(chan web.Look, 1)
	look <- web.Look{Appearance: "dark", Navigation: "menu", StatusLine: []string{"project", "engine", "turn", "context", "limits"}}
	needs.Settings = web.SettingsNeeds{Look: func(context.Context) <-chan web.Look { return look }}
	_, p := openWith(t, needs)
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	b := newBrowser(t)
	feed := b.whole(p)
	for range 4 {
		feed()
		b.run(`timers()`)
	}
	b.says(`!document.querySelector("#console-status") && !document.querySelector(".console-status-row")`, "true")
	b.run(`document.querySelector(".cn-opener").click(); document.querySelector("#console-nav #console-look").click()`)
	b.says(`document.documentElement.dataset.theme`, "light")
	b.says(`document.querySelector(".cn-opener").getAttribute("aria-expanded")`, "false")
	b.calm()
}

// The logs say why something failed; what may not be seen is cut out of the
// sentence.
func TestLogsSayWhy(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	why := "The turn failed: could not write /home/ann/notes/plan.txt, see https://example.org/x?token=abc and ask ann@example.org."
	needs.Logs.LastLines = func(int) ([]web.LogLine, error) {
		return []web.LogLine{{Time: time.Now(), Text: "The turn finished after 2s.", Kind: "turn"}, {Time: time.Now(), Text: why, Kind: "turn"}}, nil
	}
	_, p := openWith(t, needs)
	board := p.shows("activity.0.tone", "bad")
	if at(board, "activity.1.tone") != "" {
		t.Errorf("a turn that went well is %v", at(board, "activity.1.tone"))
	}
	b := newBrowser(t)
	b.module("logs", "console-logs.js")
	b.js.Set("lines", []string{why, "The key sk-abcdef123456 was refused", "Sent Authorization: Token abc123", "Got Cookie: session=abc; csrf=def", "With password: seven words", "Then bearer abc, def", "Open /Users/ann", "It names C:\\Users\\ann\\x.txt",
		"http://127.0.0.1:80\n80/?t=abc"})
	b.run(`const host = document.createElement("div"); document.body.append(host);
	  logs.mountConsoleLogs(host, {activity: lines.map((text, i) => ({id: "l" + i, at: "2026-01-02T10:00:0" + i + "Z", last: "2026-01-02T10:00:0" + i + "Z", kind: "turn", text, tone: "bad"}))});
	  globalThis.logged = host.textContent`)
	got := b.says(`logged`, "The turn failed: could not write …/plan.txt, see [a link] and ask [an account]", "The key [hidden] was refused", "Got [hidden]", "It names …/x.txt", "9 errors")
	for _, secret := range []string{"ann", "abc", "sk-", "def", "words", "127.0"} {
		if strings.Contains(got, secret) {
			t.Errorf("the logs show %q: %s", secret, got)
		}
	}
	b.calm()
}

// What an engine wrote reads in Tasks as it reads in the conversation, and work
// that was taken in is not offered again.
func TestTasksReadAndDone(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Work.Runs = func() ([]web.Run, error) {
		return []web.Run{{ID: "r1", Task: web.Task{ID: "t1", Title: "Greeting", Do: "Say hello"}, Engine: "Codex", State: web.RunAccepted, Into: "main"}}, nil
	}
	needs.Work.Tasks = func() ([]web.Task, error) {
		return []web.Task{{ID: "t1", Title: "Greeting", Do: "Say hello"}, {ID: "t2", Title: "Parting", Do: "Say goodbye"}}, nil
	}
	needs.Work.Build = func(context.Context, web.Task, web.WorkWith) <-chan web.WorkEvent { return nil }
	_, p := openWith(t, needs)
	p.shows("places.work.loaded", true)
	_, board := p.raw("GET", "/api/board", "")
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.js.Set("told", board)
	b.run(`const work = JSON.parse(told).places.work; show({work}); globalThis.plans = () => slot.querySelectorAll(".ct-row").filter(n => n.dataset.key.startsWith("task:")).map(n => n.textContent)`)
	if got := b.says(`plans()[0]`, "Greeting", "In main"); strings.Contains(got, "Build") {
		t.Errorf("merged work is offered again: %s", got)
	}
	b.says(`plans()[1]`, "Parting", "Build")
	b.says(`slot.querySelectorAll(".cv-engine").at(-1).textContent + slot.textContent`, "XTasks")
	// A task that was changed since can be built.
	b.run(`work.tasks[0].do = "Say hello twice"; show({work})`)
	b.says(`plans()[0]`, "Build")

	b.run("answers['/api/places/work?run=r1'] = {status: 'done', run: {id: 'r1', task: {do: 'Say hello'}, report: 'I changed [hello.go](/home/a/hello.go) and **ran** `go test`:\\n\\n- one\\n- two <b>'}};" +
		`slot.querySelectorAll(".ct-toggle").find(n => n.textContent.includes("Accepted")).click()`)
	got := b.says(`slot.querySelector(".pl-read").textContent`, "I changed hello.go and ran go test:", "one", "two <b>")
	if strings.ContainsAny(got, "*`[") || strings.Contains(got, "/home") {
		t.Errorf("the marks are still there: %s", got)
	}
	b.run(`slot.querySelector(".rd-path").click()`)
	b.says(`copied`, "/home/a/hello.go")
	b.calm()
}

// A kept memory stands once: on its card until that goes, then in its group.
func TestAKeptMemoryStandsOnce(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("memory", "console-memory.js")
	b.run(`globalThis.port = {id: "w1", title: "Port", body: "It listens on 80.", kind: "fact", by: "agent", conversation: "c2", made: "2026-01-02T09:00:00Z"};
	  answers["/api/places/memory"] = {entries: [], trouble: ""};
	  globalThis.kept = {ready: true, waiting: [{...port, choices: [{id: "keep", label: "Keep"}]}], trouble: "", version: 1, can: {choose: true}}; show({memory: kept})`)
	b.run(`press(slot, "Keep: Port"); answers["/api/places/memory"] = {entries: [port], trouble: ""}; show({memory: {...kept, version: 2, waiting: []}})`)
	stands := func(where string) {
		t.Helper()
		b.says(`"cards=" + slot.querySelectorAll(".me-card").filter(n => !n.dataset.leaving).length + " " + slot.querySelectorAll(".me-group").filter(n => !n.dataset.leaving).map(n => n.textContent).join()`, "cards=1 ", where)
	}
	stands("Keep ✓")
	b.run(`timers()`)
	b.run(`timers()`) // the empty group has left
	stands("Facts")
	b.calm()
}

// Both ends say how full a conversation is with the same figure, rounded down.
func TestOneFigureForTheContext(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{ID: "1", Text: "Hi", Engine: "claude", State: web.TurnFinished, Facts: web.Facts{ContextUsed: 9600, ContextSize: 200000}}}, nil
	}
	_, p := openWith(t, needs)
	p.talk("/api/conversation", map[string]any{"action": "resume", "target": "kept-1"})
	p.until("the reply", func(f frame) bool { return len(f.Thread.Turns) == 1 })
	b := newBrowser(t)
	feed := b.whole(p)
	for range 4 {
		feed()
		b.run(`timers()`)
	}
	if page := b.run(`document.body.textContent + document.body.querySelectorAll("*").map(n => (n.getAttribute("aria-label") || "") + n.title).join(" ")`).String(); !strings.Contains(page, "4%") || strings.Contains(page, "5%") {
		t.Errorf("not the one figure 4%%")
	}
	b.calm()
}

// The names stand whole in their boxes, and the three layers every map has can
// be switched.
func TestMapNamesAndLayers(t *testing.T) {
	t.Parallel()
	names := []string{"Web interface", "Price calculation", "Project notes and documents", "Store"}
	needs := newOutside().needs()
	needs.Map.Show = func(web.MapLook) (web.Drawing, error) {
		d := web.Drawing{Revision: 1, Digest: "one", Accepted: true}
		d.Lines = []web.MapLine{{ID: "publish", From: "p0", To: "p2", Label: "publishes documentation versions", Stated: true}}
		for i, name := range names {
			d.Parts = append(d.Parts, web.MapBox{ID: fmt.Sprint("p", i), Name: name})
		}
		return d, nil
	}
	_, p := openWith(t, needs)
	board := p.shows("places.map.state", "map")
	b := mountMap(t, p.json("GET", "/api/architecture", nil), board)
	shown := b.says(`slot.querySelectorAll(".ca-node").map(n => n.querySelectorAll("text").map(x => x.textContent).join(" ")).join("|")`)
	for _, name := range names {
		if !strings.Contains(shown, name) {
			t.Errorf("%q is cut: %s", name, shown)
		}
	}
	b.says(`slot.querySelector(".ca-layers").textContent`, "Connections", "Areas", "Problems")
	b.says(`slot.querySelector(".ca-layers").textContent`, "The engine added the dotted lines.")

	b.says(`slot.querySelector(".ca-edge").getAttribute("aria-label")`, "added by the engine")
	b.says(`slot.querySelector(".ca-edge path").getAttribute("stroke-dasharray")`, "2 4")

	// The pointer does not unlight what was chosen together.
	b.run(`const at = name => slot.querySelectorAll(".ca-node").find(e => e.getAttribute("aria-label") === name);
	  at("Store").onclick({shiftKey: true}); at("Web interface").onclick({shiftKey: true}); at("Price calculation").onpointerenter({})`)
	b.says(`["Store", "Web interface", "Price calculation"].map(n => slot.querySelectorAll(".ca-node").find(e => e.getAttribute("aria-label") === n).getAttribute("class")).join("|")`, "ca-node|ca-node|ca-node ca-dim")
	b.calm()
}

// A page that lost its session says what helps: Marshal can run at another
// address, so nobody is told to start it as if it did not.
func TestTheWayBackIsSaid(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Conversation.News = news("Something to close.")
	_, p := openWith(t, needs)
	p.shows("notices.0", "Something to close.")
	for name, c := range map[string]struct{ answer, want string }{
		"nobody answers":     {`throw new Error("gone")`, "Marshal is not answering. If Marshal is running, press “Open in browser” in its terminal window. If not, start it in this folder."},
		"the key is refused": {`return {ok: false, status: 401, headers: {get: () => ""}, text: async () => "{}", json: async () => ({})}`, "This page could not be opened again. Marshal is running, but it does not know this page any more. Press “Open in browser” in its terminal window."},
	} {
		b := newBrowser(t)
		b.whole(p)
		// The next thing it asks for is refused: Marshal was started anew.
		b.run(`localStorage.getItem = () => globalThis.lost ? null : "key"; localStorage.removeItem = () => { globalThis.lost = true; };
		  globalThis.fetch = async () => ({ok: false, status: 401, headers: {get: () => ""}, text: async () => "{}", json: async () => ({})});
		  document.querySelector("#console-notice button").onclick()`)
		b.says(`String(document.querySelector("#console-again").hidden)`, "false")
		b.run(`
		  globalThis.fetch = async () => { ` + c.answer + ` }; document.querySelector("#console-again").click()`)
		if got := b.run(`document.querySelector("#offline").textContent`).String(); got != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// What waits in the memory is not "nothing", and a step that nobody timed has no
// time.
func TestWaitingMemoryAndUntimedStep(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	needs.Memory.Waiting = func() ([]web.Candidate, error) {
		return []web.Candidate{{Memory: web.Memory{ID: "m", Title: "Port"}}}, nil
	}
	_, p := openWith(t, needs)
	p.shows("places.memory.waiting.0.id", "m")
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.act(p.now(), "say", map[string]any{"action": "say", "text": "bad button"})
	p.until("the end", func(f frame) bool { return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].State == "failed" })
	b := newBrowser(t)
	feed := b.whole(p)
	feed()
	feed()
	b.says(`document.querySelector("#console-lead").textContent`, "One memory waits for your word.")

	c := newBrowser(t)
	c.module("consoleNames", "console-engines.js")
	c.script("console-marks.js", "console-ask.js", "console-particles.js", "console-living.js", "console-level.js", "console-thread-turn.js", "console-reading.js", "console-thread.js",
		"console-composer.js", "console-provider.js", "console-conversation.js")
	c.run(talkPage)
	c.run(`talk.update(frame([{id: "t1", state: "complete", prompt: "Hello", blocks: [{id: "b1", kind: "tool_use", state: "complete", text: "Read a.go", tookMs: 0}, {id: "b2", kind: "tool_use", state: "complete", text: "Read b.go", tookMs: 4}]}]))`)
	if got := c.says(`at.thread.textContent`, "Read a.go", "4 ms"); strings.Contains(got, "0 ms") {
		t.Errorf("a time that nobody measured is shown: %s", got)
	}
	c.calm()
}
