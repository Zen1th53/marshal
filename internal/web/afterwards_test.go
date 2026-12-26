package web_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// place is where one of what waits stands in the list; -1 when it does not.
func (p *page) place(id string) int {
	all, _ := at(p.json("GET", "/api/board", nil), "waits").([]any)
	for i, w := range all {
		if at(w, "id") == id {
			return i
		}
	}
	return -1
}

// At a limit the figures from before it are old at once, and are read again while the
// question still stands there.
func TestFiguresAtALimit(t *testing.T) {
	t.Parallel()
	for name, met := range map[string]web.Event{
		"asked":  {Kind: web.Asked, Question: web.Question{ID: "q", Text: "The usage limit of your Claude account is reached. What should happen with your message?", Choices: []web.Choice{{ID: "s", Label: "Stop"}}}},
		"failed": {Kind: web.Failed, Second: true, Text: "The usage limit of your Claude account is reached.", Facts: web.Facts{Engine: "claude"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var hold kept[chan struct{}]
			began := time.Now()
			var used kept[float64]
			used.set(42)
			events, p := replying(t, func(needs *web.Needs) {
				needs.Limits.Limits = func(ctx context.Context) ([]web.Account, error) {
					read := began // the last reading is stamped before the limit too, but it shows it
					if wait := hold.get(); wait != nil {
						select {
						case <-wait:
						case <-ctx.Done():
						}
					}
					return []web.Account{{Engine: "claude", Name: "a", InUse: true, Read: read, Spans: []web.LimitSpan{{Name: "5h", Used: used.get(), Length: 5 * time.Hour}}}}, nil
				}
			})
			p.shows("limits.0.rows.0.percentLeft", 58)
			if board := p.shows("limits.0.stale", nil); at(board, "console.status.limits.stale") != false {
				t.Error("the figures are old before the limit")
			}
			answer := make(chan struct{})
			hold.set(answer)
			events <- met
			board := p.shows("limits.0.stale", true)
			if at(board, "limits.0.room.state") != "unknown" {
				t.Errorf("the account has %v", at(board, "limits.0.room"))
			}
			b := newBrowser(t)
			b.module("made", "console-health-adapter.js")
			b.run(`globalThis.slot = document.createElement("div"); document.body.append(slot);
			  made.mountConsoleHealth(slot, "limits", {press() {}}).update(` + p.text("/api/board") + `, Date.now())`)
			if got := b.says(`slot.textContent`, "Old reading"); strings.Contains(got, "has room") || strings.Contains(got, "Has room") {
				t.Errorf("Limits says %s", got)
			}
			if at(board, "console.status.limits.stale") != true {
				t.Errorf("the status line says %v", at(board, "console.status.limits"))
			}
			used.set(100)
			close(answer)
			board = p.shows("limits.0.rows.0.percentLeft", 0)
			if at(board, "limits.0.stale") != nil {
				t.Error("the new figures are called old")
			}
			close(events)
		})
	}
}

// The first page says which reply was cut off, also when it is only that of the second.
func TestTheFirstPageNamesTheSecondThatWasCutOff(t *testing.T) {
	t.Parallel()
	c := &cutOff{turn: web.Turn{ID: "t1", Text: "Build it", Engine: "claude", State: web.TurnFinished, Who: web.Both, Reply: []web.Part{{Text: "Built."}},
		Second: &web.Turn{Engine: "codex", Model: "gpt", State: web.TurnStopped, CutOff: true, EndedByMarshal: true}}}
	needs := c.needs()
	needs.Conversation.Conversations = func() ([]web.Summary, error) { return []web.Summary{{ID: "kept-1", Title: "Build it"}}, nil }
	needs.Conversation.Two = (&pairs{}).needs().Conversation.Two
	_, p := openWith(t, needs)
	board := p.shows("waits.0.id", "kept-1")
	if got, _ := at(board, "waits.0.text").(string); !strings.Contains(got, "the reply of the second model") {
		t.Errorf("it waits with %q", got)
	}
	c.set(func() {
		c.turn.Second = nil
		c.turn.CutOff, c.turn.EndedByMarshal, c.turn.State = true, true, web.TurnStopped
	})
	_, p = openWith(t, needs)
	p.shows("waits.0.text", "Marshal was closed before the reply was done. What should happen with your message?")
}

