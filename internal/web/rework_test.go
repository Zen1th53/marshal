package web_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// Finished work is sent back, repaired and gone on with; its engine is the one
// that worked on it before unless another is chosen, and no name of it is sent.
func TestReworkOfARun(t *testing.T) {
	t.Parallel()
	type went struct {
		run, note string
		with      web.WorkWith
	}
	back, told, removed := make(chan went, 1), make(chan string, 1), make(chan string, 1)
	hold := make(chan web.WorkEvent)
	needs := newOutside().needs()
	needs.Work = web.WorkNeeds{
		DefaultFor: func(string) web.WorkWith { return web.WorkWith{Engine: "codex", Model: "gpt"} },
		Tasks:      func() ([]web.Task, error) { return []web.Task{{ID: "t1", Title: "Page"}}, nil },
		Runs: func() ([]web.Run, error) {
			return []web.Run{{ID: "r1", Task: web.Task{Title: "Greeting"}, Engine: "claude", Model: "opus", State: web.RunFinished, Into: "main", Conflict: []string{"a.go"}, TokensIn: 1200, Added: 4,
				Review: &web.Review{Findings: []web.WorkFinding{{Place: "a.go:3", Wrong: "It is not checked."}}}}}, nil
		},
		Accept: func(context.Context, string, string, string) (web.Delivery, error) {
			return web.Delivery{}, errors.New("a.go was changed in both.")
		},
		GoOn: func(_ context.Context, run, note string, with web.WorkWith) <-chan web.WorkEvent {
			back <- went{run, note, with}
			return hold
		},
		TellJob:    func(job, text string) error { told <- job + " " + text; return nil },
		RemoveTask: func(task string) error { removed <- task; return nil },
		Drift: func(context.Context, string) ([]web.Departure, bool, error) {
			return []web.Departure{{Place: "Store", Text: "It uses the shop."}}, true, nil
		},
		OwnIn: func(context.Context, string) ([]web.OwnChanges, error) {
			return []web.OwnChanges{{ID: "folder", Name: "Your folder"}}, nil
		},
		OwnDiff: func(_ context.Context, id string) (web.Diff, error) {
			return web.Diff{Files: []web.Changed{{Path: id + ".go"}}}, nil
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.work.usual.build.engine", "codex")
	p.shows("places.work.runs.0.tokensIn", 1200)
	p.shows("places.work.own.0.name", "Your folder")
	if d := p.json("GET", "/api/places/work?own=folder", nil); at(d, "diff.files.0.path") != "folder.go" {
		t.Errorf("the folder shows %v", d)
	}
	if d := p.json("GET", "/api/places/work?what=drift&run=r1", nil); at(d, "departures.0.place") != "Store" || d["compared"] != true {
		t.Errorf("the work departs %v", d)
	}
	p.says(p.do("work", "remove", fields{"id": "t1"}), "done")
	if got := <-removed; got != "t1" {
		t.Errorf("removed %s", got)
	}
	p.says(p.do("work", "accept", fields{"id": "r1"}), "refused", "changed in both")
	p.shows("places.work.runs.0.refused", "a.go was changed in both.")
	p.says(p.do("work", "goon", fields{"id": "r1", "repair": true, "findings": true, "text": "Be quick."}), "done")
	got := <-back
	if got.run != "r1" || got.with != (web.WorkWith{}) {
		t.Errorf("went back as %+v", got)
	}
	for _, words := range []string{"Be quick.", "- a.go:3: It is not checked.", "could not be merged into main: a.go was changed in both."} {
		if !strings.Contains(got.note, words) {
			t.Errorf("%q does not say %q", got.note, words)
		}
	}
	p.shows("places.work.jobs.0.engine", "claude")
	p.says(p.do("work", "goon", fields{"id": "r1"}), "refused", "already")
	hold <- web.WorkEvent{Kind: web.WorkToDo, Job: "r1", Steps: []web.WorkStep{{Title: "Test it", State: "started"}}}
	board := p.shows("places.work.jobs.0.todo.0.title", "Test it")
	p.says(p.do("work", "tell", fields{"id": at(board, "places.work.jobs.0.id"), "text": "Use tabs"}), "done")
	if got := <-told; got != "r1 Use tabs" {
		t.Errorf("told %s", got)
	}
	p.says(p.do("work", "stopall", nil), "done")
	close(hold)
	p.shows("places.work.jobs.0.state", "stopped")
	p.says(p.do("work", "stopall", nil), "refused", "Nothing runs")
}

func TestReworkButtons(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.can = Object.fromEntries("plan build review diff accept decline text goon tell change remove own reviewown drift".split(" ").map(x => [x, true]));
	  globalThis.run = (id, state, more) => ({id, title: id, engine: "claude", model: "opus", state, button: {}, started: "2026-01-02T09:00:00Z", ended: "2026-01-02T09:05:00Z", branch: "work/" + id, into: "main", ...more});
	  globalThis.job = (id, more) => ({id, kind: "build", title: id, run: id, state: "running", engine: "claude", model: "opus", text: "", steps: [], button: {}, started: "2026-01-02T09:00:00Z", tell: true, ...more});
	  globalThis.work = {ready: true, loaded: true, version: 1, can, functions: [], tasks: [{id: "t1", title: "Page", do: "Make it"}], own: [{id: "folder", name: "Your folder", about: "3 files"}],
	    runs: [run("Greeting", "finished", {yours: true, reviewed: true, findings: 1, effort: "high", tokensIn: 1200, tokensOut: 300, added: 4, removed: 2}), run("Clash", "finished", {yours: true, refused: "a.go was changed in both.", conflict: ["a.go"]}), run("Half", "stopped")],
	    jobs: [job("j1", {heard: "2026-01-02T09:50:00Z", todo: [{title: "Read", state: "done"}, {title: "Test it", state: "started"}]}), job("j2")]};
	  show({work})`)
	b.says(`slot.textContent`, "2k tokens", "+4 −2", "It could not be taken in: a.go was changed in both.", "1 of 2 · Test it", "It has given no sign for 10 min", "Your folder")
	b.run(`press(slot, "Send it back"); press(slot, "Send it back now")`)
	b.last(`"goon"`, `"id":"Greeting"`, `"findings":true`)
	b.run(`press(slot, "Let a worker repair it")`)
	b.last(`"goon"`, `"id":"Clash"`, `"repair":true`)
	b.run(`press(slot, "Go on")`)
	b.last(`"goon",{"id":"Half"}`)
	b.run(`slot.querySelector('[data-id="codex"]').click(); press(slot, "Go on with Codex, Gpt")`)
	b.last(`"id":"Half"`, `"engine":"codex"`)
	b.run(`press(slot, "Accept what is there")`)
	b.last(`"accept",{"id":"Half"}`)
	b.run(`press(slot, "Build it anew with Codex, Gpt")`)
	b.last(`"again"`, `"id":"Half"`)
	b.run(`press(slot, "Remove")`)
	b.last(`"remove",{"id":"t1"}`)
	b.run(`press(slot, "Tell it something"); const area = slot.querySelector(".ct-note textarea"); area.value = "Use tabs"; area.oninput(); show({work}); press(slot, "Send now")`)
	b.last(`"tell"`, `"id":"j1"`, `"text":"Use tabs"`)
	b.run(`press(slot, "Stop everything")`)
	b.last(`"stopall"`)
	b.run(`const box = slot.querySelector("textarea"); box.value = "Smaller tasks"; box.oninput(); press(slot, "Change the plan this way")`)
	b.last(`"change"`, `"text":"Smaller tasks"`)

	// One group alone, with its total.
	b.run(`slot.querySelector('[data-id="you"]').click(); timers()`)
	if got := b.says(`slot.querySelector(".ct-lanes").textContent`, "Greeting", "Clash"); strings.Contains(got, "Half") || strings.Contains(got, "Your folder") {
		t.Errorf("the other groups are still shown: %s", got)
	}
	b.says(`slot.querySelector('[data-id="you"]').textContent`, "Waits for you2")
	b.run(`answers["/api/places/work?what=drift"] = {status: "done", compared: true, departures: [{place: "Store", text: "It uses the shop.", unknown: false}]};
	  answers["/api/places/work?run="] = {status: "done", run: {id: "Greeting", task: {}}};
	  slot.querySelectorAll(".ct-toggle").find(n => n.textContent.includes("Greeting")).click()`)
	b.says(`slot.textContent`, "Against the accepted map", "It uses the shop.")
	b.calm()
}

func TestGoOnBeforeTheNextRefresh(t *testing.T) {
	t.Parallel()
	var finished atomic.Bool
	sent := make(chan string, 1)
	needs := newOutside().needs()
	needs.Work = web.WorkNeeds{
		Runs: func() ([]web.Run, error) {
			if !finished.Load() {
				return nil, nil
			}
			return []web.Run{{ID: "recent", Engine: "claude", State: web.RunFailed, Task: web.Task{Title: "Basket"}}}, nil
		},
		GoOn: func(_ context.Context, id, _ string, _ web.WorkWith) <-chan web.WorkEvent {
			sent <- id
			end := make(chan web.WorkEvent)
			close(end)
			return end
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.work.loaded", true)
	finished.Store(true)
	p.says(p.do("work", "goon", fields{"id": "recent"}), "done")
	p.waitFor("the finished run", func() bool { return len(sent) > 0 })
	if id := <-sent; id != "recent" {
		t.Fatal(id)
	}
}

func TestOneRebuild(t *testing.T) {
	needs := newOutside().needs()
	hold := make(chan web.WorkEvent)
	defer close(hold)
	needs.Work = web.WorkNeeds{
		DefaultFor: func(string) web.WorkWith { return web.WorkWith{Engine: "codex"} },
		Runs: func() ([]web.Run, error) {
			return []web.Run{{ID: "old", State: web.RunFailed, Task: web.Task{ID: "task", Title: "Shop"}}}, nil
		},
		Build: func(context.Context, web.Task, web.WorkWith) <-chan web.WorkEvent { return hold },
	}
	_, p := openWith(t, needs)
	p.shows("places.work.runs.0.id", "old")
	again := func() fields { return p.do("work", "again", fields{"id": "old"}) }
	p.says(again(), "done")
	p.says(again(), "refused", "already")
	p.shows("places.work.jobs.0.from", "old")
}
