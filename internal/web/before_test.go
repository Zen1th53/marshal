package web_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// What an earlier Marshal has kept has turns without an ID. They stay as they are when the
// conversation is looked at again, alone and before turns that have one.
func TestTurnsWithoutAnID(t *testing.T) {
	t.Parallel()
	old := []web.Turn{{Text: "One"}, {Text: "Two"}, {Text: "Three"}, {Text: "Two"}}
	for name, c := range map[string]struct{ then, more []web.Turn }{
		"an earlier one":           {nil, nil},
		"one that has grown":       {nil, []web.Turn{{Text: "Four"}}},
		"one that went on":         {[]web.Turn{{ID: "t1", Text: "New"}}, nil},
		"the same words once more": {[]web.Turn{{ID: "t1", Text: "New"}}, []web.Turn{{ID: "t2", Text: "One"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			needs := newOutside().needs()
			var mu sync.Mutex
			kept, read, last := append(slices.Clone(old), c.then...), 0, time.Now()
			needs.Conversation.Conversations = func() ([]web.Summary, error) {
				mu.Lock()
				defer mu.Unlock()
				return []web.Summary{{ID: "before", Title: "Before", Last: last}}, nil
			}
			needs.Conversation.Open = func(string) ([]web.Turn, error) {
				mu.Lock()
				defer mu.Unlock()
				read++
				return slices.Clone(kept), nil
			}
			needs.Conversation.Follow = func(context.Context, string) (<-chan web.Event, bool) { return nil, false }
			_, p := openWith(t, needs)
			if got := p.talk("/api/conversation", map[string]any{"action": "resume", "target": "before"}); got.Status != "done" {
				t.Fatalf("not opened: %+v", got)
			}
			again := func(reads int) {
				p.waitFor("another look", func() bool { mu.Lock(); defer mu.Unlock(); return read >= reads })
				time.Sleep(50 * time.Millisecond) // until it is drawn
			}
			check := func() {
				t.Helper()
				var want, got []string
				for _, k := range kept {
					want = append(want, k.Text)
				}
				ids := map[any]bool{}
				turns := at(p.json("GET", "/api/board", nil), "thread.turns").([]any)
				for _, one := range turns {
					got = append(got, fmt.Sprint(at(one, "prompt")))
					ids[at(one, "id")] = true
				}
				if !slices.Equal(got, want) || len(ids) != len(turns) {
					t.Fatalf("the page has %q with %d IDs, not %q", got, len(ids), want)
				}
			}
			check()
			again(2)
			check()
			mu.Lock()
			kept, last = append(kept, c.more...), last.Add(time.Second)
			mu.Unlock()
			again(3)
			check()
		})
	}
}

// Such a turn has no way back to before it, because nothing kept can be named by it.
func TestATurnWithoutAnIDOffersNoWayBack(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{Text: "One"}, {ID: "t1", Text: "New"}}, nil
	}
	needs.Conversation.Copy = func(string, string) (web.Copied, error) { return web.Copied{}, nil }
	_, p := openWith(t, needs)
	p.talk("/api/conversation", map[string]any{"action": "resume", "target": "before"})
	b := newBrowser(t)
	feed := b.whole(p)
	feed()
	if got := b.run(`document.querySelectorAll(".ct-again").map(n => n.hidden).join()`).String(); got != "true,false" {
		t.Errorf("hidden are %s", got)
	}
	b.calm()
}

