//go:build external

package web_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// readMap measures the map as a reader sees it, after DO has pressed something there.
const readMap = `async () => {
  const named = (s, n) => [...document.querySelectorAll(s)].filter(e => (e.getAttribute("aria-label") || e.textContent).startsWith(n));
  const press = e => e.dispatchEvent(new MouseEvent("click", {bubbles: true}));
  DO
  await wait(900);
  for (const a of document.getAnimations()) if (Number.isFinite(a.effect.getComputedTiming().endTime)) a.finish();
  const high = s => Math.min(...[...document.querySelectorAll(s)].map(t => parseFloat(getComputedStyle(t).fontSize) * t.getScreenCTM().a));
  const missed = [];
  for (const g of document.querySelectorAll(".ca-group")) {
    g.querySelector("text").scrollIntoView({block: "center", behavior: "instant"});
    const r = g.querySelector("text").getBoundingClientRect();
    const at = document.querySelector(".ca-stage").getBoundingClientRect(); // on a phone the whole window shows a piece of it
    if (r.width && r.top > at.top && r.bottom < at.bottom && !g.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2))) missed.push(g.querySelector("text").textContent);
  }
  document.querySelector(innerWidth < 500 && !document.querySelector(".ca-results button") ? ".ca-graph" : ".ca-head").scrollIntoView({behavior: "instant"});
  const split = [];
  for (const el of document.querySelectorAll(".ca-inside *, .ca-results *")) for (const node of el.childNodes) {
    if (node.nodeType !== 3) continue;
    for (const word of node.data.matchAll(/[^\s\/.,:·_-]+/g)) { const r = document.createRange(); r.setStart(node, word.index); r.setEnd(node, word.index + word[0].length); if (word[0].length < 24 && r.getClientRects().length > 1) split.push(word[0]); }
  }
  return {Tree: Math.round(document.querySelector("#console-map .tree-card")?.getBoundingClientRect().height || 0), Lines: document.querySelectorAll(".ca-edge").length, Smallest: high(".ca-node .ca-box ~ text:not(.ca-kind)"), AreaName: high(".ca-group text"), Missed: missed, Beside: document.querySelector(".ca-inside").innerText, Split: split};
}`

// largeDrawn draws the large map at one size after some presses.
func largeDrawn(t *testing.T, name, do string, accepted, phone bool) room {
	t.Helper()
	defer func(was string) { moreOfRoom = was }(moreOfRoom)
	moreOfRoom = strings.Replace(readMap, "DO", do, 1)
	needs := talkedWithBoth()
	needs.Tree = treeIs(web.TreeState{Offer: web.TreeOffer{Show: strings.HasPrefix(name, "window"), Text: "I can study this project: how its folders use each other, and how new work fits in best.", Study: "Study this project", Later: "Not now"}})
	needs.Map = web.MapNeeds{Show: largeMap(t, accepted), Accept: func(int, string) error { return nil },
		Conform:    func(context.Context, string) (web.MapReport, error) { return web.MapReport{Matches: true}, nil },
		CreateWith: func(context.Context, string, web.MapBuilder) <-chan web.MapEvent { return nil },
		Point:      func(context.Context, web.Selection, string) (web.Pointed, error) { return web.Pointed{}, nil },
		Files: func(string, bool) ([]string, error) {
			return []string{"config/allconfig/allconfig.go", "config/allconfig/alldecoders.go", "config/commonConfig.go", "config/security/securityConfig.go", "langs/language.go"}, nil
		},
		Functions: func() (map[string][]web.PartFunction, error) {
			if !accepted {
				return nil, nil
			}
			return map[string][]web.PartFunction{"settings": {{ID: "f1", Title: "Loads the configuration of every language and module", Status: "works"}, {ID: "f2", Title: "Applies the security limits", Status: "partial"}}}, nil
		}}
	r := drawnAt(t, name, needs, "kept-1", "architecture", phone, nil)
	t.Logf("%s: %d lines, the smallest name of a part is %.1f pixels high, of an area %.1f; a press misses %q; broken words %q", name, r.Lines, r.Smallest, r.AreaName, r.Missed, r.Split)
	return r
}

const pressArea = `press(named(".ca-group", "Area Building the site")[0]);`

// TestLargeMapDrawn: the first sight of a large map can be read, on every screen.
func TestLargeMapDrawn(t *testing.T) {
	defer func(was [2]string) { wideSize = was }(wideSize)
	for size, wide := range map[string][2]string{"1440": {"1440", "900"}, "2560": {"2560", "1600"}, "390": {}} {
		for name, do := range map[string]string{
			"first":  "",
			"area":   pressArea,
			"part":   `press(named(".ca-node", "Settings and languages")[0]);`,
			"files":  `press(named(".ca-node", "Settings and languages")[0]); await wait(400); const beside = document.querySelector("aside"); beside.scrollTop = 99999;`,
			"help":   `press(named("button", "How to use the map")[0]); await wait(300); document.querySelector(".ca-pop").scrollTop = 99999;`,
			"line":   `press(named(".ca-edge", "Site builder")[0]);`,
			"off":    `press(named(".ca-layer", "Show all connections")[0]);`,
			"inside": `press(named(".ca-node", "Site builder")[0]);`,
			"window": `press(named("button", "Full window")[0]);`,
			"find":   `const f = document.querySelector(".cv-find"); f.value = "publ"; f.oninput();`,
		} {
			t.Run(name+"/"+size, func(t *testing.T) {
				if size != "390" {
					wideSize = wide
				}
				r := largeDrawn(t, name+"-"+size, do, name == "part" || name == "files", size == "390")
				if name != "find" && name != "help" && len(r.Missed) > 0 { // the list lies over the map until it is closed
					t.Errorf("a press on the names %q hits something else", r.Missed)
				}
				if name != "inside" && (r.Smallest < 11 || r.AreaName < 11) {
					t.Errorf("the names are %.1f and %.1f pixels high", r.Smallest, r.AreaName)
				}
				if r.Tree > 0 {
					t.Error("the offer to study the project stands over the map")
				}
				if len(r.Split) > 0 {
					t.Errorf("broken words: %q", r.Split)
				}
			})
		}
	}
}
