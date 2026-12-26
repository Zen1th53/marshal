package web_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// A talk stays beside the part it is about, work on a part goes to the chosen
// engine, and what happens step by step is drawn.
func TestBesideAPart(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	send := needs.Conversation.Send
	needs.Conversation.Send = func(ctx context.Context, m web.Message) <-chan web.Event {
		if m.Text == "wait" {
			return send(ctx, m)
		}
		out := make(chan web.Event, 2)
		out <- web.Event{Conversation: "kept-1", Kind: web.TextPiece, Text: m.About + "? " + m.Text}
		out <- web.Event{Conversation: "kept-1", Kind: web.Finished}
		close(out)
		return out
	}
	built := make(chan string, 2)
	needs.Work.Runs = func() ([]web.Run, error) { return nil, nil }
	needs.Work.Build = func(_ context.Context, task web.Task, with web.WorkWith) <-chan web.WorkEvent {
		built <- with.Engine + " " + task.Title + " " + task.Do
		out := make(chan web.WorkEvent)
		close(out)
		return out
	}
	needs.Map = web.MapNeeds{
		Show: func(web.MapLook) (web.Drawing, error) {
			return web.Drawing{Revision: 1, Digest: "one", Parts: []web.MapBox{{ID: "shop", Name: "Shop"}}}, nil
		},
		Point: func(_ context.Context, s web.Selection, _ string) (web.Pointed, error) {
			return web.Pointed{Text: "about " + s.ID}, nil
		},
		Logic: func() ([]web.Course, error) {
			return []web.Course{{Name: "An order", Parts: []string{"shop"}, Steps: []web.CourseStep{{ID: "a", Name: "Ask", Who: "Buyer"}, {ID: "b", Name: "Pay", Kind: "decision"}},
				Ways: []web.CourseWay{{From: "a", To: "b", When: "it fits"}, {From: "a", To: "nowhere"}}}, {Name: "Empty"}}, nil
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.map.state", "map")
	m := p.json("GET", "/api/architecture", nil)
	if at(m, "logic.links.shop.0") != "An order" || at(m, "logic.labels.step-1-a") != "Ask" || at(m, "logic.actors.step-1-a") != "Buyer" || at(m, "logic.kinds.step-1-b") != "decision" {
		t.Errorf("the steps are %v", m["logic"])
	}
	if ways, _ := at(m, "logic.layouts.An order.edges").([]any); len(ways) != 1 || at(ways[0], "caption") != "it fits" {
		t.Errorf("the ways are %v", ways)
	}
	place := func(words, engine string) fields {
		return fields{"kind": "part", "id": "shop", "name": "Shop", "words": words, "engine": engine}
	}
	p.says(p.do("map", "talk", place(" ", "")), "refused", "Write first")
	p.says(p.do("map", "talk", place("Why?", "")), "done")
	p.shows("places.map.talks.part:shop.0.state", "done")
	p.shows("places.map.talks.part:shop.0.text", "about shop? Why?")
	p.says(p.do("map", "order", place("Make it fast", "codex")), "done")
	if got := <-built; got != "codex Shop: Make it fast about shop\n\nMake it fast" {
		t.Errorf("built %q", got)
	}

	// A message that waits says so there, and is gone when it was taken back.
	p.rests()
	p.tell(map[string]any{"action": "send", "text": "wait"})
	p.shows("thread.turns.1.thinking", true)
	p.says(p.do("map", "talk", place("And now?", "")), "done")
	f := p.shows("places.map.talks.part:shop.1.state", "waits")
	p.tell(map[string]any{"action": "remove", "message": at(f, "conversation.queue.0.id"), "revision": at(f, "conversation.queue.0.revision")})
	p.shows("places.map.talks.part:shop.1", nil)
	p.says(p.do("map", "talk", place("Later?", "")), "done")
	o.stopped <- ""
	p.shows("places.map.talks.part:shop.0.you", "Why?")
}

// A message about a part that every window sees goes out elsewhere, and its answer
// comes back to the part.
func TestBesideAPartWithASharedList(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	var mu sync.Mutex
	var all []web.Queued
	turns := []web.Turn{{ID: "t1", Text: "wait", Engine: "claude", State: web.TurnFinished}}
	follows := false
	needs.Conversation.Open = func(string) ([]web.Turn, error) { mu.Lock(); defer mu.Unlock(); return slices.Clone(turns), nil }
	needs.Conversation.Follow = func(context.Context, string) (<-chan web.Event, bool) {
		mu.Lock()
		defer mu.Unlock()
		if !follows {
			return nil, false
		}
		follows = false
		out := make(chan web.Event, 2)
		out <- web.Event{Conversation: "kept-1", Kind: web.TextPiece, Text: "Because."}
		out <- web.Event{Conversation: "kept-1", Kind: web.Finished}
		close(out)
		return out, true
	}
	no := func(string, string) error { return nil }
	needs.Conversation.Queue = &web.Queue{
		Add: func(m web.Message) error {
			mu.Lock()
			defer mu.Unlock()
			all = append(all, web.Queued{ID: "q1", Text: m.Text})
			return nil
		},
		List: func(string) ([]web.Queued, error) { mu.Lock(); defer mu.Unlock(); return slices.Clone(all), nil },
		Edit: func(string, string, string, string) error { return nil }, Move: func(string, string, string) error { return nil },
		Remove: no, GoOn: func(string) error { return nil }, SendNow: no,
	}
	needs.Map = web.MapNeeds{
		Show: func(web.MapLook) (web.Drawing, error) {
			return web.Drawing{Digest: "one", Parts: []web.MapBox{{ID: "shop", Name: "Shop"}}}, nil
		},
		Point: func(context.Context, web.Selection, string) (web.Pointed, error) {
			return web.Pointed{Text: "about"}, nil
		},
	}
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "send", "text": "wait"})
	// It is refused until the reply has told which conversation it is in.
	p.waitFor("the question about the part", func() bool {
		return p.do("map", "talk", fields{"kind": "part", "id": "shop", "words": "Why?"})["status"] == "done"
	})
	p.shows("places.map.talks.part:shop.0.state", "waits")
	mu.Lock()
	all, follows = nil, true
	turns = append(turns, web.Turn{ID: "t2", Text: "Why?", Engine: "claude", State: web.TurnRunning})
	mu.Unlock()
	o.stopped <- ""
	p.shows("places.map.talks.part:shop.0.text", "Because.")

	// This one has ended before the window looked for it.
	p.waitFor("the emptied list", func() bool { return p.waits() == "" })
	p.tell(map[string]any{"action": "send", "text": "wait"})
	p.says(p.do("map", "talk", fields{"kind": "part", "id": "shop", "words": "Sure?"}), "done")
	p.shows("places.map.talks.part:shop.1.state", "waits")
	mu.Lock()
	all = nil
	turns = append(turns, web.Turn{ID: "t3", Text: "wait", State: web.TurnFinished}, web.Turn{ID: "t4", Text: "Sure?", State: web.TurnFinished, Reply: []web.Part{{Text: "Yes."}}})
	mu.Unlock()
	o.stopped <- ""
	p.shows("places.map.talks.part:shop.1.text", "Yes.")
}

