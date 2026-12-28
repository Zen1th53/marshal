//go:build external

package web_test

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// TestTheOfferTakesNoClick lets the offer to study the project come when the first page is
// already read. A click that was aimed at the message box still lands there.
func TestTheOfferTakesNoClick(t *testing.T) {
	eachSize(t, "offer", func(t *testing.T, name string, phone bool) {
		states := make(chan web.TreeState, 2)
		states <- web.TreeState{Version: 1}
		needs := newOutside().needs()
		needs.Tree = web.TreeNeeds{Watch: func(context.Context) <-chan web.TreeState { return states }, Act: func(context.Context, web.TreeAction) error { return nil }}
		r := drawnIn(t, name, needs, "", phone, func() {
			states <- web.TreeState{Version: 2, Offer: web.TreeOffer{Show: true, Text: "I can study this project: how its folders use each other, and how new work fits in best.", Study: "Study this project", Later: "Not now"}}
		})
		if r.Tree == 0 || r.TreeSeen < r.Tree-4 {
			t.Errorf("%d of %d pixels of the offer can be seen", r.TreeSeen, r.Tree)
		}
		if r.Lands != "" {
			t.Errorf("the box went %d pixels, and a click on its old place hits %q", r.Moved, r.Lands)
		}
	})
}
