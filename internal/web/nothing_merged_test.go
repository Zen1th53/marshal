package web_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

const (
	sidewaysCart = "src/basket/cart.go, line 10: basket points sideways to goods. Only the root may use goods. Write what basket needs in basket."
	sidewaysTest = "src/basket/cart_test.go, line 7: basket points sideways to goods. Only the root may use goods. Write what basket needs in basket."
	cartRequest  = "src/main.go Connect goods selection to basket.Cart, pass product names to Cart.Display(), show its output and use Cart.Items() when placing orders."
	chooseFirst  = "Choose whether to connect the branch before merging."
	basketRow    = `slot.querySelectorAll(".ct-row").find(n => n.textContent.includes("Implement basket only"))`
	basketCard   = `[...document.querySelectorAll("#console-waits li")].find(n => n.textContent.includes("Implement basket only"))`
)

// basketWithBreaks is work that uses its neighbour, which the user ordered. Its worker also asks for
// a connection, and that is not offered beside the findings.
func basketWithBreaks() web.Run {
	return web.Run{ID: "r1", Decision: "found", Task: web.Task{Do: "Implement basket only. Shop interfaces: Go 1.22, standard library."}, Engine: "codex", Model: "gpt-6.3-astra", State: web.RunFinished, Branch: "work/r1", Into: "main",
		Files: 4, Added: 161, Removed: 2, Started: time.Now().Add(-time.Minute), Ended: time.Now(),
		Tree: &web.TreeCheck{Refused: true, First: sidewaysCart, Findings: []web.TreeFinding{{Text: sidewaysCart}, {Text: sidewaysTest}}}}
}

// acceptAsks is a window in which the first Accept of that work merges nothing: it only brings up
// the question whether to connect the branch, and the findings are not told with it.
func acceptAsks(run *kept[web.Run]) web.Needs {
	run.set(basketWithBreaks())
	needs := one(run)
	needs.Work.FixTree = func(context.Context, string, string, string) <-chan web.WorkEvent { return nil }
	needs.Work.GoOn = func(context.Context, string, string, web.WorkWith) <-chan web.WorkEvent { return nil }
	needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) {
		asks := basketWithBreaks()
		asks.Decision, asks.Tree, asks.Join, asks.JoinID = "asks", nil, cartRequest, "join-asks"
		run.set(asks)
		return web.Delivery{}, errors.New(chooseFirst)
	}
	return needs
}

// An Accept that only leads to a question says that nothing was merged, and what was found in the
// work stays on its card until the question is answered: in Tasks and beside the conversation.
func TestAnAcceptThatOnlyAsksSaysSo(t *testing.T) {
	t.Parallel()
	for _, place := range []string{"#console-section", "#console-waits"} {
		t.Run(place, func(t *testing.T) {
			t.Parallel()
			var run kept[web.Run]
			_, p := openWith(t, acceptAsks(&run))
			p.shows("places.work.runs.0.decision", "found")
			p.tell(fields{"action": "resume", "target": "kept-1"})
			b, draw := drawn(t, p)
			draw()
			if place == "#console-section" {
				b.run(`press(document.querySelector("#console-waits"), "Open in Tasks: Implement basket only. Shop interfaces: Go 1.22, standard library.")`)
				draw()
			}
			b.run(`[...document.querySelectorAll("` + place + ` button")].find(n => n.textContent.startsWith("Accept")).click()`)
			p.shows("places.work.runs.0.decision", "asks")
			for range 2 { // it stays however often the page is told something new
				draw()
				got := b.says(`document.querySelector("`+place+`").textContent`, "Nothing was merged yet", sidewaysCart, sidewaysTest, cartRequest, "Connect the branch", "Keep separate")
				if strings.Contains(got, "No worker can settle this") || strings.Count(got, sidewaysCart) != 1 || strings.Index(got, "Nothing was merged yet") > strings.Index(got, cartRequest) {
					t.Errorf("the card says %s", got)
				}
				now := run.get()
				now.Files++
				run.set(now)
				p.shows("places.work.runs.0.files", float64(now.Files))
			}
			b.calm()
		})
	}
}

// A run that says by itself what was found, in the words its worker gets, is told once, and still
// before what its worker asks for.
func TestWhatTheRunSaysItselfIsToldOnce(t *testing.T) {
	t.Parallel()
	var run kept[web.Run]
	needs := acceptAsks(&run)
	accept := needs.Work.Accept
	needs.Work.Accept = func(ctx context.Context, id, conversation, decision string) (web.Delivery, error) {
		d, err := accept(ctx, id, conversation, decision)
		asks := run.get()
		asks.Why = "Nothing was merged yet. Press Connect the branch or Keep separate, then Accept. The work still has what the check found:\n" + ownWords(sidewaysCart) + "\n" + ownWords(sidewaysTest)
		run.set(asks)
		return d, err
	}
	_, p := openWith(t, needs)
	p.shows("places.work.runs.0.decision", "found")
	p.says(p.do("work", "accept", fields{"id": "r1", "decision": "found"}), "refused")
	p.shows("places.work.runs.0.decision", "asks")
	c, _ := drawn(t, p)
	theirPlace, _, _ := strings.Cut(sidewaysCart, ": ")
	for on, row := range map[*browser]string{tasksOf(t, p): basketRow, c: basketCard} {
		got := on.says(row+`.textContent`, "Nothing was merged yet", ownWords(sidewaysTest), cartRequest)
		if strings.Count(got, "Nothing was merged yet") != 1 || strings.Count(got, theirPlace) != 1 || strings.Index(got, theirPlace) > strings.Index(got, cartRequest) {
			t.Errorf("the card says %s", got)
		}
		on.calm()
	}
}

