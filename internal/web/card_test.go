package web_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

const startCard = "Start a worker for this: Page\nMake the heading short.\nKeep the links.\nCheck the result.\nWho does it: Claude · Opus · Ask first\nIt works on a branch of its own."

// A worker that was ordered in the chat is allowed on the card in the chat. Until then
// it has not begun, and nothing counts it as work. The same words asked by the next
// worker are a question of their own.
func TestAWorkerIsAllowedInTheChat(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	engines := needs.Conversation.Engines
	needs.Conversation.Engines = func(ctx context.Context) ([]web.Engine, error) {
		all, err := engines(ctx)
		all[1].Modes = []web.Mode{{ID: "default", Name: "Default", Start: true}, {ID: "ask", Name: "Ask first"}}
		return all, err
	}
	asks := func(run string) *web.WorkQuestion {
		return &web.WorkQuestion{ID: "start-" + run, Text: startCard, Choices: []web.WorkChoice{{ID: "yes", Label: "Yes, start it"}, {ID: "no", Label: "No", No: true}}}
	}
	var question kept[map[string]*web.WorkQuestion]
	question.set(map[string]*web.WorkQuestion{"r1": asks("r1"), "r2": asks("r2")})
	answered := make(chan string, 2)
	began := time.Now()
	needs.Work = web.WorkNeeds{
		Runs: func() ([]web.Run, error) {
			var out []web.Run
			for _, id := range []string{"r1", "r2"} {
				r := web.Run{ID: id, Task: web.Task{Title: "Page"}, Engine: "claude", State: web.RunRunning, Started: began}
				if question.get()[id] != nil {
					r.Waits = "It starts when you say Yes."
				}
				out = append(out, r)
			}
			return out, nil
		},
		Jobs: func() []web.WorkJob {
			var out []web.WorkJob
			for _, id := range []string{"r1", "r2"} {
				out = append(out, web.WorkJob{ID: id, What: "build", Run: id, Title: "Page", Chat: true, Started: began, Question: question.get()[id]})
			}
			return out
		},
		Watch: func(ctx context.Context, _ string) (<-chan web.WorkEvent, bool) {
			events := make(chan web.WorkEvent)
			go func() { <-ctx.Done(); close(events) }()
			return events, true
		},
		AnswerJob: func(job, q, choice string) error {
			left := map[string]*web.WorkQuestion{"r1": question.get()["r1"], "r2": question.get()["r2"]}
			left[job] = nil
			question.set(left)
			answered <- job + " " + q + " " + choice
			return nil
		},
	}
	changed := make(chan web.WorkWith, 1)
	needs.Work.AnswerJobWith = func(job, q, choice string, with web.WorkWith) error {
		changed <- with
		return needs.Work.AnswerJob(job, q, choice)
	}
	_, p := openWith(t, needs)
	p.json("POST", "/api/conversation", fields{"action": "resume", "target": "kept-1"})
	p.shows("thread.turns.0.prompt", "Old words")
	p.shows("places.work.jobs.0.waits", "It starts when you say Yes.")
	board := p.shows("places.work.jobs.1.waits", "It starts when you say Yes.")
	if at(board, "waits.1.choices.0.label") != "Yes, start it" || at(board, "waits.0.id") == nil {
		t.Fatalf("what waits is %v", at(board, "waits"))
	}
	if at(board, "lanes.items.0") != nil || at(board, "console.status.workers") != nil {
		t.Errorf("a worker that is not allowed yet works: %v, %v", at(board, "lanes.items"), at(board, "console.status.workers"))
	}

	b := newBrowser(t)
	feed := b.whole(p)
	b.turns(feed)
	if got := b.says(`document.querySelector("#console-open-runs").textContent`, "Runs"); got != "Runs" {
		t.Errorf("the button counts them: %s", got)
	}
	b.says(`document.querySelector("#console-lead").textContent`, "2 questions wait for your answer.")
	host := `document.querySelector("#console-waits")`
	b.says(host+`.textContent`, "Who does it: Claude", "Start", "Not now", "Show all", "Open in Tasks")
	b.run(`globalThis.card = ` + host + `.querySelector("li"); press(card, "Show all"); press(card, "Codex"); press(card, "GPT"); press(card, "high"); press(card, "Ask first")`)
	b.turns(feed)
	b.says(`card.textContent`, "Show less", "Who does it: Codex · GPT · high effort · Ask first")
	b.run(`press(card, "Start: Page")`)
	hear := func() string {
		select {
		case got := <-answered:
			return got
		case <-time.After(5 * time.Second):
			t.Fatalf("no answer came: %s", b.says(`requests.slice(-3).join("\n") + document.querySelector("#console-waits").textContent`))
			return ""
		}
	}
	first := hear()
	select {
	case with := <-changed:
		if with.Engine != "codex" || with.Model != "gpt" || with.Effort != "high" || with.Mode != "ask" {
			t.Fatalf("wrong worker: %+v", with)
		}
	default:
		t.Fatal("the worker choice was lost")
	}
	b.turns(feed)
	// The second click of a double-click on the first is no answer to the next one.
	b.run(`{ const e = new Event("click", {bubbles: true}); e.detail = 2; ` + host + `.querySelectorAll("button").find(n => n.textContent === "Start").dispatchEvent(e); }`)
	select {
	case got := <-answered:
		t.Errorf("a double-click answered %s", got)
	default:
	}
	b.run(`press(` + host + `, "Not now: Page")`)
	got := []string{first, hear()}
	job, other := first[:2], "r1"
	if job == "r1" {
		other = "r2"
	}
	if want := []string{job + " start-" + job + " yes", other + " start-" + other + " no"}; !slices.Equal(got, want) {
		t.Errorf("the answers are %q, not %q", got, want)
	}
	p.shows("waits.0", nil)
	p.shows("console.status.workers", 2) // both go on here: the No of this test ends nothing
	b.calm()
}