// A worker that the end of Marshal cut off stands first until somebody goes on with it.
func TestAWorkerThatWasCutOffWaits(t *testing.T) {
	t.Parallel()
	var runs kept[[]web.Run]
	now := time.Now()
	cut := web.Run{ID: "r1", Task: web.Task{Title: "Page"}, Engine: "codex", State: web.RunStopped, Why: "Marshal was closed while this worker was running.", Started: now.Add(-time.Hour), Ended: now.Add(-time.Minute)}
	byHand, long, built := cut, cut, web.Run{ID: "r4", Task: web.Task{Title: "Shop"}, State: web.RunFinished, Started: now}
	byHand.ID, byHand.Why, byHand.Task.Title = "r2", "You stopped it.", "Other"
	long.ID, long.Ended, long.Task.Title = "r3", now.Add(-30*24*time.Hour), "Old"
	runs.set([]web.Run{built, cut, byHand, long})
	needs := newOutside().needs()
	needs.Work = web.WorkNeeds{Runs: func() ([]web.Run, error) { return runs.get(), nil },
		Accept: func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }}
	_, p := openWith(t, needs)
	board := p.shows("waits.0.id", "r1")
	if got, _ := at(board, "waits.0.text").(string); !strings.Contains(got, "Marshal was closed") || p.place("r4") != 1 || p.place("r2") != -1 || p.place("r3") != -1 {
		t.Errorf("what waits is %v", at(board, "waits"))
	}
	next := cut
	next.ID, next.State, next.Started = "r5", web.RunRunning, now
	runs.set([]web.Run{next, built, cut})
	p.waitFor("the worker to go on", func() bool { return p.place("r1") == -1 })
	// The work itself can say it, in whatever words.
	cut.Why, cut.CutOff = "It ended.", true
	runs.set([]web.Run{cut})
	p.waitFor("the worker that was cut off", func() bool { return p.place("r1") == 0 })

	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.module("nav", "console-nav.js")
	b.run(`globalThis.work = {ready: true, loaded: true, version: 1, can: {goon: true, decline: true}, functions: [], tasks: [], own: [], jobs: [],
	  runs: [{id: "r", title: "Page", engine: "claude", state: "stopped", cut: true, branch: "work/r", why: "Marshal was closed while this worker was running.", button: {}, started: "2026-01-02T09:00:00Z"}]}; show({work})`)
	b.says(`slot.textContent`, "1 worker was cut off", "Waits for you", "Cut off", "Marshal was closed while", "Go on")
	b.says(`nav.marks({places: {work}}).tasks.words`, "1 worker was cut off")
	b.run(`press(slot, "Decline")`)
	b.last(`"decline",{"id":"r"}`)
	// One that never began has nothing to go on with.
	b.run(`show({work: {...work, version: 2, can: {goon: true, build: true}, runs: [{...work.runs[0], branch: ""}]}})`)
	if got := b.says(`slot.textContent`, "Build it anew"); strings.Contains(got, "Go on") {
		t.Errorf("a worker that never began is gone on with: %s", got)
	}
	b.calm()
}

