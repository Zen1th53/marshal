package web_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// What an engine wrote at its end after it had connected a branch: two callers do not compile
// any more.
const breaksCallers = "`price/gift_wrap_fee` is now connected to `price`, but the `Total` signature change breaks the build in two packages outside the named scope, so a connection is needed before the tree builds again.\n\n" +
	"**Changed file:** `price/price.go` only.\n- Imports `example.invalid/shop/price/gift_wrap_fee`.\n- `Total(p store.Product, n, wrapped int) int` now returns the existing tax-inclusive total plus `gift_wrap_fee.Fee(wrapped)`. The fee is added after tax, as you asked.\n\n" +
	"**Not changed:** `price/node.json` already lists `gift_wrap_fee` as a child, so no card edit was needed.\n\n" +
	"**Checks:**\n- `gofmt` is clean and `go build ./price/...` succeeds.\n- `go test ./price/gift_wrap_fee/` passes.\n- `go test ./price/` fails to compile: the four calls in `price_test.go` pass two arguments.\n- `go build ./...` fails in `web/web.go` at lines 38 and 52, which pass two arguments.\n\n" +
	"**Connection needed (outside this request's scope):**\n- `web/web.go`: pass a wrapped count to both `price.Total` calls. Passing `0` keeps the current behaviour."

// giftWrap is work that was connected to a file outside its branch. The worker had changed two
// files, and the engine that connected it a third one.
var giftWrap = web.Run{ID: "r1", Decision: "connected", Task: web.Task{Do: "A gift wrap fee in price: a Go function that adds 200 cents for each wrapped piece. Total must be able to use it; ask for that connection of your branch, do not write that file yourself."},
	Engine: "claude", Model: "haiku", State: web.RunFinished, Branch: "work/r1", Into: "main", Files: 2, Added: 34, Started: time.Now().Add(-time.Minute), Ended: time.Now().Add(-28 * time.Second),
	Report:      "The fee is not yet part of the total; that needs the connection below.\nJoin: price/price.go import \"example.invalid/shop/price/gift_wrap_fee\" and add gift_wrap_fee.Fee(wrapped) to the total returned by Total, with the wrapped count passed in as a new argument",
	Join:        `price/price.go import "example.invalid/shop/price/gift_wrap_fee" and add gift_wrap_fee.Fee(wrapped) to the total returned by Total, with the wrapped count passed in as a new argument`,
	Connected:   breaksCallers,
	CanUndoJoin: true}

// joins are connections that an engine writes, as work tells of them: those that a press began
// are known as the page's own, and those that Marshal began by itself are not. They play once.
func joins(needs *web.WorkNeeds, jobs []web.WorkJob, events map[string][]web.WorkEvent) {
	needs.Jobs = func() []web.WorkJob { all := jobs; jobs = nil; return all }
	needs.Watch = func(_ context.Context, id string) (<-chan web.WorkEvent, bool) {
		out := make(chan web.WorkEvent, len(events[id]))
		for _, e := range events[id] {
			e.Job = id
			out <- e
		}
		close(out)
		return out, len(events[id]) > 0
	}
}

