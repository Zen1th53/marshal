package web_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// kept is what another window has changed.
type kept[T any] struct {
	mu sync.Mutex
	v  T
}

func (k *kept[T]) set(v T) { k.mu.Lock(); defer k.mu.Unlock(); k.v = v }
func (k *kept[T]) get() T  { k.mu.Lock(); defer k.mu.Unlock(); return k.v }

// The page hears of what another window did with a memory, a copy, a result, the
// plan and the map, without a press.
func TestTheOtherWindowIsHeard(t *testing.T) {
	t.Parallel()
	var waiting kept[[]web.Candidate]
	var copies kept[[]web.ProjectCopy]
	var runs kept[[]web.Run]
	var tasks kept[[]web.Task]
	var drawn kept[web.Drawing]
	needs := newOutside().needs()
	needs.Memory.Waiting = func() ([]web.Candidate, error) { return waiting.get(), nil }
	var reports kept[[]web.SentReport]
	needs.Install.Sent = func(context.Context) ([]web.SentReport, error) { return reports.get(), nil }
	// How an engine stands costs a question to it: the other window tells when to ask.
	var account kept[string]
	var left kept[float64]
	told := make(chan struct{})
	needs.Team.Engines = func(context.Context) ([]web.TeamEngine, error) {
		return []web.TeamEngine{{ID: "claude", Installed: web.Yes, SignedIn: web.Yes, Account: account.get()}}, nil
	}
	needs.Team.Changed = func(context.Context) <-chan struct{} { return told }
	needs.Limits.Limits = func(context.Context) ([]web.Account, error) {
		return []web.Account{{Engine: "claude", Name: "a", Spans: []web.LimitSpan{{Name: "5h", Used: left.get()}}}}, nil
	}
	needs.Copies.List = func() ([]web.ProjectCopy, int, error) { return copies.get(), 0, nil }
	needs.Work = web.WorkNeeds{
		Runs:    func() ([]web.Run, error) { return runs.get(), nil },
		Tasks:   func() ([]web.Task, error) { return tasks.get(), nil },
		Decline: func(context.Context, string, string) (web.Delivery, error) { return web.Delivery{}, nil },
	}
	needs.Map.Show = func(web.MapLook) (web.Drawing, error) { return drawn.get(), nil }
	needs.Map.Accept = func(int, string) error { return nil }
	one := web.Run{ID: "r1", Task: web.Task{Title: "Page"}, State: web.RunFinished}
	runs.set([]web.Run{one})
	drawn.set(web.Drawing{Revision: 1, Digest: "a"})
	_, p := openWith(t, needs)
	p.shows("places.work.runs.0.yours", true)
	p.shows("places.copies.loaded", true)
	p.shows("places.map.state", "map")

	waiting.set([]web.Candidate{{Memory: web.Memory{ID: "m1", Title: "The port"}}})
	copies.set([]web.ProjectCopy{{ID: "c1", Made: time.Now(), Name: "shop"}})
	one.State = web.RunDeclined
	runs.set([]web.Run{one})
	tasks.set([]web.Task{{ID: "t1", Title: "Prices"}})
	reports.set([]web.SentReport{{At: time.Now(), Sent: true, About: "It stopped"}})
	p.shows("places.install.sent.0.about", "It stopped")
	p.shows("workers.0.leftPct", 100)
	account.set("b…@example.org")
	left.set(40)
	told <- struct{}{}
	p.shows("workers.0.leftPct", 60)
	p.waitFor("the sign-in of the other window", func() bool { return strings.Contains(p.text("/api/board"), "b…@example.org") })
	p.shows("places.memory.waiting.0.id", "m1")
	p.shows("places.copies.copies.0.id", "c1")
	p.shows("places.work.runs.0.yours", false)
	p.shows("places.work.tasks.0.title", "Prices")
	waits := func() string {
		text := ""
		for _, w := range at(p.json("GET", "/api/board", nil), "waits").([]any) {
			text += at(w, "place").(string) + " "
		}
		return text
	}
	if got := waits(); got != "architecture memory " {
		t.Errorf("what waits is %q", got)
	}
	drawn.set(web.Drawing{Revision: 1, Digest: "a", Accepted: true})
	p.waitFor("the map that was accepted elsewhere", func() bool { return waits() == "memory " })
}

