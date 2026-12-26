package web_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// Work that a limit stopped goes on after its end; its steps say how long they took
// and what of their output is missing, and a question says why it is asked.
func TestWorkAfterALimit(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	until := time.Now().Add(time.Hour).Truncate(time.Second)
	began, events := make(chan time.Time, 1), make(chan web.WorkEvent)
	needs.Work = web.WorkNeeds{
		Runs: func() ([]web.Run, error) {
			return []web.Run{{ID: "r1", Task: web.Task{Title: "Page"}, Engine: "codex", State: "failed", Limit: &web.WorkLimit{Until: until}},
				{ID: "r2", Task: web.Task{Title: "Shop"}, Engine: "codex", State: "failed", Limit: &web.WorkLimit{}}}, nil
		},
		GoOnAfter: func(_ context.Context, run, _ string, with web.WorkWith, at time.Time) <-chan web.WorkEvent {
			if run != "r1" || with != (web.WorkWith{}) {
				t.Errorf("%s goes on with %+v", run, with)
			}
			began <- at
			return events
		},
	}
	_, p := openWith(t, needs)
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.shows("places.work.runs.0.limit.engine", "codex")
	p.says(p.do("work", "goonafter", fields{"id": "r2"}), "refused", "not known")
	p.says(p.do("work", "goonafter", fields{"id": "r1"}), "done")
	if at := <-began; !at.After(until) || at.After(until.Add(time.Minute)) {
		t.Errorf("it begins at %s, the limit is over at %s", at, until)
	}
	events <- web.WorkEvent{Kind: web.WorkActivityStep, Activity: web.WorkActivity{ID: "a", Title: "make", State: "done", Output: "ok", Cut: true, Took: 90 * time.Second}}
	board := p.shows("places.work.jobs.0.steps.0.cut", true)
	if at(board, "places.work.jobs.0.steps.0.tookMs") != 90000.0 {
		t.Errorf("the step is %v", at(board, "places.work.jobs.0.steps.0"))
	}
	events <- web.WorkEvent{Kind: web.WorkAsked, Question: web.WorkQuestion{ID: "q", Text: "Run it?", Reason: "It is needed.", Choices: []web.WorkChoice{{ID: "y", Label: "Yes"}}}}
	p.shows("places.work.jobs.0.question.reason", "It is needed.")
	close(events)
}

// Another account of the same engine goes on with one press. Only one that was offered for
// this work is taken, and the engine and its model stay.
func TestAnotherAccountGoesOn(t *testing.T) {
	t.Parallel()
	t.Run("limit", func(t *testing.T) { anotherAccount(t, false) })
	t.Run("missing account", func(t *testing.T) { anotherAccount(t, true) })
}

func anotherAccount(t *testing.T, missing bool) {
	needs := newOutside().needs()
	var limit *web.WorkLimit
	path := "places.work.runs.0.accounts.0.name"
	if !missing {
		limit = &web.WorkLimit{Until: time.Now().Add(time.Hour)}
		path = "places.work.runs.0.limit.accounts.0.name"
	}
	went, events := make(chan web.WorkWith, 1), make(chan web.WorkEvent)
	needs.Work = web.WorkNeeds{
		Runs: func() ([]web.Run, error) {
			return []web.Run{{ID: "r1", Task: web.Task{Title: "Page"}, Engine: "codex", Model: "gpt", State: "failed", Limit: limit, AccountGone: missing,
				Accounts: []web.WorkAccount{{ID: "second", Name: "~/.codex-2"}}}}, nil
		},
		GoOn: func(_ context.Context, _, _ string, with web.WorkWith) <-chan web.WorkEvent {
			went <- with
			return events
		},
	}
	_, p := openWith(t, needs)
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	board := p.shows(path, "~/.codex-2")
	if missing {
		p.shows("waits.0.text", "The chosen account is no longer available. Choose how this work goes on.")
	}
	p.says(p.do("work", "goon", fields{"id": "r1", "account": "third"}), "refused", "Choose another one")
	p.says(p.do("work", "goon", fields{"id": "r1", "account": "second"}), "done")
	if with := <-went; with != (web.WorkWith{Account: "second"}) {
		t.Errorf("it goes on with %+v", with)
	}
	p.shows("places.work.jobs.0.model", "gpt")
	close(events)

	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	said, _ := json.Marshal(at(board, "places.work"))
	b.run(`show({work: ` + string(said) + `}); press(slot, "Go on now with Codex, .codex-2")`)
	b.last(`"goon",{"id":"r1","account":"second"}`)
	b.calm()
}