// Whoever allows a change on the card sees its lines there.
func TestTheCardShowsWhatIsAllowed(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("cards", "console-waits.js")
	b.run(`globalThis.host = document.createElement("div"); document.body.append(host);
	  globalThis.box = cards.mountWaits(host, () => {}, (_,w,choice) => globalThis.answer = choice);
	  globalThis.ask = {place: "tasks", id: "r", job: "job-1", question: "ask-1", name: "Page", text: ` + "`" + change + "`" + `, reason: "It is old.", blocks: true, choices: [{id: "y", label: "Yes"}, {id: "n", label: "No"}]};
	  globalThis.word = {place: "tasks", id: "s", name: "Shop", text: "It is built."};
	  box.update([ask, word, word, word, word], {lead: "", talking: true, card: false})`)
	b.says(`host.textContent`, "Codex wants to change a.go", "old := 1", "now := 2", "It is old.")
	// What is asked is read before the answers.
	if words := b.says(`host.querySelector("li").textContent`); strings.Index(words, "now := 2") > strings.Index(words, "Yes") || strings.Index(words, "It is old.") > strings.Index(words, "Yes") {
		t.Errorf("the answers stand before what is asked: %s", words)
	}
	// It holds a worker up, so it stays in sight; the list has all and scrolls.
	b.says(`[host.querySelector("ul").hidden, host.querySelector(".cw-fold").hidden, host.querySelectorAll("li").length].join()`, "false,true,5")
	// The card of the open conversation comes first and needs the room.
	b.run(`box.update([ask, word], {lead: "", talking: true, card: true})`)
	b.says(`[host.querySelector("ul").hidden, host.querySelector(".cw-fold").textContent].join()`, "true,Show the 2 things that wait for you")
	b.run(`box.update([ask, word], {lead: "", talking: true, card: false})`)
	b.says(`[host.querySelector("ul").hidden, host.querySelector(".cw-fold").hidden].join()`, "false,true")
	b.run(`box.update([word, word], {lead: "", talking: true, card: true})`)
	b.says(`[host.querySelector("ul").hidden, host.querySelector(".cw-fold").textContent].join()`, "true,Show the 2 things that wait for your word")
	b.run(`box.update([word], {work:{can:{accept:true,settle:true},runs:[{id:"s",state:"finished",inWay:true,myFiles:["one.txt"]}]}});
 press(host,"Commit my changes, then accept")`)
	b.says(`JSON.stringify(answer.fields)`, `{"on":false,"files":["one.txt"]}`)
	b.calm()
}