// A worker that met a limit waits for a choice, once, until it goes on or was
// declined, and is not called a result.
func TestAWorkerAtItsLimitWaits(t *testing.T) {
	t.Parallel()
	var runs kept[[]web.Run]
	needs := newOutside().needs()
	began := time.Now().Add(-time.Hour)
	held := web.Run{ID: "r1", Task: web.Task{Title: "Page"}, Engine: "codex", State: web.RunFailed, Limit: &web.WorkLimit{}, Started: began}
	runs.set([]web.Run{held})
	needs.Work = web.WorkNeeds{Runs: func() ([]web.Run, error) { return runs.get(), nil },
		GoOn: func(context.Context, string, string, web.WorkWith) <-chan web.WorkEvent { return nil }}
	_, p := openWith(t, needs)
	board := p.shows("places.work.runs.0.held", true)
	if got, _ := at(board, "waits.0.text").(string); !strings.Contains(got, "met a limit") {
		t.Errorf("it waits with %q", got)
	}
	runs.set([]web.Run{{ID: "r2", Task: held.Task, Engine: "codex", State: web.RunRunning, Started: time.Now()}, held})
	p.shows("places.work.runs.1.held", false)
	// The next worker was stopped before it began: the work says that the first one waits again.
	again := held
	again.Next, again.AtLimit = "r2", true
	runs.set([]web.Run{{ID: "r2", Task: held.Task, Engine: "codex", State: web.RunStopped, Started: time.Now()}, again})
	p.shows("places.work.runs.1.held", true)

	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.module("nav", "console-nav.js")
	b.run(`globalThis.work = {ready: true, loaded: true, version: 1, can: {goon: true, decline: true}, functions: [], tasks: [], own: [], jobs: [],
	  runs: [{id: "r", title: "Page", engine: "claude", state: "failed", held: true, button: {}, started: "2026-01-02T09:00:00Z", limit: {engine: "claude", model: false}}]};
	  show({work})`)
	if got := b.says(`slot.textContent`, "Waits for you", "Met a limit", "1 worker met a limit", "Go on now with Codex"); strings.Contains(got, "result") || strings.Contains(got, "Built before") {
		t.Error("a worker without a result:", got)
	}
	b.says(`nav.marks({places: {work}}).tasks.words`, "1 worker met a limit")
	b.run(`press(slot, "Decline")`)
	b.last(`"decline",{"id":"r"}`)
	b.calm()
}

// The result that was sent back is not offered while the worker is at it, also before
// the new run has a name; when that never came it waits again. The line says what the
// worker does now, not what it did last.
func TestSentBackIsNotOffered(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	events := make(chan web.WorkEvent)
	needs.Work = web.WorkNeeds{
		Runs: func() ([]web.Run, error) {
			return []web.Run{{ID: "old", Task: web.Task{Title: "Page"}, Engine: "codex", State: web.RunFinished}}, nil
		},
		GoOn:   func(context.Context, string, string, web.WorkWith) <-chan web.WorkEvent { return events },
		Accept: func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil },
	}
	_, p := openWith(t, needs)
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.shows("places.work.runs.0.yours", true)
	p.says(p.do("work", "goon", fields{"id": "old", "text": "Greener"}), "done")
	p.shows("places.work.runs.0.yours", false)
	p.says(p.do("work", "goon", fields{"id": "old"}), "refused", "already")
	events <- web.WorkEvent{Job: "new", Kind: web.WorkActivityStep, Activity: web.WorkActivity{ID: "1", Title: "Starts from your last commit", State: "done"}}
	p.shows("places.work.jobs.0.run", "new")
	p.shows("places.work.runs.0.yours", false)
	events <- web.WorkEvent{Job: "new", Kind: web.WorkTextPiece, Text: "First page."}
	board := p.shows("places.work.jobs.0.writing", true)

	work, _ := json.Marshal(at(board, "places.work"))
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.live = ` + string(work) + `; show({work: live})`)
	if got := b.says(`slot.textContent`, "Writing", "An earlier version", "A worker goes on with it"); strings.Contains(got, "Starts from") || strings.Contains(got, "Accept") || strings.Contains(got, "Waits for you") {
		t.Error("the page says:", got)
	}
	b.run(`live.jobs[0].writing = false; show({work: live})`)
	if got := b.says(`slot.querySelector(".ct-live").textContent`, "Working"); strings.Contains(got, "Starts from") {
		t.Error("an old step is told as what is done now:", got)
	}
	close(events)
	p.shows("places.work.runs.0.yours", true)
}

// After a decline the user reads no name that Marshal gave a branch.
func TestDeclineNamesNoBranch(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.work = {ready: true, loaded: true, version: 1, can: {decline: true}, functions: [], tasks: [], own: [], jobs: [],
	  runs: [{id: "r", title: "Page", engine: "claude", state: "finished", yours: true, button: {}, started: "2026-01-02T09:00:00Z", branch: "marshal/page-9f", into: "main"}]};
	  show({work}); replies.decline = {status: "done", delivery: {branch: "marshal/page-9f"}}; press(slot, "Decline")`)
	if got := b.says(`slot.textContent`, "“Page” was declined.", "Your own files stay as they were.", "Built before"); strings.Contains(got, "marshal/page") {
		t.Error(got)
	}
	// The folder of a branch that was new for it is gone too, so the files are not as they were.
	b.run(`work.runs[0].id = "r2"; work.version = 2; show({work}); replies.decline = {status: "done", delivery: {branch: "marshal/page-9f", note: "The folder price/coupon is gone from your branch main too."}}; press(slot, "Decline")`)
	if got := b.says(`slot.textContent`, "The folder price/coupon is gone", "Built before"); strings.Contains(got, "Your own files stay as they were.") {
		t.Error(got)
	}
	b.calm()
}