// Work whose repair was declined counts again, and the tries that came to nothing
// stand with the last one.
func TestOneTaskStandsOnce(t *testing.T) {
	t.Parallel()
	now := time.Now()
	task := web.Task{Title: "Page", Do: "Make it"}
	needs := newOutside().needs()
	needs.Work = web.WorkNeeds{Runs: func() ([]web.Run, error) {
		return []web.Run{
			{ID: "c2", Task: web.Task{Title: "Repaired"}, State: web.RunDeclined, Started: now},
			{ID: "c1", Task: web.Task{Title: "Clash"}, State: web.RunFinished, Next: "c2", Started: now.Add(-time.Hour)},
			{ID: "a3", Task: task, State: web.RunFailed, Limit: &web.WorkLimit{}, Started: now},
			{ID: "a2", Task: task, State: web.RunFailed, Why: "No.", Started: now.Add(-time.Minute)},
			{ID: "a1", Task: task, State: web.RunFailed, Files: 2, Started: now.Add(-time.Hour)},
			{ID: "d3", Task: web.Task{Title: "Bill"}, State: web.RunFinished, Started: now},
			{ID: "d2", Task: web.Task{Title: "Bill, again"}, State: web.RunDeclined, Started: now.Add(-time.Minute)},
			{ID: "d1", Task: web.Task{Title: "Bill"}, State: web.RunFinished, Next: "d3", Started: now.Add(-time.Hour)},
			{ID: "e3", Task: web.Task{Title: "Menu"}, State: web.RunFinished, Started: now},
			{ID: "e2", Task: web.Task{Title: "Menu 2"}, State: web.RunFailed, Next: "e3", Files: 1, Started: now.Add(-time.Minute)},
			{ID: "e1", Task: web.Task{Title: "Menu 1"}, State: web.RunStopped, Next: "e2", Files: 1, Started: now.Add(-time.Hour)}}, nil
	}, GoOn: func(context.Context, string, string, web.WorkWith) <-chan web.WorkEvent { return nil }}
	_, p := openWith(t, needs)
	p.shows("places.work.loaded", true)
	board := p.json("GET", "/api/board", nil)
	row := func(id string) any {
		for _, r := range at(board, "places.work.runs").([]any) {
			if at(r, "id") == id {
				return r
			}
		}
		return nil
	}
	if one := row("c1"); at(one, "yours") != true {
		t.Errorf("the work whose repair was declined is %v", one)
	}
	if at(row("a2"), "later") != "a3" || at(row("a1"), "later") != "" || at(row("a3"), "held") != true {
		t.Errorf("the tries are %v, %v and %v", row("a1"), row("a2"), row("a3"))
	}

	if at(row("d1"), "yours") != false {
		t.Errorf("what a later worker took over is %v", row("d1"))
	}
	if at(row("e1"), "later") != "e3" || at(row("e2"), "later") != "e3" {
		t.Errorf("the tries that went on are %v and %v", row("e1"), row("e2"))
	}

	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.run = (id, state, more) => ({id, title: "Page", engine: "claude", state, button: {}, started: "2026-01-02T09:00:00Z", into: "main", ...more});
	  answers["/api/places/work?run="] = {status: "done", run: {id: "a3", task: {}}};
	  show({work: {ready: true, loaded: true, version: 1, can: {goon: true, accept: true, build: true}, functions: [], tasks: [], own: [], jobs: [],
	    runs: [run("a3", "failed", {held: true, limit: {engine: "claude", until: "2026-01-02T09:30:00Z"}, why: "The usage limit is reached. It is free again at 02:36."}), run("a2", "failed", {later: "a3", why: "No room."}), run("c1", "finished", {title: "Clash", yours: true, next: "c2"}), run("c2", "declined", {title: "Repaired"})]}});
	  page.open("a2")`)
	got := b.says(`slot.textContent`, "1 earlier try", "Tries before this one", "No room.", "That limit is over.", "Ready for you", "“Repaired”, but that was declined. This one counts again.", "Accept into main")
	if strings.Contains(got, "02:36") || strings.Count(got, "Page") != 1 {
		t.Errorf("the tasks are %s", got)
	}
	b.calm()
}

// A worker is only offered where it can help.
func TestOnlyWhatAWorkerCanRepair(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.draw = refused => show({work: {ready: true, loaded: true, version: 1, can: {goon: true, accept: true}, functions: [], tasks: [], own: [], jobs: [],
	    runs: [{id: "r", title: "Page", engine: "claude", state: "finished", yours: true, button: {}, started: "2026-01-02T09:00:00Z", into: "main", refused}]}});
	  draw("You changed a.go yourself.")`)
	if got := b.says(`slot.textContent`, "You changed a.go yourself. No worker can settle this. Settle it, then accept the work again.", "Accept into main"); strings.Contains(got, "Let a worker") {
		t.Errorf("a worker is offered: %s", got)
	}
	b.says(`[...slot.querySelectorAll(".first")].map(n => n.textContent).join()`, "Accept into main")
	b.run(`draw("Your changes are in no commit. No worker can repair that.")`)
	if got := b.says(`slot.textContent`, "No worker can repair that."); strings.Contains(got, "Settle it") {
		t.Errorf("it is said twice: %s", got)
	}
	b.run(`draw("Nothing was merged. The conflicts are not solved: there are still conflict marks in a.go."); press(slot, "Let a worker repair it")`)
	b.last(`"repair":true`)
	b.calm()
}