// ownWords is a finding as a run tells it: the place, and then what is wrong without the name of
// the branch.
func ownWords(finding string) string {
	place, text, _ := strings.Cut(finding, ": ")
	_, wrong, _ := strings.Cut(text, " ")
	return place + " " + wrong
}

// Once the question is answered the card speaks of the work as it is then.
func TestAnAnsweredQuestionIsNotAskedAnyMore(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*web.Run){
		"kept separate": func(r *web.Run) { *r = basketWithBreaks(); r.Decision = "separate" },
		"being connected": func(r *web.Run) {
			r.Decision, r.Join, r.JoinID, r.Joining = "joining", "", "", true
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var run kept[web.Run]
			_, p := openWith(t, acceptAsks(&run))
			p.shows("places.work.runs.0.decision", "found")
			p.says(p.do("work", "accept", fields{"id": "r1", "decision": "found"}), "refused", chooseFirst)
			p.shows("places.work.runs.0.decision", "asks")
			now := run.get()
			change(&now)
			run.set(now)
			p.shows("places.work.runs.0.decision", now.Decision)
			if got := tasksOf(t, p).run(basketRow + `.textContent`).String(); strings.Contains(got, "Nothing was merged yet") || strings.Contains(got, "could not be taken in") || now.Tree != nil != strings.Contains(got, sidewaysCart) {
				t.Errorf("the card says %s", got)
			}
			c, _ := drawn(t, p)
			if got := c.run(`document.querySelector("#console-waits").textContent`).String(); strings.Contains(got, "Nothing was merged yet") {
				t.Errorf("beside the conversation it says %s", got)
			}
		})
	}
}

// What breaks the build is the first thing on a card, before what else its worker asks for.
func TestTheBuildErrorStandsFirst(t *testing.T) {
	t.Parallel()
	const child = "node.json Create the root card and list price as a direct child."
	for name, c := range map[string]struct {
		change        func(*web.Run)
		error, wishes string
	}{
		"waits for its connection": {func(r *web.Run) {
			r.Join, r.JoinID = "main.go Pass price.Total to web.Handler and import the price package.\n"+child, "join-1"
			r.Why = "The project does not build with this work: web/web.go:20:64: not enough arguments in call to price.Total. The worker also asks for a change in web/web.go, which belongs to another branch. Marshal does not make it by itself: order it too, or the project does not build with this work. What is to change stands at the end of the report."
		}, "web/web.go:20:64", "main.go Pass price.Total"},
		"kept separate": {func(r *web.Run) {
			r.Join, r.CanUndoJoin = "price/node.json Create the price card listing discount as a child.", true
			r.Why = "The project does not build with this work: price/price_test.go:10:59: not enough arguments in call to Total."
		}, "price/price_test.go:10:59", "price/node.json Create"},
		"connected": {func(r *web.Run) {
			r.Join, r.CanUndoJoin = "price/price.go add gift.Fee(wrapped) to the total returned by Total, with the wrapped count passed in as a new argument", true
			r.Connected = "go build ./... fails in web/web.go, which calls price.Total with two arguments."
			r.Why = "The project does not build with this connection: web/web.go:7:40: not enough arguments in call to price.Total."
		}, "web/web.go:7:40", "price/price.go add gift.Fee"},
		"beside what could not be checked": {func(r *web.Run) {
			const unclear = "site/badge/index.test.ts, line 2: Could not check what is loaded here."
			r.Tree = &web.TreeCheck{Unclear: true, First: unclear, Findings: []web.TreeFinding{{Text: unclear, Unknown: true}}}
			r.Why = "The project does not build with this work: web/web.go:7:40: not enough arguments in call to price.Total."
		}, "web/web.go:7:40", "Not checked"},
		"sent back": {func(r *web.Run) {
			r.Unchanged = true
			r.Why = "The project does not build with this work: web/web.go:7:40: not enough arguments in call to price.Total."
		}, "web/web.go:7:40", "It was sent back"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var run kept[web.Run]
			now := unbuilt()
			c.change(&now)
			run.set(now)
			_, p := openWith(t, one(&run))
			p.shows("places.work.runs.0.decision", "unbuilt")
			chat, _ := drawn(t, p)
			for on, row := range map[*browser]string{
				tasksOf(t, p): `slot.querySelectorAll(".ct-row").find(n => n.textContent.includes("Under price add"))`,
				chat:          `[...document.querySelectorAll("#console-waits li")].find(n => n.textContent.includes("Under price add"))`,
			} {
				got := on.says(row+`.textContent`, c.error, c.wishes)
				if strings.Index(got, c.error) > strings.Index(got, c.wishes) || strings.Count(got, c.error) != 1 {
					t.Errorf("the card says %s", got)
				}
				on.calm()
			}
		})
	}
}

const rebuiltLine = "Merge of “Grow the branch tools/stars: a Python function stars(name)” has to wait: The connection no longer fits. Your branch main changed after it was made, so nothing was merged. Marshal started to make the connection again. The card of this work says how that ended, and you can choose Accept there."

// A connection that Marshal makes again by itself is no error in Logs and nothing to look at in
// Activity, and it is no merge either. A merge that failed is still one.
func TestAConnectionMadeAgainIsNotRed(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Logs.LastLines = func(int) ([]web.LogLine, error) {
		return []web.LogLine{{Time: time.Now(), Kind: "merge", Text: rebuiltLine},
			{Time: time.Now(), Kind: "merge", Text: "Merge of “A badge” failed: Git could not merge this work."}}, nil
	}
	_, p := openWith(t, needs)
	board := p.shows("activity.0.tone", "bad")
	if got := at(board, "activity.1.tone"); got != "" {
		t.Errorf("the connection that is made again is %v", got)
	}
}