// Tasks does not say that a worker builds before it is allowed to.
func TestNotStartedBeforeTheYes(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.module("nav", "console-nav.js")
	b.run(`globalThis.job = {id: "j", kind: "build", title: "Page", run: "r", state: "running", engine: "claude", started: "2026-01-02T09:59:50Z", steps: [], waits: "It starts when you say Yes.",
	    question: {id: "a", text: "Start a worker?\nIt works alone.", choices: [{id: "yes", label: "Yes, start it"}]}};
	  globalThis.draw = jobs => { globalThis.work = {ready: true, loaded: true, version: 1, can: {}, functions: [], tasks: [], own: [], runs: [], jobs}; show({work}); };
	  draw([job])`)
	if got := b.says(`slot.textContent`, "Not started", "Waits for your answer", "Yes, start it", "1 question waits for you"); strings.Contains(got, "Building") || strings.Contains(got, "job runs") {
		t.Errorf("it builds already: %s", got)
	}
	b.run(`draw([{...job, question: null}])`)
	b.says(`slot.textContent + JSON.stringify(nav.marks({places: {work}}).tasks || "no mark")`, "1 job has not begun", "It starts when", "no mark")
	b.run(`draw([{...job, waits: "", question: null}])`)
	b.says(`slot.textContent`, "Building", "1 job runs")
	b.calm()
}

