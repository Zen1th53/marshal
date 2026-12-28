package web_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// A worker wrote one line and then nothing for five minutes. Its row went on saying that it
// writes, and offered nothing. It says that the worker stands still and offers what a
// conversation offers.
func TestAWorkerThatStandsStill(t *testing.T) {
	t.Parallel()
	const said = "I’ll compare both versions of price/price.go and check the existing discount work before resolving the conflict."
	since := time.Now().Add(-140 * time.Second)
	one := web.Run{ID: "r1", Task: web.Task{Title: "Repair"}, Engine: "codex", State: web.RunRunning, Started: since.Add(-9 * time.Second)}
	var runs kept[[]web.Run]
	runs.set([]web.Run{one})
	events := make(chan web.WorkEvent)
	sent := make(chan string, 4)
	var trouble kept[error]
	needs := newOutside().needs()
	needs.Work = web.WorkNeeds{
		Runs:  func() ([]web.Run, error) { return runs.get(), nil },
		Watch: func(context.Context, string) (<-chan web.WorkEvent, bool) { return events, true },
		Pause: func(string, bool) error { return nil },
		SendAgain: func(run string) error {
			if err := trouble.get(); err != nil {
				return err
			}
			sent <- run
			return nil
		},
	}
	_, p := openWith(t, needs)
	events <- web.WorkEvent{Job: "r1", Kind: web.WorkTextPiece, Text: said}
	board := p.shows("places.work.jobs.0.writing", true)
	if at(board, "places.work.jobs.0.still") != nil {
		t.Error("it stands still while it writes")
	}
	p.says(p.do("work", "sendagain", fields{"id": "r1"}), "refused", "at work again")

	page := func() *browser {
		b := newBrowser(t)
		b.section("tasks", "console-tasks.js")
		work, _ := json.Marshal(at(p.json("GET", "/api/board", nil), "places.work"))
		b.run(`view.now = ` + strconv.FormatInt(time.Now().UnixMilli(), 10) + `; globalThis.live = ` + string(work) + `; show({work: live})`)
		return b
	}
	line := `slot.querySelector(".ct-live").textContent`
	page().says(line, "Writing")

	// Nobody presses anything and no word comes: the page finds it out by itself.
	stands := one
	stands.Still = since
	runs.set([]web.Run{stands})
	p.waitFor("that it stands still", func() bool { return at(p.json("GET", "/api/board", nil), "places.work.jobs.0.still") != nil })
	b := page()
	if got := b.says(line, "Stands still", "2 min"); strings.Contains(got, "Writing") {
		t.Errorf("the line says %q", got)
	}
	if got := b.says(`slot.textContent`, "Nothing comes from the worker", "Stop and send again"); strings.Contains(got, "It has given no sign") {
		t.Errorf("it is said twice: %s", got)
	}
	b.run(`press(slot, "Stop and send again")`)
	b.last(`"sendagain",{"id":"r1"}`)
	b.calm()

	// While it waits for the user, it is not said.
	for _, change := range []func(*web.Run){func(r *web.Run) { r.Paused = true }, func(r *web.Run) { r.Waits = "It waits for a place." }} {
		held := stands
		change(&held)
		runs.set([]web.Run{held})
		p.waitFor("a worker that waits", func() bool { return at(p.json("GET", "/api/board", nil), "places.work.jobs.0.still") == nil })
		runs.set([]web.Run{stands})
		p.waitFor("that it stands still again", func() bool { return at(p.json("GET", "/api/board", nil), "places.work.jobs.0.still") != nil })
	}

	trouble.set(errors.New("The worker is at work again, so nothing was sent."))
	p.says(p.do("work", "sendagain", fields{"id": "r1"}), "refused", "at work again")
	p.shows("places.work.jobs.0.writing", true)
	trouble.set(nil)
	p.says(p.do("work", "sendagain", fields{"id": "r1"}), "done")
	if got := <-sent; got != "r1" {
		t.Errorf("sent %q", got)
	}
	// Until something new is known its row neither says that it writes nor offers it twice.
	board = p.json("GET", "/api/board", nil)
	if job := at(board, "places.work.jobs.0"); at(job, "still") != nil || at(job, "writing") != false {
		t.Errorf("after the press: %v", job)
	}
	p.says(p.do("work", "sendagain", fields{"id": "r1"}), "refused", "already")
	if len(sent) != 0 {
		t.Error("it was sent twice")
	}
	if got := page().says(line, "Working"); strings.Contains(got, "still") {
		t.Errorf("the line says %q", got)
	}

	// It can fall silent once more, and then a word of it ends that at once.
	stands.Still = time.Now().Add(-30 * time.Second)
	runs.set([]web.Run{stands})
	p.waitFor("that it stands still once more", func() bool { return at(p.json("GET", "/api/board", nil), "places.work.jobs.0.still") != nil })
	runs.set([]web.Run{one})
	events <- web.WorkEvent{Job: "r1", Kind: web.WorkTextPiece, Text: "Both change Total."}
	p.waitFor("its word", func() bool { return at(p.json("GET", "/api/board", nil), "places.work.jobs.0.still") == nil })
	events <- web.WorkEvent{Job: "r1", Kind: web.WorkFinished}
	close(events)
	p.shows("places.work.jobs.0.state", "done")
	p.says(p.do("work", "sendagain", fields{"id": "r1"}), "refused")
}