// giftWrapConnected is Marshal after the engine has connected giftWrap.
func giftWrapConnected(run *kept[web.Run]) web.Needs {
	needs := talkedWithBoth()
	needs.Work.Runs = func() ([]web.Run, error) { return []web.Run{run.get()}, nil }
	needs.Work.Diff = func(context.Context, string) (web.Diff, error) {
		return web.Diff{Added: 43, Removed: 5, Files: []web.Changed{{Path: "price/gift_wrap_fee/gift_wrap_fee.go", Change: "added", Added: 13}, {Path: "price/gift_wrap_fee/gift_wrap_fee_test.go", Change: "added", Added: 21}, {Path: "price/price.go", Change: "changed", Added: 9, Removed: 5}}}, nil
	}
	needs.Work.JoinBranch = func(context.Context, string, string, string, bool) error { return nil }
	needs.Work.UndoJoin = func(context.Context, string, string) error { return nil }
	needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	needs.Work.Decline = func(context.Context, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	joins(&needs.Work, []web.WorkJob{{ID: "j1", What: "join", Run: "r1", Title: giftWrap.Task.Do, Chat: true, With: web.WorkWith{Engine: "claude", Model: "haiku"}}}, map[string][]web.WorkEvent{"j1": {
		{Kind: web.WorkTextPiece, Text: "I'll look at who calls Total first."},
		{Kind: web.WorkActivityStep, Activity: web.WorkActivity{ID: "a", Title: "Find callers of Total", State: web.ActivityStarted}},
		{Kind: web.WorkActivityStep, Activity: web.WorkActivity{ID: "a", Title: "Find callers of Total", State: web.ActivityDone}},
		{Kind: web.WorkTextPiece, Text: breaksCallers[:200]}, {Kind: web.WorkTextPiece, Text: breaksCallers[200:]},
		{Kind: web.WorkFinished}}})
	return needs
}

// tasksOf draws the section Tasks from what the page is told now.
func tasksOf(t *testing.T, p *page) *browser {
	t.Helper()
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	work, err := json.Marshal(at(p.json("GET", "/api/board", nil), "places.work"))
	if err != nil {
		t.Fatal(err)
	}
	b.run(`show({work: ` + string(work) + `})`)
	return b
}

// Whoever accepts a connection reads before it what the engine that wrote it said at its end,
// in Tasks and beside the conversation.
func TestTheConnectingEngineIsHeard(t *testing.T) {
	t.Parallel()
	var run kept[web.Run]
	run.set(giftWrap)
	_, p := openWith(t, giftWrapConnected(&run))
	p.shows("places.work.jobs.0.state", "done")
	p.tell(fields{"action": "resume", "target": "kept-1"})
	p.shows("places.work.runs.0.canUndoJoin", true)
	time.Sleep(100 * time.Millisecond) // until it is read again after the end
	b := tasksOf(t, p)
	row := `slot.querySelectorAll(".ct-row").find(n => n.textContent.includes("A gift wrap fee"))`
	got := b.says(row+`.textContent`, "The engine that connected it says", "breaks the build in two packages", "fails in web/web.go at lines 38 and 52", "Accept into main")
	if strings.Contains(got, "who calls Total first") || strings.Index(got, "fails in") > strings.Index(got, "Accept into main") {
		t.Errorf("the card says %s", got)
	}
	b.calm()
	c, draw := drawn(t, p)
	draw()
	c.says(`[...document.querySelectorAll("#console-waits li")].find(n => n.textContent.includes("A gift wrap fee")).textContent`, "The engine that connected it says", "fails in web/web.go at lines 38 and 52", "Accept into main")
	c.calm()

	// They belong to that connection alone, not to work that is kept separate after it.
	p.says(p.do("work", "undojoin", fields{"id": "r1", "decision": "connected"}), "done")
	separate := giftWrap
	separate.Decision, separate.Connected = "separate", ""
	run.set(separate)
	p.shows("places.work.runs.0.decision", "separate")
	if got := tasksOf(t, p).says(row + `.textContent`); strings.Contains(got, "breaks the build") {
		t.Errorf("the words of a connection that was taken back still stand: %s", got)
	}
}

// The card counts what an Accept takes in, with the files of the connection, also afterwards.
func TestAConnectionIsCounted(t *testing.T) {
	t.Parallel()
	var run kept[web.Run]
	run.set(giftWrap)
	_, p := openWith(t, giftWrapConnected(&run))
	p.shows("places.work.runs.0.files", 3)
	if b := tasksOf(t, p); !strings.Contains(b.says(`slot.textContent`), "3 files · +43 −5") {
		t.Error("the row counts something else")
	}
	taken := giftWrap
	taken.State, taken.CanUndoJoin, taken.Join = web.RunAccepted, false, ""
	run.set(taken)
	p.shows("places.work.runs.0.state", web.RunAccepted)
	p.shows("places.work.runs.0.files", 3)
}

// badgeAgain is Marshal after a branch was connected by a press, an Accept found that this no
// longer fits, and Marshal's own try to connect it again was refused.
func badgeAgain() web.Needs {
	needs := talkedWithBoth()
	const order = `A badge in site: a TypeScript function that puts "sale" before a name when the price is below 100 cents.`
	needs.Work.Runs = func() ([]web.Run, error) {
		return []web.Run{{ID: "r1", Decision: "again", JoinID: "join-again", Task: web.Task{Do: order}, Engine: "claude", Model: "haiku", State: web.RunFinished, Branch: "work/r1", Into: "main", Files: 1, Added: 7, Removed: 1, Started: time.Now().Add(-time.Minute),
			Join: "site/label.ts import { badge } from \"./badge_site_typescript\"; and label returns badge(name, n) + \": \" + cents(n) instead of name + \": \" + cents(n)\nsite/node.json list badge_site_typescript as a child"}}, nil
	}
	needs.Work.JoinBranch = func(context.Context, string, string, string, bool) error { return nil }
	needs.Work.Decline = func(context.Context, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	joins(&needs.Work, []web.WorkJob{{ID: "j1", What: "join", Run: "r1", Title: order, Chat: true, With: web.WorkWith{Engine: "claude", Model: "haiku"}}, {ID: "j2", What: "join", Run: "r1", Title: order, With: web.WorkWith{Engine: "claude", Model: "haiku"}}},
		map[string][]web.WorkEvent{"j1": {{Kind: web.WorkTextPiece, Text: "Connected."}, {Kind: web.WorkFinished}},
			"j2": {{Kind: web.WorkFailed, Text: "The connection left out a requested file. Send the work back or try connecting again."}}})
	return needs
}

// A branch that has to be connected again says why, and not that it is connected.
func TestAConnectionThatMarshalTriedAgain(t *testing.T) {
	t.Parallel()
	_, p := openWith(t, badgeAgain())
	p.shows("places.work.jobs.0.state", "failed")
	b := tasksOf(t, p)
	got := b.says(`slot.textContent`, "Connect the branch", "The connection left out a requested file.")
	if strings.Contains(got, "Connection · done") {
		t.Errorf("it says that the connection is done: %s", got)
	}
	b.calm()
	p.tell(fields{"action": "resume", "target": "kept-1"})
	c, draw := drawn(t, p)
	draw()
	c.says(`[...document.querySelectorAll("#console-waits li")].find(n => n.textContent.includes("A badge in site")).textContent`, "Connect the branch", "The connection left out a requested file.")
	c.calm()
}

// ownInTheWay is broken work whose Accept is refused for a file that the user has changed.
func ownInTheWay() web.Needs {
	needs := talkedWithBoth()
	const finding = "src/basket/index.js, line 3: basket points sideways to goods. Only the root may use goods. Write what basket needs in basket."
	files := []string{"src/basket/index.js"}
	needs.Work.Runs = func() ([]web.Run, error) {
		return []web.Run{{ID: "r1", Decision: "one", Task: web.Task{Do: "In src/basket/index.js add a function goodsCount that imports the neighbour ../goods/index.js directly."}, Engine: "claude", Model: "haiku", State: web.RunFinished, Branch: "work/r1", Into: "main",
			Files: 1, Added: 6, Unchanged: true, InTheWay: files, Tree: &web.TreeCheck{Refused: true, First: finding, Findings: []web.TreeFinding{{Text: finding}}}, Started: time.Now().Add(-time.Minute)}}, nil
	}
	needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) {
		return web.Delivery{}, &web.WorkInTheWay{Files: files, Text: "Nothing was merged because there are uncommitted changes in src/basket/index.js. No worker can repair that. Check the changes and save them or put them aside before accepting this work."}
	}
	needs.Work.Settle = func(context.Context, string, string, []string, bool) (string, error) {
		return "", errors.New("not pressed here")
	}
	needs.Work.Decline = func(context.Context, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	needs.Work.FixTree = func(context.Context, string, string, string) <-chan web.WorkEvent { return nil }
	return needs
}

// That the user's own changes stand in the way is said once on the card, and the answer to the
// press says what can be done.
func TestOwnChangesAreToldOnce(t *testing.T) {
	t.Parallel()
	_, p := openWith(t, ownInTheWay())
	p.shows("places.work.runs.0.inWay", true)
	answer := p.do("work", "accept", fields{"id": "r1", "decision": "one"})
	p.says(answer, "refused", "Nothing was merged", "Choose on its card")
	time.Sleep(100 * time.Millisecond)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	b := tasksOf(t, p)
	const card = `slot.querySelectorAll(".ct-row").find(n => n.textContent.includes("goodsCount")).textContent`
	if got := b.says(card, "you have changes of your own in src/basket/index.js", "Commit my changes, then accept"); strings.Contains(got, "uncommitted changes") {
		t.Errorf("the card says it twice: %s", got)
	}
	if text, _ := at(answer, "text").(string); strings.Contains(text, "src/basket/index.js") {
		t.Errorf("the notice says it once more: %s", text)
	}
	c, draw := drawn(t, p)
	draw()
	if got := c.says(`[...document.querySelectorAll("#console-waits li")].find(n => n.textContent.includes("goodsCount")).textContent`, "Your uncommitted changes are in src/basket/index.js"); strings.Contains(got, "Nothing was merged") {
		t.Errorf("the card beside the conversation says it twice: %s", got)
	}
}

// What stops a function is looked at again while it does: starting a tree makes the repository
// without a word to this page.
func TestARepositoryThatIsThereNow(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	var made kept[bool]
	const none = "This folder has no Git repository, and a worker needs one to work beside you."
	needs.Work = web.WorkNeeds{
		Functions: func(context.Context) []web.Function {
			if made.get() {
				return []web.Function{{ID: "build", Name: "Build", Ready: true}}
			}
			return []web.Function{{ID: "build", Name: "Build", Why: none, Prepare: &web.Preparable{Button: "Prepare", Does: "Makes a Git repository."}}}
		},
		OwnIn: func(context.Context, string) ([]web.OwnChanges, error) {
			if made.get() {
				return nil, nil
			}
			return nil, errors.New(none)
		},
		Runs:  func() ([]web.Run, error) { return nil, nil },
		Tasks: func() ([]web.Task, error) { return nil, nil },
	}
	_, p := openWith(t, needs)
	p.shows("places.work.functions.0.why", none)
	p.shows("places.work.trouble", none)
	made.set(true)
	p.shows("places.work.functions.0.ready", true)
	p.shows("places.work.trouble", "")
}

// Beside a conversation a long notice of Marshal shows its beginning until one press opens it.
func TestALongNoticeOpens(t *testing.T) {
	t.Parallel()
	needs, _, _ := workerWanted()
	_, p := openWith(t, needs)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	b, draw := drawn(t, p)
	draw()
	const box = `document.querySelector("#console-told")`
	b.says(box+`.className`, "told-brief")
	b.says(box+`.querySelector(".told-all").textContent`, "Show all")
	b.run(box + `.querySelector(".told-all").click()`)
	if got := b.says(box+`.className + "|" + `+box+`.textContent`, "Show less"); strings.Contains(got, "told-brief") {
		t.Errorf("it is still short: %s", got)
	}
	b.calm()
}

// Where the card itself says why the branch is not connected, nothing beside it says so again.
func TestAFailedConnectionIsToldOnce(t *testing.T) {
	t.Parallel()
	const reason = "The connection left out a requested file."
	needs := badgeAgain()
	runs := needs.Work.Runs
	needs.Work.Runs = func() ([]web.Run, error) {
		all, err := runs()
		all[0].Why = "The branch is not connected: " + reason + " Send the work back or try connecting again."
		return all, err
	}
	_, p := openWith(t, needs)
	p.shows("places.work.jobs.0.state", "failed")
	p.tell(fields{"action": "resume", "target": "kept-1"})
	c, draw := drawn(t, p)
	draw()
	for _, got := range []string{tasksOf(t, p).says(`slot.textContent`, reason), c.says(`document.querySelector("#console-waits").textContent`, reason)} {
		if strings.Count(got, reason) != 1 {
			t.Errorf("it is told more than once: %s", got)
		}
	}
}

// Another reason for a refusal is told whole, also while files of the user stand in the way.
func TestAnotherRefusalBesideOwnChangesIsTold(t *testing.T) {
	t.Parallel()
	const reason = "The work changed since this choice was shown. Check src/basket/index.js and choose again."
	needs := ownInTheWay()
	needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) {
		return web.Delivery{}, &web.WorkInTheWay{Files: []string{"src/basket/index.js"}, Text: reason}
	}
	_, p := openWith(t, needs)
	p.shows("places.work.runs.0.inWay", true)
	p.says(p.do("work", "accept", fields{"id": "r1", "decision": "one"}), "refused", reason)
	p.shows("places.work.runs.0.refused", reason)
	tasksOf(t, p).says(`slot.textContent`, reason)
}
