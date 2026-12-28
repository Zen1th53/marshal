package web_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// What an engine wrote at its end when it did not connect a gift wrap fee to the price of a shop.
const refusedSignature = "Created `price/node.json` and listed `gift_wrap` as a child.\n\n" +
	"**The code connection is blocked by conflicting requirements.** The exact three-argument `Total` signature would break existing two-argument calls in `price/price_test.go` and `web/web.go`. Neither file is authorized for changes, and the request prohibits a variadic argument or second function.\n\n" +
	"I left `price/price.go` unchanged to preserve compilation.\n\n**Checks passed:** `go build ./...` and `go test ./...`.\n\n" +
	"**Missing connection:** Please authorize changes to `price/price_test.go` and `web/web.go` so I can pass `0` for wrapped pieces and implement the exact requested signature.\n\nNo commits or branch switches were made."

const giftWrapRequests = "price/node.json Create the parent card and list gift_wrap as a child.\nprice/price.go Change Total to exactly func Total(p store.Product, n int, wrapped int) int and add gift_wrap.Fee(wrapped) to the taxed total. No variadic argument or second function."

const giftWrapOrder = "Under price add a new folder gift_wrap: a Go function that gives 200 cents for each wrapped piece."

// refusedGiftWrap is that work as Marshal tells of it: the branch waits to be connected.
func refusedGiftWrap() web.Run {
	return web.Run{ID: "r1", Decision: "again", JoinID: "join-again", Task: web.Task{Do: giftWrapOrder}, Engine: "codex", Model: "gpt-6.3-astra", State: web.RunFinished, Branch: "work/r1", Into: "main",
		Files: 3, Added: 16, Removed: 1, Started: time.Now().Add(-time.Minute), Join: giftWrapRequests, Connected: refusedSignature,
		Why: "The branch is not connected: The parent still needs a call or registration. Send the work back or keep it separate."}
}

func one(run *kept[web.Run]) web.Needs {
	needs := talkedWithBoth()
	needs.Work.Runs = func() ([]web.Run, error) { return []web.Run{run.get()}, nil }
	needs.Work.JoinBranch = func(context.Context, string, string, string, bool) error { return nil }
	needs.Work.UndoJoin = func(context.Context, string, string) error { return nil }
	needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	needs.Work.Decline = func(context.Context, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	needs.Work.Diff = func(context.Context, string) (web.Diff, error) { return web.Diff{}, nil }
	return needs
}

const toConnect, hasConnected = "The engine that was to connect it says", "The engine that connected it says"

// opened draws Tasks with the run opened, as one press on it does, and gives what the opened part says.
func opened(t *testing.T, p *page) string {
	t.Helper()
	b := tasksOf(t, p)
	detail, err := json.Marshal(p.json("GET", "/api/places/work?run=r1", nil))
	if err != nil {
		t.Fatal(err)
	}
	b.run(`for (const path of ["/api/places/work?run=r1", "/api/places/work?what=drift&run=r1"]) answers[path] = ` + string(detail) + `;`)
	b.run(`slot.querySelectorAll(".ct-row").find(n => n.textContent.includes("gives 200 cents")).children[0].click()`)
	return b.says(`slot.querySelector(".ct-fold").textContent`, "What the worker says")
}

// Who did not connect the branch is not called the one that did: on the card, in the opened run
// and beside the conversation.
func TestARefusedConnectionIsNotCalledOne(t *testing.T) {
	t.Parallel()
	refused := refusedGiftWrap()
	refused.Report = "The fee is in price/gift_wrap."
	var run kept[web.Run]
	run.set(refused)
	_, p := openWith(t, one(&run))
	p.shows("places.work.runs.0.join", giftWrapRequests)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	c, draw := drawn(t, p)
	draw()
	for where, got := range map[string]string{
		"the card":                tasksOf(t, p).says(`slot.textContent`, "would break existing two-argument calls"),
		"the opened run":          opened(t, p),
		"beside the conversation": c.says(`document.querySelector("#console-waits").textContent`, "would break existing two-argument calls"),
	} {
		if !strings.Contains(got, toConnect) || strings.Contains(got, hasConnected) {
			t.Errorf("%s: %s", where, got)
		}
	}
}

// A connection that was made stays one that was made, before an Accept, after it and after a Decline.
func TestAMadeConnectionIsCalledOne(t *testing.T) {
	t.Parallel()
	made := refusedGiftWrap()
	made.Report, made.Why, made.Connected, made.CanUndoJoin = "The fee is in price/gift_wrap.", "", "Connected price to gift_wrap.", true
	accepted := made
	accepted.State, accepted.CanUndoJoin, accepted.Join = web.RunAccepted, false, ""
	declined := accepted
	declined.State = web.RunDeclined
	for _, now := range []web.Run{made, accepted, declined} {
		var run kept[web.Run]
		run.set(now)
		_, p := openWith(t, one(&run))
		p.shows("places.work.runs.0.state", now.State)
		if got := opened(t, p); !strings.Contains(got, hasConnected) || strings.Contains(got, toConnect) {
			t.Errorf("%s: %s", now.State, got)
		}
	}
}

// Another try is under way after a refusal: what the earlier engine wrote is not said of this one,
// and it is there again if this try leaves it as it was.
func TestAnEarlierTryIsNotHeardWhileAnotherConnects(t *testing.T) {
	t.Parallel()
	refused := refusedGiftWrap()
	refused.Report = "The fee is in price/gift_wrap."
	connecting := refused
	connecting.Why, connecting.Join, connecting.JoinID, connecting.Joining, connecting.CanUndoJoin = "", "", "", true, true
	var run kept[web.Run]
	run.set(connecting)
	_, p := openWith(t, one(&run))
	p.shows("places.work.runs.0.joining", true)
	p.tell(fields{"action": "resume", "target": "kept-1"})
	c, draw := drawn(t, p)
	draw()
	for where, got := range map[string]string{
		"the card":                tasksOf(t, p).says(`slot.textContent`, "Connecting the branch"),
		"the opened run":          opened(t, p),
		"beside the conversation": c.says(`document.querySelector("#console-waits")?.textContent || ""`),
	} {
		if strings.Contains(got, "would break existing two-argument calls") {
			t.Errorf("%s: %s", where, got)
		}
	}
	run.set(refused)
	p.shows("places.work.runs.0.joining", false)
	if got := opened(t, p); !strings.Contains(got, toConnect) {
		t.Errorf("the words are gone: %s", got)
	}
}
