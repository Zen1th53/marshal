//go:build external

package web_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// eachSize draws one state of the page on a wide screen and on a phone.
func eachSize(t *testing.T, name string, draw func(t *testing.T, name string, phone bool)) {
	for _, phone := range []bool{false, true} {
		size := map[bool]string{false: "wide", true: "phone"}[phone]
		t.Run(name+"/"+size, func(t *testing.T) { needsBrowser(t); draw(t, name+"-"+size, phone) })
	}
}

// The line that says what went wrong with an Accept covers no button of the work.
func TestTheLineCoversNoButton(t *testing.T) {
	for _, ends := range []bool{false, true} {
		eachSize(t, map[bool]string{false: "1-rebuilding", true: "1-rebuilt"}[ends], func(t *testing.T, name string, phone bool) {
			basket := giftWrap
			basket.Connected = "Changed src/main.js to load basket/index.js."
			var run kept[web.Run]
			run.set(basket)
			needs := one(&run)
			needs.Work.Runs = func() ([]web.Run, error) { // more than a screen holds
				all := []web.Run{run.get()}
				for _, id := range []string{"r2", "r3", "r4", "r5", "r6", "r7"} {
					all = append(all, web.Run{ID: id, Decision: id, Task: web.Task{Do: "Another piece of work, " + id}, Engine: "codex", State: web.RunFinished, Branch: "work/" + id, Files: 1, Started: basket.Started.Add(-time.Hour), Ended: basket.Ended.Add(-time.Hour)})
				}
				return all, nil
			}
			needs.Work.GoOn = func(context.Context, string, string, web.WorkWith) <-chan web.WorkEvent { return nil }
			needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) {
				again := basket
				if ends {
					again.Decision, again.Why, again.Connected = "made", madeAgain, "Existing goods loading is preserved."
				} else {
					again.Decision, again.Joining, again.CanUndoJoin, again.Connected = "rebuilding", true, false, ""
				}
				run.set(again)
				return web.Delivery{}, errors.New(rebuilds)
			}
			r := drawnAt(t, name, needs, "kept-1", "tasks>Accept into main", phone, nil)
			t.Logf("%q, %d buttons, %d covered, the line lies %d pixels over what scrolls by %d", r.Told, r.Buttons, r.Covered, r.Lies, r.Rolls)
			if r.Covered > 0 || r.Lies > 0 || r.Buttons == 0 || r.Rolls <= 0 || ends != (r.Told == "") {
				t.Errorf("%+v", r)
			}
		})
	}
}

// A reply that stands still in the middle.
func TestStandsStillDrawn(t *testing.T) {
	eachSize(t, "2-silent", func(t *testing.T, name string, phone bool) {
		w, _, play, _ := silentWindow(t)
		play <- web.Event{Kind: web.Progress, SilentFor: 3*time.Minute + 41*time.Second}
		drawnPage(t, name, w, "", phone, nil)
	})
}

// The areas of a map of a real project.
func TestAreasDrawn(t *testing.T) {
	d := walkedMap()
	eachSize(t, "3-areas", func(t *testing.T, name string, phone bool) {
		needs := talkedWithBoth()
		needs.Map = web.MapNeeds{Show: func(web.MapLook) (web.Drawing, error) { return d, nil }}
		if r := drawnAt(t, name, needs, "kept-1", "architecture", phone, nil); r.Areas < len(d.Areas) || r.Over > 0 {
			t.Errorf("%d areas, %d names leave their frame", r.Areas, r.Over)
		}
	})
}

// Work that would leave the branch not building, in Tasks and beside the conversation.
func TestUnbuiltDrawn(t *testing.T) {
	for place, word := range map[string]string{"tasks": "4-unbuilt-tasks", "": "4-unbuilt-chat"} {
		eachSize(t, word, func(t *testing.T, name string, phone bool) {
			var run kept[web.Run]
			run.set(unbuilt())
			needs := one(&run)
			needs.Work.GoOn = func(context.Context, string, string, web.WorkWith) <-chan web.WorkEvent { return nil }
			drawnAt(t, name, needs, "kept-1", place, phone, nil)
		})
	}
}

// An order that was answered with Not now, in Tasks, in Logs and in Activity.
func TestLeftForLaterDrawn(t *testing.T) {
	eachSize(t, "5-not-now-tasks", func(t *testing.T, name string, phone bool) {
		w, p, events := orderedIn(t)
		job := at(p.shows("places.work.jobs.0.question.text", grow), "places.work.jobs.0").(map[string]any)
		p.says(p.do("work", "answer", fields{"id": job["id"], "question": at(job, "question.id"), "choice": "no"}), "done")
		events <- web.WorkEvent{Kind: web.WorkFailed, Text: notGrown}
		close(events)
		p.shows("places.work.jobs.0.failure", notGrown)
		drawnPage(t, name, w, "tasks", phone, nil)
	})
	for _, place := range []string{"logs", "activity"} {
		eachSize(t, "5-not-now-"+place, func(t *testing.T, name string, phone bool) {
			needs := talkedWithBoth()
			needs.Logs.LastLines = func(int) ([]web.LogLine, error) {
				return []web.LogLine{{Time: time.Now().Add(-time.Minute), Kind: "build", Text: "Build of “A greeting in web” started."},
					{Time: time.Now(), Kind: "build", Text: leftLine}}, nil
			}
			drawnAt(t, name, needs, "kept-1", place, phone, nil)
		})
	}
}