func TestBesideAPartOnThePage(t *testing.T) {
	node := func(id string, x int) fields { return fields{"id": id, "x": x, "y": 0, "width": 150, "height": 60} }
	m := fields{"title": "", "layouts": fields{"architecture": fields{"nodes": []any{node("shop", 0)}, "edges": []any{}, "width": 600, "height": 200}}, "groups": fields{}, "connections": fields{},
		"revision": 2, "digest": "two", "accepted": true, "parts": fields{"shop": fields{"name": "Shop", "purpose": "Sells", "parent": ""}},
		"logic": fields{"layouts": fields{"An order": fields{"nodes": []any{node("s1", 0), node("s2", 300)}, "edges": []any{fields{"id": "w1", "points": []any{[]any{150, 30}, []any{300, 30}}, "label_at": []any{220, 20}, "caption": "it fits"}}, "width": 600, "height": 200}},
			"labels": fields{"s1": "Ask", "s2": "Pay"}, "ends": fields{"w1": []any{"s1", "s2"}}, "actors": fields{"s1": "Buyer"}, "kinds": fields{}, "links": fields{"shop": []any{"An order"}}}}
	b := mountMap(t, m, fields{"places": fields{"map": fields{"ready": true, "state": "map", "can": fields{"point": true, "talk": true, "order": true}}}})
	b.run(`globalThis.tell = talks => map.update({folder: "/p", settings: {engines: {claude: {}, codex: {}}}, places: {map: {ready: true, state: "map", version, trouble: "", busy: "", indexed: true, can: {point: true, talk: true, order: true}, talks}}}, {current: "architecture"});
	  tell({}); slot.querySelectorAll(".ca-node").find(e => e.getAttribute("aria-label") === "Shop").onclick();
	  globalThis.box = slot.querySelector(".ca-beside textarea"); box.value = "Why?"; box.oninput(); press(slot, "Ask here about Shop")`)
	b.last(`"talk"`, `"id":"shop"`, `"words":"Why?"`, `"digest":"two"`)
	// The answer grows while the next words are being written.
	b.run(`box.value = "And then"; box.oninput(); tell({"part:shop": [{you: "Why?", text: "Because", state: "runs"}]})`)
	b.says(`slot.querySelector(".ca-beside").textContent`, "You: Why?", "Because", "The Marshal is answering")
	b.says(`String(slot.querySelector(".ca-beside textarea") === box) + box.value`, "trueAnd then")
	b.run(`press(slot, "Built by: Codex"); press(slot, "Give this work on Shop to a worker")`)
	b.last(`"order"`, `"words":"And then"`, `"engine":"codex"`)
	b.says(`slot.querySelector(".ca-beside").textContent`, "A worker has it")
	b.run(`press(slot, "Logic")`)
	b.says(`slot.textContent`, "Ask", "Pay", "Buyer", "it fits")
	b.calm()
}

