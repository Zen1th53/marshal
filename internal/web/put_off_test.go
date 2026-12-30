package web_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// The study that was put off can be begun from the page of the map as long as there is no map,
// also after a reload and a restart. Once there is one, it waits in the menu of the map alone.
func TestAStudyPutOffStaysWithoutAMap(t *testing.T) {
	offer := web.TreeOffer{Show: true, Text: "I can study this project.", Study: "Study this project", Later: "Not now"}
	put := offer
	put.Show = false
	var drawn atomic.Bool
	start := func(first web.TreeState) (chan web.TreeState, chan web.TreeAction, *page) {
		states, clicks := make(chan web.TreeState, 1), make(chan web.TreeAction, 8)
		states <- first
		n := newOutside().needs()
		n.Tree = web.TreeNeeds{
			Watch: func(context.Context) <-chan web.TreeState { return states },
			Act:   func(_ context.Context, a web.TreeAction) error { clicks <- a; return nil },
		}
		n.Map.Show = func(web.MapLook) (web.Drawing, error) {
			if !drawn.Load() {
				return web.Drawing{}, web.ErrNoMap
			}
			return web.Drawing{Revision: 1, Digest: "one", Parts: []web.MapBox{{ID: "shop", Name: "Shop"}}}, nil
		}
		_, p := openWith(t, n)
		p.shows("places.map.state", "none")
		p.shows("places.tree.Version", first.Version)
		return states, clicks, p
	}
	view := func(p *page) (*browser, func()) {
		b := newBrowser(t)
		feed := b.whole(p)
		for range 3 {
			feed()
			b.run("timers()")
		}
		b.run(`globalThis.chatTree = document.querySelector("#console-tree"); globalThis.arch = document.querySelector("#console-map");
			document.querySelector('[data-section="architecture"]').click()`)
		feed()
		return b, feed
	}
	pressed := func(clicks chan web.TreeAction, kind string, version int) {
		t.Helper()
		select {
		case a := <-clicks:
			if a.Kind != kind || a.Version != version {
				t.Fatalf("the press was %+v", a)
			}
		default:
			t.Fatalf("no press of %s arrived", kind)
		}
	}
	// once tells that the way back is there one time, without the question, and begins the study.
	once := func(b *browser, clicks chan web.TreeAction, version int) {
		t.Helper()
		text := b.says(`arch.textContent`, "No architecture yet")
		if strings.Count(text, offer.Study) != 1 || strings.Contains(text, offer.Later) {
			t.Fatalf("after Not now the page of the map says %q", text)
		}
		if chat := b.run(`chatTree.textContent`).String(); chat != "" {
			t.Fatalf("the offer that was put off stands over the conversation: %q", chat)
		}
		b.run(`press(arch, "` + offer.Study + `")`)
		pressed(clicks, "study", version)
	}

	states, clicks, p := start(web.TreeState{Version: 1, Offer: offer})
	b, feed := view(p)
	b.run(`press(arch, "Not now")`)
	pressed(clicks, "later", 1)
	states <- web.TreeState{Version: 2, Offer: put}
	p.shows("places.tree.Version", 2)
	feed()
	once(b, clicks, 2)
	b, _ = view(p) // a reload
	once(b, clicks, 2)
	states, clicks, p = start(web.TreeState{Version: 1, Offer: put}) // a restart
	b, feed = view(p)
	once(b, clicks, 1)

	// A study that did not come to its end has its own button, and that is enough.
	for i, ended := range []web.TreeState{{Progress: "Stopped.", Offer: put}, {Failure: "The engine did not answer.", Offer: put}} {
		ended.Version = i + 2
		states <- ended
		p.shows("places.tree.Version", ended.Version)
		feed()
		if text := b.says(`arch.textContent`, "Study again"); strings.Contains(text, offer.Study) {
			t.Fatalf("the study is offered twice: %q", text)
		}
	}
	states <- web.TreeState{Version: 4, Offer: put}
	p.shows("places.tree.Version", 4)
	feed()
	once(b, clicks, 4)

	// A map comes, and nothing else changes: the offer goes into its menu.
	drawn.Store(true)
	p.shows("places.map.state", "map")
	feed()
	b.says(`arch.textContent`, "Shop")
	if text := b.run(`arch.textContent`).String(); strings.Contains(text, offer.Study) {
		t.Fatalf("the offer that was put off stands over the map: %q", text)
	}
	b.run(`press(arch, "How to use the map")`)
	b.run(`press(arch, "` + offer.Study + `")`)
	pressed(clicks, "study", 4)
	b.calm()
}
