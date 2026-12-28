//go:build external

package web_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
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

// begun is a window in which nothing was said yet. After some work was merged and with a map to
// accept, that page is longer than a phone; without them it is short.
func begun(long bool) web.Needs {
	needs := talkedWithBoth()
	needs.Conversation.News = func(context.Context) <-chan string {
		all := make(chan string, 3)
		for _, order := range []string{"Grow the branch tools/shout: a Python function shout(line)", "Grow the branch tools/stars: a Python function stars(name)", "A gift wrap fee in price: 200 cents for each wrapped piece. The total price must use it."} {
			all <- "The work of “" + order + "” was merged into main."
		}
		return all
	}
	if !long {
		short := newOutside().needs()
		needs.Conversation.News, needs.Tree, needs.Map = short.Conversation.News, short.Tree, short.Map
	}
	return needs
}

// The menu button covers no letter of the title of the page on which a conversation begins, on
// phones of several widths and however far that page is scrolled.
func TestTheTitleOfTheStartIsClear(t *testing.T) {
	defer func(was int) { phoneWide = was }(phoneWide)
	for _, wide := range []int{360, 390, 430} {
		for name, long := range map[string]bool{"long": true, "short": false} {
			t.Run(name+"/"+strconv.Itoa(wide), func(t *testing.T) {
				phoneWide = wide
				r := drawnAt(t, "1-start-"+name+"-"+strconv.Itoa(wide), begun(long), "", "", true, nil)
				t.Logf("scrolls by %d, %d points under the button", r.Slid, r.Under)
				if r.Under > 0 || long != (r.Slid > 0) {
					t.Errorf("the menu button covers %d points of the title, and the page scrolls by %d", r.Under, r.Slid)
				}
			})
		}
	}
	t.Run("wide", func(t *testing.T) { drawnAt(t, "1-start-long-wide", begun(true), "", "", false, nil) })
}

// Work after an Accept that only led to the question about its connection.
func TestNothingMergedDrawn(t *testing.T) {
	for place, word := range map[string]string{"tasks": "2-asks-tasks", "": "2-asks-chat"} {
		eachSize(t, word, func(t *testing.T, name string, phone bool) {
			var run kept[web.Run]
			w, p := openWith(t, acceptAsks(&run))
			p.shows("places.work.runs.0.decision", "found")
			p.tell(fields{"action": "resume", "target": "kept-1"})
			p.says(p.do("work", "accept", fields{"id": "r1", "decision": "found"}), "refused")
			p.shows("places.work.runs.0.decision", "asks")
			drawnPage(t, name, w, place, phone, nil)
		})
	}
}

// A connection that Marshal made again by itself, in Logs and in Activity.
func TestMadeAgainDrawn(t *testing.T) {
	for _, place := range []string{"logs", "activity"} {
		eachSize(t, "3-again-"+place, func(t *testing.T, name string, phone bool) {
			needs := talkedWithBoth()
			needs.Logs.LastLines = func(int) ([]web.LogLine, error) {
				now := time.Now()
				line := rebuiltLine
				if os.Getenv("MARSHAL_LINE_BEFORE") != "" {
					line = strings.Replace(line, "has to wait: ", "failed: ", 1)
				}
				return []web.LogLine{{Time: now.Add(-3 * time.Minute), Kind: "merge", Text: "The work of “Grow the branch tools/shout: a Python function shout(line)” was merged into main."},
					{Time: now.Add(-2 * time.Minute), Kind: "merge", Text: line},
					{Time: now, Kind: "merge", Text: "The work of “Grow the branch tools/stars: a Python function stars(name)” was merged into main."}}, nil
			}
			drawnAt(t, name, needs, "kept-1", place, phone, nil)
		})
	}
}

// Work that breaks the build and waits for its connection.
func TestBuildErrorFirstDrawn(t *testing.T) {
	for place, word := range map[string]string{"tasks": "4-error-tasks", "": "4-error-chat"} {
		eachSize(t, word, func(t *testing.T, name string, phone bool) {
			var run kept[web.Run]
			now := unbuilt()
			now.Join, now.CanUndoJoin = "price/node.json Create the price card listing discount as a child.", true
			now.Why = "The project does not build with this work: price/price_test.go:10:59: not enough arguments in call to Total."
			run.set(now)
			needs := one(&run)
			needs.Work.GoOn = func(context.Context, string, string, web.WorkWith) <-chan web.WorkEvent { return nil }
			drawnAt(t, name, needs, "kept-1", place, phone, nil)
		})
	}
}
