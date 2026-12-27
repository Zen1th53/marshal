package web_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// A result waits for the user once, and everything that counts it says the same: the
// first page, the menu, and Tasks with its group.
func TestWhatWaitsIsCountedOnce(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	run := func(id, title, state string, more web.Run) web.Run {
		more.ID, more.Task, more.State, more.Started, more.Ended = id, web.Task{Title: title}, state, time.Now().Add(-time.Hour), time.Now()
		return more
	}
	needs.Work = web.WorkNeeds{Runs: func() ([]web.Run, error) {
		return []web.Run{run("r1", "The page", web.RunFinished, web.Run{}), run("r2", "Nothing new", web.RunFinished, web.Run{Empty: true}),
			run("r3", "An older try", web.RunFinished, web.Run{Next: "r1"}), run("r4", "Its repair failed", web.RunFinished, web.Run{Next: "r5"}), run("r5", "The repair", web.RunFailed, web.Run{})}, nil
	}, Accept: func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }}
	_, p := openWith(t, needs)
	board := p.shows("waits.1.name", "The page")
	if at(board, "waits.0.name") != "Its repair failed" || at(board, "waits.2") != nil {
		t.Errorf("what waits is %v", board["waits"])
	}
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	p.shows("thread.turns.0.state", "complete")
	b := newBrowser(t)
	feed := b.whole(p)
	b.turns(feed)
	if said := b.says(`document.querySelector("#console-lead").textContent`, "2 things wait for your word."); strings.Contains(said, "Nothing waits") {
		t.Errorf("the first page says %s", said)
	}
	b.module("nav", "console-nav.js")
	b.run(`globalThis.board2 = ` + p.text("/api/board"))
	b.says(`nav.marks(board2).tasks.text + " " + nav.marks(board2).tasks.words`, "2 2 results wait for your word")
	b.section("tasks", "console-tasks.js")
	b.run(`show({work: board2.places.work})`)
	b.says(`slot.textContent`, "2 results wait for your word", "Nothing was changed")
	b.run(`slot.querySelector('[data-id="you"]').click(); timers()`)
	if said := b.says(`slot.querySelector(".ct-lanes").textContent`, "The page", "Its repair failed"); strings.Contains(said, "Nothing new") || strings.Contains(said, "older try") {
		t.Errorf("the group holds %s", said)
	}
	b.calm()
}

func (p *page) text(path string) string {
	p.t.Helper()
	_, text := p.raw("GET", path, "")
	return text
}

// A proposed memory is kept or dropped where it stands, and the answer says which text
// the user has seen, to the last digit of its time.
func TestAMemoryIsAnsweredOnTheCard(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	changed := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	var gone atomic.Bool
	chose := make(chan string, 1)
	needs.Memory = web.MemoryNeeds{
		Waiting: func() ([]web.Candidate, error) {
			if gone.Load() {
				return nil, nil
			}
			return []web.Candidate{{Memory: web.Memory{ID: "m1", Title: "Shipping", Body: "We ship on Mondays.", Changed: changed},
				Choices: []web.MemoryChoice{{ID: "keep", Label: "Keep"}, {ID: "drop", Label: "Drop"}}, Replaces: &web.Memory{ID: "old", Title: "Old days", Body: "We ship on Fridays.", Changed: changed.Add(-time.Hour)}}}, nil
		},
		ChooseSeen: func(id, choice string, seen time.Time, target string, targetSeen time.Time) error {
			if target != "old" || !targetSeen.Equal(changed.Add(-time.Hour)) {
				t.Error("missing replacement version")
			}
			gone.Store(true)
			chose <- fmt.Sprint(id, " ", choice, " ", seen.Equal(changed))
			return nil
		},
	}
	_, p := openWith(t, needs)
	p.shows("waits.0.id", "m1")
	b := newBrowser(t)
	feed := b.whole(p)
	b.turns(feed)
	b.module("cards", "console-waits.js")
	b.run(`globalThis.host = document.createElement("div"); document.body.append(host); globalThis.sent = null;
		cards.mountWaits(host, () => {}, (b, wait, choice) => { sent = {id: wait.id, choice: choice.id, seen: wait.seen, target: wait.target, targetSeen: wait.targetSeen}; }).update(` + p.text("/api/board") + `.waits)`)
	b.says(`host.textContent`, "Shipping", "We ship on Mondays.", "takes the place of “Old days”", "We ship on Fridays.", "Keep", "Drop", "Open Memory")
	b.run(`press(host, "Keep")`)
	var answer fields
	if err := json.Unmarshal([]byte(b.says(`JSON.stringify(sent)`)), &answer); err != nil {
		t.Fatal(err)
	}
	p.says(p.do("memory", "choose", answer), "done")
	if got := <-chose; got != "m1 keep true" {
		t.Errorf("the answer was %s", got)
	}
	p.shows("waits.0", nil)
	b.calm()
}

// The first page says that a reply was cut off in a conversation that is not open.
func TestTheFirstPageTellsOfACutOffReply(t *testing.T) {
	t.Parallel()
	c := &cutOff{turn: web.Turn{ID: "t1", Text: "Build it", Engine: "claude", State: web.TurnStopped, CutOff: true}}
	needs := c.needs()
	// It is named however many conversations are newer.
	needs.Conversation.Conversations = func() ([]web.Summary, error) {
		return []web.Summary{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "kept-1", Title: "The build", Last: time.Now()}}, nil
	}
	_, p := openWith(t, needs)
	board := p.shows("waits.0.place", "chat")
	id, _ := at(board, "waits.0.id").(string)
	p.tell(map[string]any{"action": "resume", "target": id})
	p.shows("conversation.queue.0.state", "uncertain")
	c.set(func() { c.turn.CutOff = false })
	p.waitFor("nothing to wait", func() bool { return at(p.json("GET", "/api/board", nil), "waits.0") == nil })
}

// A model stands with its name in a run and with its ID in the list. The one whose
// limit is used up is not offered again, and a branch of Marshal is nothing to read.
func TestTasksNameThingsAsTheUserKnowsThem(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`page.update({marshal: {provider: "codex"}, settings: {engines: {codex: {model: {options: [{id: "large-id", name: "Large"}, {id: "small-id", name: "Small"}]}, level: {options: []}}}},
		places: {work: {ready: true, loaded: true, can: {goon: true, own: true}, functions: [], tasks: [], jobs: [],
		own: [{id: "c1", name: "Merge marshal/write-the-page-dbb9ce3a: Write the page", about: "2 January"}],
		runs: [{id: "r", title: "Page", engine: "codex", model: "Large", state: "failed", limit: {engine: "codex", model: true}, button: {}, started: "2026-01-02T09:00:00Z"}]}}}, view)`)
	b.run(`for (const x of slot.querySelectorAll(".ct-toggle")) x.click()`)
	if said := b.says(`slot.textContent`, "Go on now with Small", "Taken in: Write the page"); strings.Contains(said, "Go on now with Large") || strings.Contains(said, "dbb9ce3a") {
		t.Errorf("the page says %s", said)
	}
}