// A notice that stands by itself has its list and its button, changes, is taken back, and
// stays closed when it changes later.
func TestToldNotices(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	notices := make(chan web.Notice)
	needs.Conversation.Told = func(context.Context) <-chan web.Notice { return notices }
	needs.Work = web.WorkNeeds{
		Functions: func(context.Context) []web.Function { return nil },
		Branches: func(context.Context) ([]web.WorkBranch, error) {
			return []web.WorkBranch{{Name: "work/hours", Title: "Hours", Ahead: 1}}, nil
		},
		Bring: func(context.Context, string) error { return nil },
	}
	away := make(chan string, 8)
	needs.Conversation.PutAway = func(id string) { away <- id }
	_, p := openWith(t, needs)
	p.shows("places.work.loaded", true)
	notices <- web.Notice{ID: "work", Text: "Finished work waits.", Lines: []string{"Hours", "Prices"}, Place: web.ToBranches}
	notices <- web.Notice{ID: "memory", Text: "1 waits.", Place: web.ToMemory}
	notices <- web.Notice{ID: "open", Text: "Another one is open."}
	p.shows("told.2.text", "Another one is open.")

	b := newBrowser(t)
	feed := b.whole(p)
	feed()
	b.says(`document.querySelector("#console-told").textContent`, "Finished work waits.", "Hours", "Prices", "Open Memory", "Another one is open.")
	if got := b.run(`document.querySelectorAll("#console-told li").length`).ToInteger(); got != 2 {
		t.Errorf("the list has %d lines", got)
	}

	// It was changed after the page was drawn: the press closes nothing that was not read.
	seen := at(p.json("GET", "/api/board", nil), "told.1.number")
	notices <- web.Notice{ID: "memory", Text: "2 wait.", Place: web.ToMemory}
	p.shows("told.1.text", "2 wait.")
	p.json("POST", "/api/conversation", fields{"action": "close-told", "value": seen})
	p.shows("told.1.text", "2 wait.")

	notices <- web.Notice{ID: "open"}
	p.shows("told.2", nil)
	feed()
	b.run(`press(document.querySelector("#console-told").children[1], "Dismiss")`)
	p.shows("told.1", nil)
	if id := <-away; id != "memory" || len(away) != 0 {
		t.Errorf("put away: %q and %d more", id, len(away))
	}
	notices <- web.Notice{ID: "memory", Text: "3 wait."}
	notices <- web.Notice{ID: "open", Text: "Open once more."}
	if board := p.shows("told.1.text", "Open once more."); at(board, "told.2") != nil {
		t.Errorf("a closed one came back: %v", board["told"])
	}

	b.run(`press(document.querySelector("#console-told"), "Look at it")`)
	for range 4 {
		feed()
	}
	b.says(`document.querySelector("#console-section").textContent`, "Branches that no worker here made", "work/hours", "Take it in")
	b.calm()
}

// The branches open for a link too that comes before the work was read.
func TestBranchesAreOpenedLater(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`answers["/api/places/work?what=branches"] = {status: "done", branches: [{name: "work/hours", title: "Hours", ahead: 1}]};
	  page.open("branches");
	  show({work: {ready: true, loaded: true, trouble: "", version: 1, can: {bring: true}, functions: [], tasks: [], runs: [], jobs: [], own: []}})`)
	b.says(`slot.textContent`, "Hours", "work/hours", "Take it in")
	b.run(`press(slot, "Look again")`)
	if got := b.run(`slot.textContent`).String(); strings.Count(got, "Take it in") != 1 {
		t.Errorf("the page says %s", got)
	}
	// What an older Marshal can still go on with is named with the reason, and not offered.
	b.run(`answers["/api/places/work?what=branches"] = {status: "done", branches: [], held: "Work of the older Marshal waits: “Make hours.txt”. It cannot be taken in now, because that Marshal still has this folder open."}; press(slot, "Look again")`)
	if got := b.says(`slot.textContent`, "“Make hours.txt”. It cannot be taken in now"); strings.Contains(got, "Take it in") || strings.Contains(got, "There is none") {
		t.Errorf("the page says %s", got)
	}
	// The number that an older Marshal gave its branch says nothing to the user.
	b.run(`answers["/api/places/work?what=branches"] = {status: "done", branches: [{name: "marshal/RUN-17/make-hours", title: "Make hours.txt", ahead: 1}], held: ""}; press(slot, "Look again")`)
	if got := b.says(`slot.textContent`, "Make hours.txt", "Take it in"); strings.Contains(got, "RUN-17") {
		t.Errorf("the page says %s", got)
	}
	b.calm()
}
