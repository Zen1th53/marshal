package web_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// An engine that is being installed says so, and its models come by themselves.
func TestModelsComeByThemselves(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	var here, gone atomic.Bool
	needs.Conversation.Engines = func(context.Context) ([]web.Engine, error) {
		if gone.Load() {
			return nil, errors.New("Claude does not start.")
		}
		if here.Load() {
			return []web.Engine{{ID: "claude", Models: []web.Model{{ID: "opus", Name: "Opus"}}}}, nil
		}
		return []web.Engine{{ID: "claude", Coming: "Its connection is being installed."}}, nil
	}
	_, p := openWith(t, needs)
	p.shows("conversation.facts.coming", "Its connection is being installed.")
	here.Store(true)
	board := p.shows("conversation.facts.coming", nil)
	if at(board, "conversation.facts.model.options.0") == nil {
		t.Errorf("the page has no models: %v", at(board, "conversation.facts"))
	}

	// When it fails instead, the reason takes the place of what was coming.
	here.Store(false)
	_, p = openWith(t, needs)
	p.shows("conversation.facts.coming", "Its connection is being installed.")
	gone.Store(true)
	board = p.shows("conversation.facts.coming", nil)
	if said := fmt.Sprint(board); !strings.Contains(said, "Claude does not start.") {
		t.Errorf("the page does not say why: %v", said)
	}
}

// What an engine thought is shown in a kept conversation too.
func TestTheThoughtsOfAKeptReplyAreShown(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{ID: "t1", Text: "Old words", Engine: "codex", State: web.TurnFinished, Reply: []web.Part{{Thought: "It weighs two ways."}, {Text: "Done."}}}}, nil
	}
	_, p := openWith(t, needs)
	p.says(p.json("POST", "/api/conversation", fields{"action": "resume", "target": "kept-1"}), "done")
	p.shows("thread.turns.0.prompt", "Old words")
	b, _ := drawn(t, p)
	b.says(`document.body.textContent`, "It weighs two ways.", "Done.")
	b.calm()
}

// A conversation that only its engine can read opens like every other one, with a sentence
// in place of what was said, and a message goes on with it.
func TestATalkWithNothingToShowGoesOn(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Conversation.Elsewhere = func(context.Context) ([]web.Talk, []string, error) {
		return []web.Talk{{ID: "earlier/one", Title: "Closed", Engine: "codex"}}, nil, nil
	}
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{Engine: "codex", State: web.TurnFinished, Reply: []web.Part{{Text: "Only the engine can read what was said here."}}}}, nil
	}
	sent, send := make(chan web.Message, 1), needs.Conversation.Send
	needs.Conversation.Send = func(ctx context.Context, m web.Message) <-chan web.Event {
		sent <- m
		return send(ctx, m)
	}
	_, p := openWith(t, needs)
	if list := p.json("POST", "/api/conversation", fields{"action": "elsewhere"}); at(list, "sessions.0.id") != "earlier/one" {
		t.Fatalf("the list is %v", list)
	}
	p.says(p.json("POST", "/api/conversation", fields{"action": "resume", "target": "earlier/one"}), "done")
	p.shows("thread.turns.0.prompt", "")
	b, feed := drawn(t, p)
	b.says(`document.querySelector("#console-thread").textContent`, "Only the engine can read what was said here.")
	if n := b.run(`document.querySelectorAll("#console-thread .ct-prompt").length`).ToInteger(); n != 0 {
		t.Errorf("%d messages of the user stand there", n)
	}
	p.tell(map[string]any{"action": "send", "text": "bad button"})
	if m := <-sent; m.Conversation != "earlier/one" || m.Text != "bad button" {
		t.Errorf("sent %+v", m)
	}
	p.shows("thread.turns.1.prompt", "bad button")
	feed()
	b.says(`document.querySelector("#console-thread").textContent`, "Only the engine can read", "bad button")
	b.calm()
}