// A design opens where the user is, and becomes a plan by one press.
func TestADesignIsShown(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.order = "A shop with prices, and everything that belongs to it.";
	  globalThis.draw = (state, more) => show({work: {ready: true, loaded: true, version: 1, can: {plan: true, design: true}, functions: [], tasks: [], own: [], runs: [],
	    goal: {orders: ["A shop"], design: state === "done" ? "One page for each thing." : ""}, jobs: [{id: "d", kind: "design", title: "A shop", order, state, text: "Let me think.", steps: [], button: {}, engine: "claude", started: "2026-01-02T09:00:00Z"}, ...(more || [])]}});
	  draw("running"); draw("done")`)
	b.says(`slot.textContent`, "The design is written.", "One page for each thing.")
	b.run(`press(slot, "Make a plan from it")`)
	b.last(`"plan"`, `everything that belongs to it.`)
	b.run(`draw("done", [{id: "p", kind: "plan", title: "A shop", state: "running", text: "", steps: [], button: {}, engine: "claude", started: "2026-01-02T09:30:00Z"}]); timers()`)
	if got := b.says(`slot.textContent`, "One page for each thing."); strings.Contains(got, "Make a plan from it") {
		t.Errorf("the plan is offered again: %s", got)
	}
	// One that is of no goal here stands in its own row.
	b.run(`show({work: {ready: true, loaded: true, version: 2, can: {}, functions: [], tasks: [], own: [], runs: [], jobs: [{id: "e", kind: "design", title: "A bar", state: "done", design: "One counter.", text: "", steps: [], button: {}, engine: "claude", started: "2026-01-02T09:00:00Z"}]}})`)
	b.says(`slot.textContent`, "The design is written.", "One counter.")
	b.calm()
}

// A second that changed something and was stopped is not sent the message again, and what
// waits longest to be seen, a memory, stands before the work that is done.
func TestTheSecondThatChangedSomething(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	needs := o.needs()
	needs.Memory.Waiting = func() ([]web.Candidate, error) {
		return []web.Candidate{{Memory: web.Memory{ID: "m1", Changed: time.Now().Add(-time.Hour)}}, {Memory: web.Memory{ID: "m2", Changed: time.Now()}}}, nil
	}
	needs.Work = web.WorkNeeds{Runs: func() ([]web.Run, error) {
		return []web.Run{{ID: "r1", Task: web.Task{Title: "Page"}, State: web.RunFinished}}, nil
	}, Accept: func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }}
	_, p := openWith(t, needs)
	p.shows("conversation.facts.can.two", true)
	p.waitFor("what waits", func() bool { return p.place("m2") == 0 && p.place("m1") == 1 && p.place("r1") == 2 })
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	p.sendTo(o, "Look at it")
	o.say(web.Event{Kind: web.ActivityStep, Second: true, Activity: web.Activity{ID: "a", Title: "Change a.go", State: web.ActivityDone}},
		web.Event{Kind: web.Failed, Second: true, Text: "Marshal stopped its reply."}, web.Event{Kind: web.Failed, Text: "It broke"})
	o.end()
	board := p.shows("thread.turns.0.state", "failed")
	if got := at(board, "thread.turns.0.second.advice"); got != "Marshal stopped its reply." {
		t.Errorf("the second says %v", got)
	}
	if got := at(board, "thread.turns.0.advice"); got != "It broke. Send your message again." {
		t.Errorf("the lead says %v", got)
	}
}

// Where no engine can only read, the window says so instead of offering a second model, and
// nothing is sent to one that was chosen before.
func TestNoEngineCanBeTheSecond(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	needs := o.needs()
	var fits kept[bool]
	needs.Conversation.Two.Advising = func(string) web.Advising {
		return web.Advising{Possible: fits.get(), Text: "It cannot only read, so it cannot advise."}
	}
	_, p := openWith(t, needs)
	p.shows("conversation.facts.adds.says", "It cannot only read, so it cannot advise.")
	b, _ := drawn(t, p)
	b.run(`document.querySelector(".cp-pick-model").click()`)
	b.says(`document.querySelector(".cp-adding").textContent`, "It cannot only read, so it cannot advise.")
	b.says(`String([document.querySelector(".cp-adding").hidden, document.querySelector(".cp-add").hidden])`, "false,true")
	b.calm()

	fits.set(true)
	_, p = openWith(t, needs)
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	fits.set(false)
	p.shows("settings.engines.codex.unfit", true)
	p.says(p.press(fields{"action": "send", "text": "Look"}), "refused", "cannot only read", "Remove the second model")
}

// A limit is no fault to report, and what is told in public is written first.
func TestALimitIsNoFaultAndWordsComeFirst(t *testing.T) {
	t.Parallel()
	events, p := replying(t, nil)
	events <- web.Event{Kind: web.Failed, Text: "It is used up", Limited: true}
	close(events)
	p.shows("thread.turns.0.limited", true)
	b, _ := drawn(t, p)
	if got := b.says(`document.querySelector("#console-thread").textContent`, "It is used up"); strings.Contains(got, "Report this") {
		t.Errorf("a limit is to be reported: %s", got)
	}
	b.calm()

	b = newBrowser(t)
	b.section("report", "console-report.js")
	b.module("names", "console-engines.js")
	b.run(`replies.prepare = {status: "done", report: {id: "r", fields: [], issue: "https://example.org/new"}};
	  show({install: {version: "1", checks: [], can: {report: true}, sent: [{at: "2026-01-02T09:05:00Z", about: "It broke", file: "a.txt"}]}});
	  press(slot, "Show the report")`)
	b.says(`slot.textContent`, "Tell it in public", "told in public when you have written")
	if got := b.says(`slot.querySelectorAll("a").length + "!"`); got != "0!" {
		t.Errorf("it leads out without words: %s", got)
	}
	b.says(`slot.textContent`, ":05")
	b.says(`names.modelName("Played Large") + "|" + names.modelName("claude-opus-5-6")`, "Played Large|Opus 5.6")
	b.calm()
}