// What a step of a worker changed in files stands under it, also when a later sign of the
// step does not say it again, and once when the output only repeats it.
func TestWhatAStepChanged(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	events, change := make(chan web.WorkEvent), "a.go\n  package a\n- old := 1\n+ now := 2"
	step := func(a web.WorkActivity) web.WorkEvent {
		return web.WorkEvent{Kind: web.WorkActivityStep, Job: "r1", Activity: a}
	}
	needs.Work = web.WorkNeeds{
		Build: func(context.Context, web.Task, web.WorkWith) <-chan web.WorkEvent { return events },
		Steps: func(string) ([]web.WorkEvent, error) {
			return []web.WorkEvent{step(web.WorkActivity{ID: "1", Title: "Change a.go", State: "started", Output: change}), step(web.WorkActivity{ID: "1", State: "done", Change: change}), step(web.WorkActivity{ID: "1", State: "done", Took: time.Second})}, nil
		},
	}
	_, p := openWith(t, needs)
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.says(p.do("work", "build", fields{"text": "A page"}), "done")
	events <- step(web.WorkActivity{ID: "1", Title: "Change a.go", State: "done", Output: change, Change: change})
	events <- step(web.WorkActivity{ID: "1", State: "done", Took: time.Second})
	events <- step(web.WorkActivity{ID: "2", Title: "Change b.go", State: "done", Change: "b.go\n" + strings.Repeat("+ line\n", 2000)})
	board := p.shows("places.work.jobs.0.steps.1.title", "Change b.go")
	if one := at(board, "places.work.jobs.0.steps.0").(map[string]any); one["change"] != change || one["output"] != "" {
		t.Errorf("the step is %v", one)
	}
	long, _ := at(board, "places.work.jobs.0.steps.1.change").(string)
	if kept := strings.Count(long, "+ line\n"); len(long) > 4100 || !strings.HasSuffix(long, fmt.Sprintf("… and %d more lines", 2000-kept)) {
		t.Errorf("%d lines stay of a long one, and it ends with %q", kept, long[max(0, len(long)-40):])
	}
	later := p.json("GET", "/api/places/work?what=steps&run=r1", nil)
	if one := at(later, "steps.0").(map[string]any); one["change"] != change || one["output"] != "" || one["title"] != "Change a.go" || at(later, "steps.1") != nil {
		t.Errorf("later the steps are %v", at(later, "steps"))
	}
	close(events)

	b := newBrowser(t)
	b.script("console-ask.js")
	b.section("tasks", "console-tasks.js")
	said, _ := json.Marshal(at(board, "places.work.jobs"))
	b.run(`show({work: {ready: true, loaded: true, version: 1, can: {}, functions: [], tasks: [], own: [], runs: [], jobs: ` + string(said) + `}}); slot.querySelector(".ct-toggle").click()`)
	b.says(`slot.querySelector(".ct-steps details").textContent`, "What it changed", "a.go", "old := 1", "now := 2")
	b.says(`[...slot.querySelectorAll(".cd-del")].map(x => x.getAttribute("data-s") + x.textContent).join()`, "−old := 1")
	b.calm()
}

func TestLimitButtons(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.run = (id, limit) => ({id, title: id, engine: "claude", model: "opus", state: "failed", button: {}, started: "2026-01-02T09:00:00Z", ended: "2026-01-02T09:05:00Z", limit});
	  globalThis.work = more => ({ready: true, loaded: true, version: 1, can: {goon: true, goonafter: true}, functions: [], tasks: [], own: [], jobs: [], runs: [], ...more});
	  show({work: work({runs: [run("Held", {engine: "claude", model: true, until: "2026-01-02T12:00:00Z"})]})}); press(slot, "Go on now with Haiku")`)
	b.last(`"goon"`, `"id":"Held"`, `"engine":"claude"`, `"model":"haiku"`)
	b.run(`press(slot, "Go on now with Codex, Gpt")`)
	b.last(`"goon"`, `"id":"Held"`, `"engine":"codex"`)
	b.run(`[...slot.querySelectorAll("button")].find(x => /^Wait until .*\d\d:00.*, then go on$/.test(x.textContent)).click()`)
	b.last(`"goonafter",{"id":"Held"}`)
	b.run(`show({work: work({runs: [run("Over", {engine: "claude", model: false, until: "2026-01-02T09:30:00Z"})]})}); press(slot, "Go on")`)
	b.last(`"goon",{"id":"Over"}`)
	if got := b.says(`[...slot.querySelectorAll(".ct-row")].find(x => x.textContent.startsWith("Over")).textContent`, "Go on"); strings.Contains(got, "Wait until") {
		t.Error("it waits for a limit that is over:", got)
	}
	b.run(`show({work: work({jobs: [{id: "j", kind: "build", title: "Page", state: "running", engine: "claude", text: "", button: {}, started: "2026-01-02T09:00:00Z", question: {id: "q", text: "Run it?", reason: "It is needed.", choices: [{id: "y", label: "Yes"}]},
	  steps: [{title: "make", state: "done", output: "ok", cut: true, tookMs: 90000}, {title: "big", state: "done", output: "", cut: true, tookMs: 0}]}]})})`)
	b.says(`slot.textContent`, "The engine says: It is needed.")
	b.run(`slot.querySelector(".ct-toggle").click()`)
	b.says(`slot.textContent`, "make · 1 min", "The beginning is missing.", "nothing of it was kept")
	b.calm()
}

// A step that the user refused while the map is drawn did not go wrong; a later one did.
func TestNoWhileTheMapIsDrawn(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	events := make(chan web.MapEvent)
	needs.Map = web.MapNeeds{
		Show:       func(web.MapLook) (web.Drawing, error) { return web.Drawing{}, web.ErrNoMap },
		CreateWith: func(context.Context, string, web.MapBuilder) <-chan web.MapEvent { return events },
		Answer:     func(string, string) error { return nil },
	}
	_, p := openWith(t, needs)
	p.shows("places.map.state", "none")
	p.says(p.do("map", "create", nil), "done")
	step := func(id, state string) {
		events <- web.MapEvent{Kind: web.MapActivityStep, Activity: web.MapActivity{ID: id, Title: "Run " + id, State: state}}
	}
	step("a", "started")
	events <- web.MapEvent{Kind: web.MapAsked, Question: web.MapQuestion{ID: "q", Text: "Run a?", Choices: []web.MapChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
	board := p.shows("places.map.drawing.question.text", "Run a?")
	p.says(p.do("map", "answer", fields{"question": at(board, "places.map.drawing.question.id"), "choice": "n"}), "done")
	step("a", "failed")
	p.shows("places.map.drawing.steps.0.state", "declined")
	step("b", "started")
	step("b", "failed")
	p.shows("places.map.drawing.steps.1.state", "failed")
	close(events)
}
