package web_test

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// The room for the offer to study the project is made in the same step in which the offer comes.
// A browser that is busy says only later that something has grown, and a click in between would
// hit the offer. The browser of this test never says it.
func TestTheOfferHasItsRoomAtOnce(t *testing.T) {
	t.Parallel()
	states := make(chan web.TreeState, 1)
	needs := newOutside().needs()
	needs.Tree = web.TreeNeeds{Watch: func(context.Context) <-chan web.TreeState { return states }, Act: func(context.Context, web.TreeAction) error { return nil }}
	states <- web.TreeState{Version: 1}
	_, p := openWith(t, needs)
	p.shows("places.tree.Version", 1.0)
	b, feed := drawn(t, p)
	room := func() string {
		return b.run(`document.getElementById("console-shell").style["--tree-room"] || ""`).String()
	}
	b.run(`Object.defineProperty(document.getElementById("console-tree"), "offsetHeight", {get() { return this.textContent.includes("Not now") ? 96 : 0; }})`)
	states <- web.TreeState{Version: 2, Offer: web.TreeOffer{Show: true, Text: "I can study this project.", Study: "Study this project", Later: "Not now"}}
	p.shows("places.tree.Offer.Show", true)
	feed()
	b.says(`document.getElementById("console-tree").textContent`, "Study this project")
	if got := room(); got != "96px" {
		t.Errorf("the offer is there, and the room for it is %q", got)
	}
	states <- web.TreeState{Version: 3}
	p.shows("places.tree.Offer.Show", false)
	feed()
	if got := room(); got != "0px" {
		t.Errorf("the offer is gone, and its room is %q", got)
	}
	b.calm()
}
