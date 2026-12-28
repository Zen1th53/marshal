//go:build unix

package work

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
)

// The played shop of the walk after price/gift was grown: Marshal wrote the card of price itself.
var giftFee = attempt{
	folder: "price/gift", order: "A giftfee for each wrapped piece",
	project: map[string]string{
		"go.mod":          "module example.invalid/shop\n\ngo 1.22\n",
		"node.json":       `{"address":"","does":"Runs the shop.","children":["price","web"]}` + "\n",
		"main.go":         "// Command shop shows prices.\npackage main\n\nimport \"example.invalid/shop/web\"\n\nfunc main() { web.Show() }\n",
		"price/price.go":  "// Package price works out what a customer pays.\npackage price\n\n// Total is the price of n pieces.\nfunc Total(cents, n int) int { return cents * n }\n",
		"price/node.json": "{\n  \"address\": \"price\",\n  \"does\": \"Works out what a customer pays.\",\n  \"children\": [\n    \"gift\"\n  ]\n}\n",
		"web/node.json":   `{"address":"web","does":"Shows prices.","children":[]}` + "\n",
		"web/web.go":      "// Package web shows prices.\npackage web\n\nimport \"example.invalid/shop/price\"\n\n// Show prints a price.\nfunc Show() { println(price.Total(350, 2)) }\n",
	},
	worker: map[string]string{
		"price/gift/node.json": "{\n  \"address\": \"price/gift\",\n  \"does\": \"A giftfee for each wrapped piece\",\n  \"children\": []\n}\n",
		"price/gift/gift.go":   "// Package gift is the fee for wrapping.\npackage gift\n\n// Fee is 200 cents for each wrapped piece.\nfunc Fee(wrapped int) int { return 200 * wrapped }\n",
	},
	join:  []string{"price/price.go add gift.Fee(wrapped) to the total returned by Total, with the wrapped count passed in as a new argument"},
	turns: []map[string]string{{"price/price.go": "// Package price works out what a customer pays.\npackage price\n\nimport \"example.invalid/shop/price/gift\"\n\n// Total is the price of n pieces, with the fee for those that are wrapped.\nfunc Total(cents, n, wrapped int) int { return cents*n + gift.Fee(wrapped) }\n"}},
	says:  "`go build ./...` fails in web/web.go, which calls price.Total with two arguments.",
}

// The engine wrote the card of price again, on one line. That was refused as a change nobody asked for.
func TestACardInAnotherLayoutIsNoChange(t *testing.T) {
	const oneLine = `{"address":"price","does":"Works out what a customer pays.","children":["gift"]}` + "\n"
	also := func(edits map[string]string) attempt { return giftFee.after(with(giftFee.turns[0], edits)) }
	t.Run("connected", func(t *testing.T) {
		h, r, _, last := also(map[string]string{"price/node.json": oneLine}).connect(t)
		runs, err := h.SavedRuns()
		if err != nil || last.Kind != Finished || !strings.Contains(runs[0].Why, "does not build with this connection: web/web.go") {
			t.Fatal("not connected: ", last.Text, runs, err)
		}
		if _, _, err := h.Decide(t.Context(), "run", runs[0].Decision, true, "", nil); err != nil {
			t.Fatal(err)
		}
		main := r.files[r.refs["main"]]
		if main["price/node.json"] != giftFee.project["price/node.json"] || main["price/price.go"] != giftFee.turns[0]["price/price.go"] {
			t.Errorf("the card is now %q", main["price/node.json"])
		}
	})
	for name, edits := range map[string]map[string]string{
		"another address": {"price/node.json": strings.Replace(oneLine, `"price"`, `"cost"`, 1)},
		"another child":   {"price/node.json": strings.Replace(oneLine, `"gift"`, `"gift","stamp"`, 1)},
		"a new field":     {"price/node.json": strings.Replace(oneLine, `"does"`, `"imports":[],"does"`, 1)},
		"a broken card":   {"price/node.json": oneLine[1:]},
		"another file":    {"price/node.json": oneLine, "web/web.go": "package web\n\nfunc Show() {}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, _, last := also(edits).connect(t)
			file := "price/node.json"
			if edits["web/web.go"] != "" {
				file = "web/web.go"
			}
			if last.Kind != Failed || !strings.Contains(last.Text, file) || strings.Contains(last.Text, "try again") {
				t.Errorf("%s: %q", last.Kind, last.Text)
			}
		})
	}
}

// Two workers want a line in the same file, as in the walk.
var secondThing = attempt{
	folder: "beta", order: "Make secondthing",
	project: map[string]string{"main.js": "import './screens/shop.js'\n", "node.json": `{"address":"","does":"Runs.","children":["screens","alpha","beta"]}`,
		"screens/node.json": `{"address":"screens","children":[]}`, "screens/shop.js": "export const shop = 1\n", "alpha/node.json": `{"address":"alpha","children":[]}`},
	worker: map[string]string{"beta/node.json": `{"address":"beta","children":[]}`, "beta/index.js": "export function beta() { return 2 }\n"},
	join:   []string{"main.js imports beta from ./beta/index.js and calls it"},
	turns:  []map[string]string{{"main.js": betaCalled}, {"main.js": betaCalled}, {"main.js": bothCalled}},
	says:   "Both are called now.",
}

