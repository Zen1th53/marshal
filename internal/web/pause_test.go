package web_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// A worker is held and let go on, an ended one is spoken to in its own session, and what
// is reviewed in another window is not reviewed twice.
func TestAWorkerIsHeld(t *testing.T) {
	t.Parallel()
	var runs kept[[]web.Run]
	now := time.Now()
	hold := func(on bool) {
		runs.set([]web.Run{{ID: "r1", Task: web.Task{Title: "Page"}, Engine: "claude", State: web.RunRunning, Paused: on, Started: now},
			{ID: "r2", Task: web.Task{Title: "Shop"}, Engine: "codex", State: web.RunFinished, Reopens: true, Reviewing: true, Started: now.Add(-time.Hour)}})
	}
	hold(false)
	did, events := make(chan string, 4), make(chan web.WorkEvent, 1)
	events <- web.WorkEvent{Kind: web.WorkTextPiece, Job: "r1", Text: "I begin."}
	needs := newOutside().needs()
	needs.Work = web.WorkNeeds{
		Runs:  func() ([]web.Run, error) { return runs.get(), nil },
		Tasks: func() ([]web.Task, error) { return []web.Task{{ID: "t1", Title: "Bill", Claimed: true}}, nil },
		Watch: func(context.Context, string) (<-chan web.WorkEvent, bool) { return events, true },
		Pause: func(run string, on bool) error { hold(on); did <- fmt.Sprint(run, " ", on); return nil },
		PauseAll: func(on bool) int {
			if !on {
				return 0
			}
			hold(on)
			return 1
		},
		Reopen: func(_ context.Context, run, note string) <-chan web.WorkEvent {
			did <- run + " " + note
			return events
		},
		Review: func(context.Context, string, web.WorkWith) <-chan web.WorkEvent { return events },
		Advice: func() (web.WorkAdvice, error) {
			return web.WorkAdvice{Engine: "codex", EngineWhy: "4 of 5 were accepted."}, nil
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.work.jobs.0.text", "I begin.")
	p.shows("places.work.advice.engine", "codex")
	p.shows("places.work.tasks.0.claimed", true)
	p.says(p.do("work", "pause", fields{"id": "r1", "on": true}), "done")
	if got := <-did; got != "r1 true" {
		t.Errorf("held: %s", got)
	}
	// It has begun, and still nobody works at it now.
	p.shows("places.work.jobs.0.waits", "You have paused it. It goes on when you say so.")
	p.says(p.do("work", "pause", fields{"id": "r1", "on": false}), "done")
	<-did
	p.shows("places.work.jobs.0.waits", nil)
	p.says(p.do("work", "pauseall", fields{"on": true}), "done")
	p.shows("places.work.runs.0.paused", true)
	p.says(p.do("work", "pauseall", fields{"on": false}), "refused", "no worker left")
	p.says(p.do("work", "review", fields{"id": "r2", "engine": "claude"}), "refused", "being reviewed already")
	p.says(p.do("work", "reopen", fields{"id": "r2", "text": " "}), "refused", "Write first")
	p.says(p.do("work", "reopen", fields{"id": "r2", "text": "Why the shop?"}), "done")
	if got := <-did; got != "r2 Why the shop?" {
		t.Errorf("said: %s", got)
	}
	close(events)
}

func TestTheButtonsOfAHeldWorker(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.run = (id, state, more) => ({id, title: id, engine: "claude", state, button: {}, started: "2026-01-02T09:00:00Z", ...more});
	  globalThis.job = (id, more) => ({id: "j-" + id, kind: "build", title: id, run: id, state: "running", engine: "claude", text: "", steps: [], button: {}, started: "2026-01-02T09:00:00Z", ...more});
	  globalThis.work = {ready: true, loaded: true, version: 1, can: {build: true, review: true, pause: true, pauseall: true, reopen: true}, functions: [], own: [], tasks: [{id: "t", title: "Bill", do: "Write it", claimed: true}],
	    advice: {engine: "codex", engineWhy: "4 of 5 were accepted.", minutes: 45, minutesWhy: "The longest took 40."},
	    runs: [run("Page", "running", {paused: true}), run("Shop", "running"), run("Menu", "stopped", {reopens: true, reviewing: true, branch: "work/m"})],
	    jobs: [job("Page", {waits: "You have paused it."}), job("Shop")]}; show({work})`)
	b.says(`slot.textContent`, "1 job runs · 1 worker is paused", "Paused", "You have paused it.", "Marshal does it itself", "Let a worker build it", "Reviewing…", "Codex · 45 minutes for a worker", "4 of 5 were accepted.")
	b.run(`view.offline = true; show({work})`)
	if got := b.says(`slot.textContent`, "Showing the last known state.", "Status unknown"); strings.Contains(got, "job runs") {
		t.Error("the disconnected page still reports a running job")
	}
	b.run(`view.offline = false; show({work}); press(slot, "Let it go on")`)
	b.last(`"pause",{"id":"Page","on":false}`)
	b.run(`press(slot, "Pause")`)
	b.last(`"pause",{"id":"Shop","on":true}`)
	b.run(`press(slot, "Pause all workers")`)
	b.last(`"pauseall",{"on":true}`)
	b.run(`show({work: {...work, version: 2, runs: work.runs.map(r => r.state === "running" ? {...r, paused: true} : r), jobs: work.jobs.map(j => ({...j, waits: "You have paused it."}))}}); press(slot, "Let all go on")`)
	b.last(`"pauseall",{"on":false}`)
	b.run(`press(slot, "Say something to this worker"); const area = slot.querySelector(".ct-note textarea"); area.value = "Why?"; area.oninput(); press(slot, "Send now")`)
	b.last(`"reopen",{"id":"Menu","text":"Why?"}`)
	b.run(`press(slot, "Choose Codex")`)
	if got := b.says(`slot.textContent`, "What earlier workers suggest"); strings.Contains(got, "Choose Codex") {
		t.Errorf("what is chosen is offered: %s", got)
	}
	b.calm()
}
