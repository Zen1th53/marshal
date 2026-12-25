package web_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// Files that the user changes by hand are seen as soon as the page asks, while no job
// runs and nothing else is read again.
func TestOwnChangesAreNoticed(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	var changed atomic.Bool
	var functions, asked atomic.Int64
	needs.Work = web.WorkNeeds{
		Functions: func(context.Context) []web.Function { functions.Add(1); return nil },
		OwnIn: func(context.Context, string) ([]web.OwnChanges, error) {
			asked.Add(1)
			if !changed.Load() {
				return nil, nil
			}
			return []web.OwnChanges{{ID: "folder/", Name: "Changes in no commit yet"}}, nil
		},
		OwnDiff: func(context.Context, string) (web.Diff, error) { return web.Diff{}, nil },
	}
	_, p := openWith(t, needs)
	board := p.shows("places.work.loaded", true)
	time.Sleep(100 * time.Millisecond) // a second reading of the start may follow
	board = p.json("GET", "/api/board", nil)
	version, read, before := at(board, "places.work.version"), functions.Load(), asked.Load()
	changed.Store(true)
	p.says(p.json("GET", "/api/places/work?what=own", nil), "done")
	board = p.json("GET", "/api/board", nil)
	if got := at(board, "places.work.own.0.name"); got != "Changes in no commit yet" {
		t.Errorf("the changes are %v", got)
	}
	if at(board, "places.work.version") != version || functions.Load() != read || asked.Load() != before+1 {
		t.Error("more was read than the changes")
	}
	changed.Store(false)
	p.says(p.json("GET", "/api/places/work?what=own", nil), "done")
	if got := at(p.json("GET", "/api/board", nil), "places.work.own.0"); got != nil {
		t.Errorf("still there: %v", got)
	}
}

// Tasks asks for them while it is in view, one time after the other, and draws what is
// open anew when only the words of a file have changed.
func TestTasksLooksForOwnChanges(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	for _, section := range []string{"reviews", "tasks"} {
		b.section(section, "console-tasks.js")
		b.run(`globalThis.looks = 0; globalThis.hold = null;
		  globalThis.diff = word => ({status: "done", diff: {added: 2, removed: 0, files: ["a.go", "b.go"].map(path => ({path, was: "", change: "changed", added: 1, removed: 0, lines: [{kind: "added", new: 1, text: path + " " + word}]}))}});
		  answers["/api/places/work?own="] = diff("first");
		  globalThis.get = board.get;
		  board.get = path => { if (path !== "/api/places/work?what=own") return get(path); looks++; return new Promise(done => { hold = () => done({ok: true, code: 200, d: {status: "done"}}); }); };
		  globalThis.after = seconds => { view.now += seconds * 1000; show({work}); };
		  globalThis.work = {ready: true, loaded: true, trouble: "", version: 1, can: {own: true}, functions: [], tasks: [], runs: [], jobs: [], own: [{id: "folder/", name: "Changes in no commit yet"}]};
		  document.hidden = true; after(0)`)
		if got := b.run(`looks`).ToInteger(); got != 0 {
			t.Errorf("%s asks %d times out of view", section, got)
		}
		b.run(`document.hidden = false; after(0)`)
		if section == "reviews" {
			if got := b.run(`looks`).ToInteger(); got != 0 {
				t.Errorf("Reviews asks %d times", got)
			}
			b.run(`page.dispose()`)
			continue
		}
		for _, step := range []struct {
			do   string
			want int64
		}{
			{`after(0)`, 1}, // the answer is not there yet
			{`hold()`, 1}, {`after(4)`, 1}, {`after(2)`, 2},
			{`after(2)`, 2}, {`hold()`, 2}, {`after(15)`, 2}, {`after(6)`, 3}, // two seconds for one: it rests for twenty
		} {
			b.run(step.do)
			if got := b.run(`looks`).ToInteger(); got != step.want {
				t.Errorf("after %s it has asked %d times, not %d", step.do, got, step.want)
			}
		}
		b.run(`slot.querySelector(".ct-toggle").click()`)
		b.run(`slot.querySelectorAll(".cd-files button")[1].click()`)
		b.says(`slot.querySelector(".cd-code").textContent`, "b.go first")
		b.run(`answers["/api/places/work?own="] = diff("second"); hold()`)
		b.says(`slot.querySelector(".cd-code").textContent`, "b.go second")
	}
	b.calm()
}
