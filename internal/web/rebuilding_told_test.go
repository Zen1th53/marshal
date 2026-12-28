package web_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

const rebuilds = "The connection no longer fits. Marshal is rebuilding it. Check the new result before choosing Accept."

const madeAgain = "Your branch main changed after this branch was connected, so Marshal made the connection again. Your Accept has merged nothing yet. Marshal did not check whether the project still builds, because it knows no command for that here."

const triedAgain = "Your branch main changed after this branch was connected, so Marshal tried to make the connection again. Your Accept has merged nothing yet. The branch is not connected: The connection also changed tools/__pycache__/__init__.cpython-313.pyc in a way that was not requested, so nothing of it was taken. Connect the branch again, keep it separate or send the work back."

// A second Accept finds that the first one moved main, and Marshal connects the branch again. The
// page says so while that is under way. When it has ended the card has the reason, and the page
// no longer says that it goes on: neither in Tasks nor beside the conversation, however it ended.
func TestRebuildingIsToldWhileItLasts(t *testing.T) {
	t.Parallel()
	basket := refusedGiftWrap()
	basket.Task.Do, basket.Why, basket.Join, basket.JoinID, basket.CanUndoJoin, basket.Connected = "Build only src/basket/index.js", "", "src/main.js Load src/basket/index.js as a classic script", "", true, "Changed src/main.js to load basket/index.js."
	made, tried := basket, basket
	made.Decision, made.Why, made.Connected = "made", madeAgain, "Existing goods loading is preserved."
	tried.Decision, tried.Why, tried.CanUndoJoin, tried.JoinID, tried.Connected = "tried", triedAgain, false, "join-again", "The sale badge is now wired into label."
	const line = `(n => n.hidden ? "" : n.textContent)(document.querySelector("#command-failure"))`
	for name, by := range map[string]struct {
		end    web.Run
		place  string
		atOnce bool
	}{
		"made, in Tasks":               {made, "#console-section", false},
		"tried, in Tasks":              {tried, "#console-section", false},
		"made, beside a conversation":  {made, "#console-waits", false},
		"tried, beside a conversation": {tried, "#console-waits", false},
		"made at once, in Tasks":       {made, "#console-section", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var run kept[web.Run]
			run.set(basket)
			needs := one(&run)
			needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) {
				again := basket
				again.Decision, again.Joining, again.CanUndoJoin, again.Connected = "rebuilding", true, false, ""
				if by.atOnce {
					again = by.end
				}
				run.set(again)
				return web.Delivery{}, errors.New(rebuilds)
			}
			_, p := openWith(t, needs)
			p.shows("places.work.runs.0.canUndoJoin", true)
			p.tell(fields{"action": "resume", "target": "kept-1"})
			b, draw := drawn(t, p)
			draw()
			if by.place == "#console-section" {
				b.run(`press(document.querySelector("#console-waits"), "Open in Tasks: Build only src/basket/index.js")`)
				draw()
			}
			b.run(`[...document.querySelectorAll("` + by.place + ` button")].find(n => n.textContent.startsWith("Accept")).click()`)
			if !by.atOnce {
				p.shows("places.work.runs.0.joining", true)
				draw()
				b.says(line, rebuilds)
				run.set(by.end)
			}
			p.shows("places.work.runs.0.decision", by.end.Decision)
			draw()
			if got := b.run(line).String(); got != "" {
				t.Errorf("the page still says: %s", got)
			}
			got := b.says(`document.querySelector("`+by.place+`").textContent`, "Your Accept has merged nothing yet.")
			if strings.Contains(got, "is rebuilding it") {
				t.Errorf("the card still says that it is rebuilt: %s", got)
			}
			b.calm()
		})
	}
}

// A refusal that nothing has settled stays, however often the page is told something new.
func TestAnotherRefusalStays(t *testing.T) {
	t.Parallel()
	const why = "Git could not merge this work."
	var run kept[web.Run]
	basket := refusedGiftWrap()
	basket.Join, basket.JoinID, basket.Why, basket.Connected = "", "", "", ""
	run.set(basket)
	needs := one(&run)
	needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) {
		return web.Delivery{}, errors.New(why)
	}
	_, p := openWith(t, needs)
	p.shows("places.work.runs.0.id", "r1")
	p.tell(fields{"action": "resume", "target": "kept-1"})
	b, draw := drawn(t, p)
	draw()
	b.run(`[...document.querySelectorAll("#console-waits button")].find(n => n.textContent.startsWith("Accept")).click()`)
	p.shows("places.work.runs.0.refused", why)
	more := basket
	more.Files = 9
	run.set(more)
	p.shows("places.work.runs.0.files", 9)
	draw()
	b.says(`document.querySelector("#command-failure").textContent`, why)
	b.calm()
}
