package web_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// A second Accept finds that the first one moved main. Marshal connects the branch again, and the
// page goes on saying why the press did not merge after the new connection is there.
func TestWhyAcceptIsNeededAgainStaysOnThePage(t *testing.T) {
	t.Parallel()
	const why = "The connection no longer fits. Marshal is rebuilding it. Check the new result before choosing Accept."
	second := refusedGiftWrap()
	second.Task.Do, second.Why, second.Join, second.JoinID, second.CanUndoJoin, second.Connected = "Make secondthing", "", "main.js imports beta from ./beta/index.js and calls it", "", true, "The start calls beta now."
	var run kept[web.Run]
	run.set(second)
	needs := one(&run)
	needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) {
		again := second
		again.Decision, again.Connected = "rebuilt", "Both are called now."
		run.set(again)
		return web.Delivery{}, errors.New(why)
	}
	_, p := openWith(t, needs)
	p.shows("places.work.runs.0.canUndoJoin", true)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	b, draw := drawn(t, p)
	draw()
	b.run(`[...document.querySelectorAll("#console-waits button")].find(n => n.textContent.startsWith("Accept")).click()`)
	p.shows("places.work.runs.0.decision", "rebuilt")
	draw()
	b.says(`document.querySelector("#console-waits").textContent`, "Both are called now.")
	b.says(`document.querySelector("#command-failure").textContent`, why)
}