// Files of the user that are in the way are settled by one press, where that is offered.
func TestOwnFilesInTheWay(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	var clean kept[bool]
	stands := func() []string {
		if clean.get() {
			return nil
		}
		return []string{"a.md"}
	}
	did := make(chan string, 1)
	needs.Work = web.WorkNeeds{
		Runs: func() ([]web.Run, error) {
			return []web.Run{{ID: "r", Decision: "first", Task: web.Task{Title: "Page"}, State: web.RunFinished, Into: "main", InTheWay: stands(), Started: time.Now()}}, nil
		},
		Accept: func(_ context.Context, _, conversation, decision string) (web.Delivery, error) {
			if clean.get() && (conversation != "kept-1" || decision != "first") {
				t.Error("lost the conversation while settling changes")
			}
			if !clean.get() {
				return web.Delivery{}, &web.WorkInTheWay{Files: []string{"a.md"}, Text: "Nothing was merged: a.md has changes of yours."}
			}
			return web.Delivery{Into: "main"}, nil
		},
	}
	_, plain := openWith(t, needs)
	plain.shows("places.work.loaded", true)
	plain.says(plain.do("work", "accept", fields{"id": "r"}), "refused", "a.md has changes")
	if board := plain.shows("places.work.runs.0.myFiles.0", "a.md"); at(board, "places.work.can.settle") != false {
		t.Error("it is offered although nobody can do it")
	}
	plain.shows("places.work.runs.0.refused", "Nothing was merged: a.md has changes of yours.")
	// The user commits the file without a press here: then nothing is refused any more.
	clean.set(true)
	board := plain.shows("places.work.runs.0.refused", "")
	if at(board, "places.work.runs.0.inWay") != false {
		t.Error("a file of the user still stands in the way")
	}
	clean.set(false)
	needs.Work.Settle = func(_ context.Context, run, decision string, files []string, aside bool) (string, error) {
		if decision != "first" {
			t.Error("settled a different decision")
		}
		clean.set(true)
		did <- run + " " + strings.Join(files, ",") + map[bool]string{true: " aside", false: " commit"}[aside]
		return "Your changes are in a commit of their own.", nil
	}
	_, p := openWith(t, needs)
	p.shows("places.work.loaded", true)
	p.says(p.do("work", "accept", fields{"id": "r"}), "refused")
	for _, files := range [][]string{nil, {"a.md", "b.md"}, {"b.md"}} {
		p.says(p.do("work", "settle", fields{"id": "r", "decision": "first", "files": files}), "refused", "could not be verified")
	}
	p.says(p.do("work", "settle", fields{"id": "r", "decision": "old", "files": []string{"a.md"}}), "refused")
	answer := p.do("work", "settle", fields{"id": "r", "decision": "first", "on": true, "conversation": "kept-1", "files": []string{"a.md"}})
	p.says(answer, "done", "commit of their own")
	if got := <-did; got != "r a.md aside" {
		t.Errorf("settled %s", got)
	}
	p.shows("places.work.runs.0.myFiles.0", nil)
	p.says(p.do("work", "settle", fields{"id": "r", "decision": "first", "files": []string{"b.md"}}), "refused", "could not be verified")

	// After a start the run itself says it. What could not be settled says why, and what
	// is in the way now is what the run names then.
	needs.Work.Runs = func() ([]web.Run, error) {
		return []web.Run{{ID: "r", Task: web.Task{Title: "Page"}, State: web.RunStopped, InTheWay: []string{"b.md"}, Started: time.Now()}}, nil
	}
	needs.Work.Settle = func(_ context.Context, _, _ string, files []string, _ bool) (string, error) {
		return "", errors.New("Nothing was moved: " + files[0] + " is open.")
	}
	_, p = openWith(t, needs)
	if board := p.shows("places.work.runs.0.myFiles.0", "b.md"); at(board, "places.work.runs.0.refused") != "" {
		t.Error("it says that an Accept was refused, and nobody pressed it")
	}
	p.says(p.do("work", "settle", fields{"id": "r", "files": []string{"b.md"}}), "refused", "b.md is open")
	needs.Work.Settle = func(context.Context, string, string, []string, bool) (string, error) { return "", nil }
	needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) {
		return web.Delivery{}, errors.New("Nothing was merged.")
	}
	_, p = openWith(t, needs)
	p.shows("places.work.loaded", true)
	if got := p.do("work", "settle", fields{"id": "r", "files": []string{"b.md"}})["text"]; got != "Nothing was merged." {
		t.Errorf("Accept says %q", got)
	}

	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.draw = settle => show({work: {ready: true, loaded: true, version: 1, can: {accept: true, settle}, functions: [], tasks: [], own: [], jobs: [],
	    runs: [{id: "r", title: "Page", state: "finished", yours: true, inWay: true, myFiles: ["b.md"], button: {}, started: "2026-01-02T09:00:00Z", into: "main", refused: "a.md has changes of yours. No worker can repair that."}]}});
	  draw(false)`)
	if got := b.says(`slot.textContent`, "Accept into main"); strings.Contains(got, "Commit my changes") {
		t.Errorf("it is offered: %s", got)
	}
	b.run(`draw(true); replies.settle = {status: "done", delivery: {into: "main"}, text: "They are aside."}; press(slot, "Put my changes aside, then accept")`)
	b.last(`"settle",{"id":"r","on":true,"files":["b.md"]}`)
	b.says(`slot.textContent`, "is in main now. They are aside.")
	b.run(`show({work: {ready: true, loaded: true, version: 2, can: {accept: true, settle: true}, functions: [], tasks: [], own: [], jobs: [],
	    runs: [{id: "r", title: "Page", state: "stopped", branch: "work/r", inWay: true, myFiles: ["b.md"], button: {}, started: "2026-01-02T09:00:00Z"}]}})`)
	b.says(`slot.textContent`, "Accept what is there", "Commit my changes, then accept", "you have changes of your own in b.md")
	b.calm()
}

// The Stop of one of two replies is done when the mouse goes down: the words above it
// grow, so the click can end beside it. The click after it does nothing more.
func TestStopOfOneReplyIsDoneWithThePress(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.script("console-pair.js")
	b.run(`globalThis.sent = [];
	  const make = (tag, cls, text) => { const n = document.createElement(tag); n.className = cls || ""; if (text) n.textContent = text; return n; };
	  const one = consolePair.thread(make, (n, text) => { n.textContent = text; }, () => (b, body) => sent.push(body.value)).name();
	  document.body.append(one.row); one.render("Claude / Opus", "", false, {role: "second", runs: true});
	  globalThis.stop = one.row.querySelector("button");
	  globalThis.fire = (type, more) => stop.dispatchEvent(Object.assign(new Event(type, {bubbles: true}), more));
	  fire("pointerdown", {button: 0, pointerType: "mouse"})`)
	b.says(`sent.join() + "."`, "second.")
	b.run(`fire("click", {detail: 1})`)
	if got := b.says(`sent.join()`); got != "second" {
		t.Errorf("one press stopped %s", got)
	}
	b.run(`fire("click", {detail: 0}); fire("pointerdown", {button: 0, pointerType: "touch"}); fire("click", {detail: 1})`)
	if got := b.says(`sent.join()`); got != "second,second,second" {
		t.Errorf("a key and a finger stopped %s", got)
	}
	b.calm()
}

// A run has the same decisions in the chat as on its Tasks row.
func TestReviewedWorkInChat(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	var accepted kept[bool]
	open := needs.Conversation.Open
	needs.Conversation.Open = func(id string) ([]web.Turn, error) {
		turns, err := open(id)
		if accepted.get() && id == "kept-1" {
			turns[0].After = []string{"Page merged into main.", "Checks passed."}
		}
		return turns, err
	}
	needs.Work = web.WorkNeeds{
		Runs: func() ([]web.Run, error) {
			run := web.Run{ID: "r", Task: web.Task{Title: "Page"}, Into: "main", State: web.RunFinished,
				Review: &web.Review{Findings: []web.WorkFinding{{Wrong: "Missing heading"}}}, Conflict: []string{"page.html"}}
			if accepted.get() {
				run.State = web.RunAccepted
			}
			return []web.Run{run}, nil
		},
		Accept: func(_ context.Context, run, conversation, _ string) (web.Delivery, error) {
			accepted.set(run == "r" && conversation == "kept-1")
			return web.Delivery{Into: "main"}, nil
		},
		Decline: func(context.Context, string, string) (web.Delivery, error) { return web.Delivery{}, nil },
		GoOn:    func(context.Context, string, string, web.WorkWith) <-chan web.WorkEvent { return nil },
	}
	_, p := openWith(t, needs)
	p.json("POST", "/api/conversation", fields{"action": "resume", "target": "kept-1"})
	p.shows("waits.0.id", "r")
	b, draw := drawn(t, p)
	b.says(`document.querySelector("#console-waits").textContent`, "Missing heading", "Let a worker repair it", "Send back with findings", "Accept into main", "Decline")
	b.run(`press(document.querySelector("#console-waits"), "Accept into main: Page")`)
	p.shows("places.work.runs.0.state", "accepted")
	p.shows("waits.0", nil)
	draw()
	b.says(`document.querySelector("#console-waits").children.length`, "0")
	for i := range 2 {
		if i > 0 {
			p.json("POST", "/api/conversation", fields{"action": "resume", "target": "kept-1"})
			draw()
		}
		b.says(`document.querySelectorAll("#console-thread .ct-note").map(n => n.textContent).join("|")`, "Page merged into main.|Checks passed.")
	}
	b.calm()
}

func TestRemarkFromAnotherWindow(t *testing.T) {
	n := newOutside().needs()
	updates := make(chan string, 3)
	n.Conversation.Remarked = func(context.Context) <-chan string { return updates }
	var saved kept[bool]
	open := n.Conversation.Open
	n.Conversation.Open = func(id string) ([]web.Turn, error) {
		turns, err := open(id)
		if id == "kept-1" && saved.get() {
			turns[0].After = []string{"Merged elsewhere."}
		}
		return turns, err
	}
	_, p := openWith(t, n)
	p.json("POST", "/api/conversation", fields{"action": "resume", "target": "kept-1"})
	b, draw := drawn(t, p)
	saved.set(true)
	updates <- "another"
	updates <- "kept-1"
	updates <- "kept-1"
	close(updates)
	p.shows("thread.turns.0.after.0", "Merged elsewhere.")
	draw()
	notes := b.run(`document.querySelectorAll("#console-thread .ct-note").map(n => n.textContent).join("|")`).String()
	if notes != "Merged elsewhere." {
		t.Fatalf("merge notes %q", notes)
	}
}

func TestDisplayedDecision(t *testing.T) {
	n := newOutside().needs()
	var current kept[string]
	current.set("shown")
	got := make(chan string, 3)
	n.Work = web.WorkNeeds{
		Runs: func() ([]web.Run, error) {
			return []web.Run{{ID: "r", Decision: current.get(), Task: web.Task{Title: "Cart"}, State: web.RunFinished}}, nil
		},
		Accept: func(_ context.Context, run, conversation, decision string) (web.Delivery, error) {
			got <- "accept " + decision
			return web.Delivery{}, errors.New("The work changed.")
		},
		Decline: func(_ context.Context, run, decision string) (web.Delivery, error) {
			got <- "decline " + decision
			return web.Delivery{}, nil
		},
	}
	_, p := openWith(t, n)
	p.shows("waits.0.id", "r")
	b, draw := drawn(t, p)
	current.set("new")
	p.do("work", "reload", fields{})
	p.shows("places.work.runs.0.decision", "new")
	b.run(`press(document.querySelector("#console-waits"), "Accept: Cart")`)
	if len(got) != 1 || <-got != "accept shown" {
		t.Fatal("accept lost the displayed decision")
	}
	draw()
	b.says(`document.querySelector("#console-waits").textContent`, "The work changed.")
	b.run(`press(document.querySelector("#console-waits"), "Decline: Cart")`)
	if len(got) != 1 || <-got != "decline new" {
		t.Fatal("decline lost the refreshed decision")
	}
}

func TestTasksDecisionDuringRedraw(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.listRun = (version, decision) => show({work: {ready: true, loaded: true, version, can: {accept: true}, functions: [], tasks: [], own: [], jobs: [],
	    runs: [{id: "r", decision, title: "Cart", state: "finished", yours: true, button: {}, started: "2026-01-02T09:00:00Z"}]}});
	  listRun(1, "before");
	  const first = slot.querySelectorAll("button").find(b => b.textContent === "Accept");
	  listRun(2, "after");
	  first.click()`)
	b.last(`"decision":"before"`)
	b.run(`press(slot, "Accept")`)
	b.last(`"decision":"after"`)
}