const (
	alphaCalled = "import './screens/shop.js'\nimport { alpha } from './alpha/index.js'\nalpha()\n"
	betaCalled  = "import './screens/shop.js'\nimport { beta } from './beta/index.js'\nbeta()\n"
	bothCalled  = "import './screens/shop.js'\nimport { alpha } from './alpha/index.js'\nimport { beta } from './beta/index.js'\nalpha()\nbeta()\n"
)

// The first branch was accepted, and Accept on the second seemed to do nothing: its connection was
// made again, and the card did not say so.
func TestAConnectionThatWasMadeAgainSaysSo(t *testing.T) {
	const again = "Your branch main changed after this branch was connected, so Marshal made the connection again. Your Accept has merged nothing yet."
	rebuilt := func(t *testing.T, c attempt) (*Head, *history, Run) {
		t.Helper()
		h, r, _, last := c.connect(t)
		runs, err := h.SavedRuns()
		if err != nil || last.Kind != Finished || strings.Contains(runs[0].Why, "again") || runs[0].Connected.Again {
			t.Fatal(last, runs, err)
		}
		first := maps.Clone(c.project)
		first["main.js"], first["alpha/index.js"] = alphaCalled, "export function alpha() { return 1 }\n"
		r.files["first"], r.refs["main"] = first, "first"
		var mu sync.Mutex
		var told []Happening
		h.wait.Wait() // the first job is over, so nobody reads this now
		h.needs.Happened = func(n Happening) { mu.Lock(); defer mu.Unlock(); told = append(told, n) }
		_, _, err = h.Decide(t.Context(), "run", runs[0].Decision, true, "", nil)
		if err == nil || !strings.Contains(err.Error(), "no longer fits") {
			t.Fatal(err)
		}
		h.wait.Wait()
		// The page and the list of what happened keep this sentence when it is over.
		mu.Lock()
		if last := told[len(told)-1]; strings.Contains(err.Error(), "is rebuilding") || !strings.Contains(err.Error(), "nothing was merged") || last.What != "join" || strings.Contains(last.Text, "rebuilding") {
			t.Errorf("it is over, and still told: %q %+v", err, told)
		}
		// The list of what went wrong counted this as an error.
		if !errors.Is(err, ErrConnectingAgain) || slices.ContainsFunc(told, func(n Happening) bool { return n.What == "merge" && !strings.HasPrefix(n.Text, "has to wait: ") }) {
			t.Errorf("nothing went wrong, and it is told as a failure: %+v", told)
		}
		mu.Unlock()
		for _, j := range h.Jobs() {
			if j.What == "join" {
				t.Error("still being connected: ", j)
			}
		}
		later := connected(h.needs) // as after a restart
		t.Cleanup(later.Close)
		later.workers.Git = h.workers.Git
		if runs, err = later.SavedRuns(); err != nil {
			t.Fatal(err)
		}
		return h, r, runs[0]
	}
	t.Run("and is accepted then", func(t *testing.T) {
		h, r, run := rebuilt(t, secondThing)
		if run.Connected == nil || !run.Connected.Again || !strings.HasPrefix(run.Why, again) || !strings.Contains(run.Why, notBuilt) {
			t.Errorf("%+v %q", run.Connected, run.Why)
		}
		if _, _, err := h.Decide(t.Context(), "run", run.Decision, true, "", nil); err != nil {
			t.Fatal(err)
		}
		runs, err := h.SavedRuns()
		if got := r.files[r.refs["main"]]["main.js"]; err != nil || got != bothCalled || strings.Contains(runs[0].Why, "merged nothing") {
			t.Error(got, runs, err)
		}
	})
	t.Run("and is taken back", func(t *testing.T) {
		h, _, run := rebuilt(t, secondThing)
		if err := h.UndoJoin("run", run.Decision); err != nil {
			t.Fatal(err)
		}
		if runs, err := h.SavedRuns(); err != nil || strings.Contains(runs[0].Why, "again") {
			t.Error(runs, err)
		}
	})
	t.Run("but not made", func(t *testing.T) {
		_, _, run := rebuilt(t, secondThing.after(map[string]string{"main.js": betaCalled}))
		if run.Connected == nil || !run.Connected.Again || run.Connection == nil || !strings.HasPrefix(run.Why, "Your branch main changed after this branch was connected, so Marshal tried to make the connection again. Your Accept has merged nothing yet. The branch is not connected: ") {
			t.Errorf("%+v %q", run.Connected, run.Why)
		}
	})
}