func TestFilesAndOrderOfATask(t *testing.T) {
	t.Parallel()
	got := make(chan string, 1)
	needs := newOutside().needs()
	needs.Conversation.Files = func(_ context.Context, text string) ([]string, bool, error) {
		return []string{text + ".go"}, false, nil
	}
	needs.Work.Tasks = func() ([]web.Task, error) { return []web.Task{{ID: "t1", Files: []string{"a.go"}}}, nil }
	needs.Work.Runs = func() ([]web.Run, error) { return nil, nil }
	needs.Work.Arrange = func(task string, after, files []string) error {
		got <- task + " " + strings.Join(after, ",") + " " + strings.Join(files, ",")
		return nil
	}
	_, p := openWith(t, needs)
	p.shows("places.work.tasks.0.files.0", "a.go")
	if d := p.json("GET", "/api/places/work?what=files&text=pay", nil); at(d, "files.0") != "pay.go" {
		t.Errorf("found %v", d)
	}
	p.says(p.do("work", "arrange", fields{"id": "t1", "after": []string{"t1"}}), "refused", "itself")
	p.says(p.do("work", "arrange", fields{"id": "t1", "after": []string{"t2"}, "files": []string{"a.go", "b.go"}}), "done")
	if set := <-got; set != "t1 t2 a.go,b.go" {
		t.Errorf("arranged %s", set)
	}

	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`answers["/api/places/work?what=files"] = {status: "done", files: ["a.go", "pay.go"]};
	  globalThis.work = {ready: true, loaded: true, version: 1, can: {arrange: true, find: true}, functions: [], runs: [], jobs: [],
	    tasks: [{id: "t1", title: "Page", do: "Make it", files: ["a.go"], after: ["t2"], shares: ["t2"]}, {id: "t2", title: "Store", do: "Keep it"}]};
	  show({work})`)
	b.says(`slot.textContent`, "Keeps to a.go", "Starts after “Store”", "Names the same files as “Store”")
	b.run(`slot.querySelectorAll("button").find(n => n.textContent === "Files and order").click(); timers()`)
	b.run(`press(slot, "Keep to pay.go"); press(slot, "Do not keep to a.go"); show({work}); slot.querySelectorAll(".ct-note button").find(n => n.textContent === "Store").click(); press(slot, "Save files and order")`)
	b.last(`"arrange"`, `"id":"t1"`, `"files":["pay.go"]`, `"after":[]`)
	b.calm()
}
