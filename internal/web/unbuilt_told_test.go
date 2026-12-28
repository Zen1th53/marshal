package web_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

const leavesMainBroken = "If you accept this as it is, main does not build any more."

// unbuilt is work after which the user's branch does not build. Its worker said so only as a
// change that another branch needs.
func unbuilt() web.Run {
	return web.Run{ID: "r1", Decision: "unbuilt", Task: web.Task{Do: giftWrapOrder}, Engine: "codex", Model: "gpt-6.3-astra", State: web.RunFinished, Branch: "work/r1", Into: "main",
		Files: 2, Added: 9, Removed: 2, Started: time.Now().Add(-time.Minute), Ended: time.Now(), Unbuilt: true,
		Why: "The project does not build with this work: web/web.go:7:40: not enough arguments in call to price.Total. The worker also asks for a change in web/web.go, which belongs to another branch."}
}

// The card says before an Accept that the user's branch would not build after it, and Accept is
// not the button that stands out: in Tasks and beside the conversation.
func TestWorkThatWouldNotBuildIsToldBeforeAccept(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*web.Run){
		"alone": func(*web.Run) {},
		"connected": func(r *web.Run) {
			r.Join, r.CanUndoJoin, r.Connected = giftWrap.Join, true, breaksCallers
			r.Why = "The project does not build with this connection: web/web.go:38:33: not enough arguments in call to price.Total."
		},
		"files of the user in the way": func(r *web.Run) { r.InTheWay = []string{"price/price.go"} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var run kept[web.Run]
			now := unbuilt()
			change(&now)
			run.set(now)
			needs := one(&run)
			needs.Work.GoOn = func(context.Context, string, string, web.WorkWith) <-chan web.WorkEvent { return nil }
			needs.Work.Settle = func(context.Context, string, string, []string, bool) (string, error) { return "", nil }
			_, p := openWith(t, needs)
			p.shows("places.work.runs.0.decision", "unbuilt")
			b := tasksOf(t, p)
			c, _ := drawn(t, p)
			for _, w := range []struct {
				on        *browser
				row, send string
			}{
				{b, `slot.querySelectorAll(".ct-row").find(n => n.textContent.includes("Under price add"))`, "Send it back"},
				{c, `[...document.querySelectorAll("#console-waits li")].find(n => n.textContent.includes("Under price add"))`, ""},
			} {
				got := w.on.says(w.row+`.textContent`, leavesMainBroken, "not enough arguments in call to price.Total", "Accept into main")
				if strings.Count(got, leavesMainBroken) != 1 || strings.Index(got, leavesMainBroken) > strings.Index(got, "Accept into main") {
					t.Errorf("the card says %s", got)
				}
				bright := w.on.run(`[...` + w.row + `.querySelectorAll("button")].filter(b => b.className.split(" ").includes("first")).map(b => b.textContent).join("|")`).String()
				if strings.Contains(strings.ToLower(bright), "accept") || !strings.Contains(bright, w.send) {
					t.Errorf("the button that stands out is %q", bright)
				}
				w.on.calm()
			}
		})
	}
}

// Where the branch builds, or nobody knows, Accept stands out as before.
func TestWorkThatBuildsIsOfferedAsBefore(t *testing.T) {
	t.Parallel()
	var run kept[web.Run]
	now := unbuilt()
	now.Unbuilt, now.Why = false, ""
	run.set(now)
	_, p := openWith(t, one(&run))
	p.shows("places.work.runs.0.decision", "unbuilt")
	c, _ := drawn(t, p)
	if got := tasksOf(t, p).run(`slot.textContent`).String() + c.run(`document.querySelector("#console-waits").textContent`).String(); strings.Contains(got, "does not build") {
		t.Error(got)
	}
	c.says(`document.querySelector("#console-waits .cv-act.first").textContent`, "Accept into main")
}

// It is told also when it was found after the page was drawn, and stays beside a refusal.
func TestWorkFoundNotToBuildAtAccept(t *testing.T) {
	t.Parallel()
	var run kept[web.Run]
	now := unbuilt()
	now.Unbuilt, now.Why = false, ""
	run.set(now)
	needs := one(&run)
	needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) {
		run.set(unbuilt())
		return web.Delivery{}, errors.New("Nothing was merged yet. Send the work back, or choose Accept again to merge it as it is.")
	}
	_, p := openWith(t, needs)
	p.shows("places.work.runs.0.unbuilt", false)
	p.says(p.do("work", "accept", fields{"id": "r1", "decision": "unbuilt"}), "refused")
	p.shows("places.work.runs.0.unbuilt", true)
	tasksOf(t, p).says(`slot.textContent`, leavesMainBroken, "Nothing was merged yet")
	c, _ := drawn(t, p)
	c.says(`document.querySelector("#console-waits").textContent`, leavesMainBroken, "Nothing was merged yet")
}

// While the branch waits to be connected there is no Accept yet, and the connection may be what is
// missing: only that stands out. Kept separate, the work is told as what it is.
func TestUnbuiltWorkThatWaitsForItsConnection(t *testing.T) {
	t.Parallel()
	var run kept[web.Run]
	now := unbuilt()
	now.Join, now.JoinID = giftWrap.Join, "join-1"
	run.set(now)
	needs := one(&run)
	needs.Work.GoOn = func(context.Context, string, string, web.WorkWith) <-chan web.WorkEvent { return nil }
	_, p := openWith(t, needs)
	p.shows("places.work.runs.0.joinID", "join-1")
	const tasks, chat = `slot.querySelectorAll(".ct-row").find(n => n.textContent.includes("Under price add"))`, `[...document.querySelectorAll("#console-waits li")].find(n => n.textContent.includes("Under price add"))`
	b := tasksOf(t, p)
	c, _ := drawn(t, p)
	for row, on := range map[string]*browser{tasks: b, chat: c} {
		if got := on.says(row+`.textContent`, "not enough arguments in call to price.Total", "Connect the branch"); strings.Contains(got, "If you accept this") {
			t.Errorf("it speaks of an Accept that is not offered: %s", got)
		}
		if bright := on.run(`[...` + row + `.querySelectorAll("button")].filter(b => b.className.split(" ").includes("first")).map(b => b.textContent).join("|")`).String(); bright != "Connect the branch" {
			t.Errorf("the buttons that stand out are %q", bright)
		}
		on.calm()
	}
	now.CanUndoJoin, now.JoinID, now.Decision = true, "", "separate"
	run.set(now)
	p.shows("places.work.runs.0.decision", "separate")
	tasksOf(t, p).says(tasks+`.textContent`, leavesMainBroken, "Accept into main")
	d, _ := drawn(t, p)
	d.says(chat+`.textContent`, leavesMainBroken, "Accept into main")
}