// A page that heard that Marshal starts anew opens itself again; any other page that
// is signed out waits for the user.
func TestThePageOpensAgainByItself(t *testing.T) {
	t.Parallel()
	for name, then := range map[string]string{"after a copy": "Marshal starts anew now.", "signed out": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			needs := newOutside().needs()
			needs.Copies = web.CopiesNeeds{
				List:    func() ([]web.ProjectCopy, int, error) { return []web.ProjectCopy{{ID: "c1"}}, 0, nil },
				Restore: func(string) (string, error) { return then, nil },
			}
			_, p := openWith(t, needs)
			p.shows("places.copies.loaded", true)
			p.says(p.do("copies", "restore", fields{"id": "c1"}), "done")
			b, draw := drawn(t, p)
			draw()
			b.run(`{ const kept = {}; for (const [k, v] of Object.entries({getItem: k => /again/i.test(k) ? "the-key" : kept[k] || null, setItem: (k, v) => { kept[k] = v; }, removeItem() {}})) localStorage[k] = v; }
			  globalThis.went = []; location.replace = to => went.push(to);
			  globalThis.fetch = async (path, {headers = {}} = {}) => { went.push(path + " " + (headers.Authorization || "")); return path === "/api/again" ? {ok: true, status: 200, headers: {get: () => ""}, json: async () => ({link: "/?t=new"})}
			    : {ok: false, status: 401, headers: {get: () => ""}, text: async () => "", json: async () => ({})}; };
			  document.querySelector("#console-again").hidden = true;`)
			b.run(`deliver({done: true})`)
			b.run(`timers()`)
			b.run(`timers()`)
			got := b.run(`went.join("|")`).String()
			if itself := strings.Contains(got, "/api/again Bearer the-key|/?t=new"); itself != (then != "") {
				t.Errorf("the page went %q", got)
			}
			b.calm()
		})
	}
}

// The address of a Marshal without its link, in a new tab of the browser that has opened it
// before: the page opens itself, as it does with one press. It asks once. A page that was
// signed out, and a browser that Marshal does not know, wait for the user.
func TestANewTabOpensByItself(t *testing.T) {
	t.Parallel()
	const (
		opens   = `{ok: true, status: 200, headers: {get: () => ""}, json: async () => ({link: "/?t=new"})}`
		refuses = `{ok: false, status: 401, headers: {get: () => ""}, text: async () => "{}", json: async () => ({})}`
	)
	for name, c := range map[string]struct{ key, session, answer, went, says string }{
		"known browser":      {"the-key", "", opens, "/api/again Bearer the-key|/?t=new#console", ""},
		"the key is refused": {"the-key", "", refuses, "/api/again Bearer the-key", "This page could not be opened again."},
		"nobody answers":     {"the-key", "", `await Promise.reject(new Error("gone"))`, "/api/again Bearer the-key", "Marshal is not answering."},
		"unknown browser":    {"", "", opens, "", "This page is not signed in."},
		"signed out":         {"the-key", "old", refuses, "/api/events Bearer old", "This page is signed out."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, p := openWith(t, newOutside().needs())
			b := newBrowser(t)
			b.first = `{ const kept = {"marshal-board-again": "` + c.key + `"}, tab = {"marshal-board-session": "` + c.session + `"};
			  const holds = all => ({getItem: k => all[k] || null, setItem: (k, v) => { all[k] = v; }, removeItem: k => { delete all[k]; }});
			  Object.assign(localStorage, holds(kept)); Object.assign(sessionStorage, holds(tab)); }
			  globalThis.went = []; location.replace = to => went.push(to);
			  globalThis.fetch = async (path, {headers = {}} = {}) => { if (/again|events/.test(path)) went.push(path + " " + (headers.Authorization || "")); return path === "/api/again" ? ` + c.answer + ` : ` + refuses + `; };`
			b.whole(p)
			for range 3 {
				b.run(`timers()`)
			}
			b.run(`dispatchEvent(new Event("focus")); timers()`) // the user looks at the tab again
			if got := b.run(`went.join("|")`).String(); got != c.went {
				t.Errorf("the page went %q, not %q", got, c.went)
			}
			if c.says != "" {
				b.says(`document.querySelector("#offline").textContent`, c.says)
			}
		})
	}
}

// A question of the engine that draws the map has its reason and its plan.
func TestWhyTheMapAsks(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	events := make(chan web.MapEvent)
	needs.Map = web.MapNeeds{
		Show:       func(web.MapLook) (web.Drawing, error) { return web.Drawing{}, nil },
		CreateWith: func(context.Context, string, web.MapBuilder) <-chan web.MapEvent { return events },
		Answer:     func(string, string) error { return nil },
	}
	_, p := openWith(t, needs)
	p.says(p.do("map", "create", fields{"words": ""}), "done")
	events <- web.MapEvent{Kind: web.MapAsked, Question: web.MapQuestion{ID: "q", Text: "Approve?", Reason: "The code is split.", Plan: "# Two parts\n\n1. Read it.", Choices: []web.MapChoice{{ID: "y", Label: "Yes"}}}}
	board := p.shows("places.map.drawing.question.reason", "The code is split.")
	b := mountMap(t, fields{}, fields{})
	b.js.Set("place", at(board, "places.map"))
	b.run(`code = 204; show({ready: true, state: "none", can: all, drawing: place.drawing})`)
	b.says(`slot.textContent`, "Two parts", "Read it.", "The engine says: The code is split.")
	b.calm()
	close(events)
}

// What a job tells of itself: since when it waits, that Marshal ended it, who does it
// and what a review found.
func TestWhatAJobTells(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	since := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	question := web.WorkQuestion{ID: "q1", Text: "Which page?", At: since, Choices: []web.WorkChoice{{ID: "a", Label: "The first"}}}
	kept := web.OwnReview{ID: "folder/x", Name: "Changes in the folder", Review: web.Review{Engine: "codex", Model: "gpt", At: since, Findings: []web.WorkFinding{{Serious: "high", Place: "a.go:3", Wrong: "It never ends."}}}}
	ended := map[string]chan web.WorkEvent{"j1": make(chan web.WorkEvent), "j2": make(chan web.WorkEvent, 1)}
	ended["j2"] <- web.WorkEvent{Kind: web.WorkFinished, Stopped: true, EndedByMarshal: true}
	needs.Work = web.WorkNeeds{
		Functions: func(context.Context) []web.Function { return nil },
		Jobs: func() []web.WorkJob {
			return []web.WorkJob{{ID: "j1", What: "plan", Title: "A shop", Chat: true, Started: since, Question: &question, With: web.WorkWith{Engine: "claude", Model: "opus", Effort: "high"}},
				{ID: "j2", What: "plan", Title: "Cut", Chat: true}}
		},
		Watch: func(ctx context.Context, id string) (<-chan web.WorkEvent, bool) {
			context.AfterFunc(ctx, func() { close(ended[id]) })
			return ended[id], true
		},
		AnswerJob: func(string, string, string) error { return nil },
		Runs: func() ([]web.Run, error) {
			return []web.Run{{ID: "r1", Task: web.Task{Title: "Greeting"}, Engine: "codex", State: web.RunFinished, Started: since, Into: "main",
				Dropped: []web.WorkDropped{{Path: "own.go", Lines: []string{"mine := 1"}}, {Path: "logo.png"}}}}, nil
		},
		OwnIn: func(context.Context, string) ([]web.OwnChanges, error) {
			return []web.OwnChanges{{ID: "folder/y", Name: "Looked at"}}, nil
		},
		ReviewOwn: func(context.Context, string, web.WorkWith) <-chan web.WorkEvent {
			out := make(chan web.WorkEvent, 1)
			out <- web.WorkEvent{Kind: web.WorkFinished, Text: "Looks good.", Review: &web.Review{Findings: []web.WorkFinding{{Serious: "low", Place: "b.go", Wrong: "A name."}}}}
			close(out)
			return out
		},
		OwnReviews: func() ([]web.OwnReview, error) { return []web.OwnReview{kept}, nil },
	}
	_, p := openWith(t, needs)
	p.shows("places.work.ownReviews.0.name", "Changes in the folder")
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.says(p.do("work", "reviewown", fields{"id": "folder/y"}), "done")
	var place fields
	p.waitFor("the three jobs", func() bool {
		place, _ = at(p.json("GET", "/api/board", nil), "places.work").(fields)
		jobs, _ := place["jobs"].([]any)
		all, asks := []string{}, false
		for _, j := range jobs {
			asks = asks || at(j, "question") != nil
			all = append(all, at(j, "state").(string))
		}
		slices.Sort(all)
		return asks && strings.Join(all, ",") == "done,running,stopped" && at(place, "ownReviews.0") != nil
	})
	detail := p.json("GET", "/api/places/work?run=r1", nil)
	for section, want := range map[string]struct {
		open  map[string]string // what a row says when it is opened
		words []string
	}{
		"tasks": {map[string]string{"Greeting": "mine := 1"}, []string{"Which page?", "Waits for your answer", "1 h", "Opus", "high", "Marshal was closed before it was done.",
			"takes out or rewrites lines of yours in 2 files"}},
		"reviews": {map[string]string{"Changes in the folder": "It never ends.", "Looked at": "A name."}, nil},
	} {
		b := newBrowser(t)
		b.section(section, "console-tasks.js")
		b.js.Set("now", time.Now().UnixMilli())
		b.js.Set("work", place)
		b.js.Set("detail", detail)
		b.run(`view.now = now; answers["/api/places/work?run=r1"] = detail; show({work})`)
		for name, inside := range want.open {
			b.js.Set("name", name)
			b.run(`slot.querySelectorAll(".ct-toggle").find(n => n.textContent.includes(name)).click()`)
			b.says(`slot.textContent`, inside)
		}
		b.says(`slot.textContent`, want.words...)
		b.calm()
	}
}

// The page keeps the limits fresh while it is open, and says which one is not told.
func TestLimitsStayFresh(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Limits.Limits = func(context.Context) ([]web.Account, error) {
		week := web.LimitSpan{Name: "Weekly", Used: 30, Length: 7 * 24 * time.Hour}
		return []web.Account{{Engine: "claude", InUse: true, Read: time.Now(), Spans: []web.LimitSpan{week}}, {Engine: "codex", Read: time.Now(), Spans: []web.LimitSpan{week}}}, nil
	}
	_, p := openWith(t, needs)
	board := p.shows("limits.0.untold.0", "5h")
	if at(board, "limits.1.untold") != nil {
		t.Error("Codex can have one limit only")
	}
	b := newBrowser(t)
	b.module("made", "console-health-adapter.js")
	b.js.Set("limits", board["limits"])
	b.run(`globalThis.sent = []; globalThis.slot = document.createElement("div"); globalThis.start = Date.parse("2026-01-02T10:00:00Z");
	  globalThis.pane = made.mountConsoleHealth(slot, "limits", {press: (b, ...what) => sent.push(what.join("/"))});
	  globalThis.frame = (minutes, resets) => pane.update({places: {limits: {ready: true}}, limits: limits.map(q => ({...q, readAt: "2026-01-02T10:00:00Z", rows: q.rows.map(r => ({...r, resetsAt: resets}))}))}, start + minutes * 60000);
	  frame(0); frame(4)`)
	b.says(`slot.textContent`, "Not told this time: 5 hours.")
	for _, step := range []struct{ do, want string }{
		{`frame(4)`, "0"}, {`frame(6)`, "1"}, {`frame(7)`, "1"}, {`frame(10)`, "2"}, {`frame(12, "2026-01-02T10:02:00Z")`, "2"}, {`frame(14, "2026-01-02T10:02:00Z")`, "3"},
	} {
		b.run(step.do)
		if got := b.run(`String(sent.length)`).String(); got != step.want {
			t.Errorf("after %s it asked %s times", step.do, got)
		}
	}
	b.run(`pane.dispose()`)
	b.calm()
}

// A second start in the same project gets a link to the page of the first one, and
// what it asked with is good for nothing afterwards.
func TestLinkOfTheRunningOne(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var record []byte
	var all []string
	door := web.Browsers{
		Kept: func() ([]byte, error) { mu.Lock(); defer mu.Unlock(); return record, nil },
		Keep: func(data []byte) error {
			mu.Lock()
			defer mu.Unlock()
			record, all = slices.Clone(data), append(all, string(data))
			return nil
		},
	}
	if _, err := web.New().LinkOfRunning(t.Context(), door); err == nil {
		t.Fatal("a link of nobody")
	}
	needs := newOutside().needs()
	needs.Browsers = door
	w, p := openWith(t, needs)
	link, err := web.New().LinkOfRunning(t.Context(), door)
	if err != nil {
		t.Fatal(err)
	}
	base, secret, _ := strings.Cut(link, "/?t=")
	code, session := (&page{t: t, base: base, bearer: secret}).ask("POST", "/api/session", "", "", nil)
	if base != p.base || code != 200 || session.Session == "" {
		t.Fatalf("the link %s gives %d", base, code)
	}
	mu.Lock()
	now := string(record)
	mu.Unlock()
	if strings.Contains(now, `"ask"`) || strings.Contains(strings.Join(all, ""), secret) {
		t.Errorf("kept is %s", now)
	}
	w.Close()
	if _, err := web.New().LinkOfRunning(t.Context(), door); err == nil {
		t.Error("a link of a Marshal that is closed")
	}
}
