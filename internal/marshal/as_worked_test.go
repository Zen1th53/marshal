package marshal

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// playing is trees.play with some of its lines changed, for the project that is open.
func (w *wood) playing(changes ...string) {
	w.Helper()
	plain, err := os.ReadFile("trees.play")
	if err != nil {
		w.Fatal(err)
	}
	text := string(plain)
	for i := 0; i < len(changes); i += 2 {
		if !strings.Contains(text, changes[i]) {
			w.Fatalf("trees.play has no %q", changes[i])
		}
		text = strings.Replace(text, changes[i], changes[i+1], 1)
	}
	script := filepath.Join(w.TempDir(), "changed.play")
	if err := os.WriteFile(script, []byte(text), 0o600); err != nil {
		w.Fatal(err)
	}
	w.Setenv("MARSHAL_PLAYED_ENGINE", script)
	w.restart()
}

// A real worker asked to be connected by the card of its own folder, a new one or a change of the
// one that is there. Both are connections, and the work is merged with them.
func TestBranchIsConnectedByACard(t *testing.T) {
	const writes = "  edit: main.js\n    | import './screens/shop.js'\n    | import './screens/counter.js'\n"
	const file, card = "screens/node.json", `{"address":"screens","does":"Shows the shop and gives refunds.","children":[]}`
	for name, before := range map[string]string{
		"a new file":        "",
		"a file of its own": `{"address":"screens","does":"Shows the shop.","children":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			w := plant(t, tangled)
			if before != "" {
				w.write(file, before+"\n")
				w.commit()
			}
			w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
			w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
			w.playing("    head: refunds\n", "    head: screens\n", "  edit: refunds/index.js\n", "  edit: screens/refunds.js\n",
				"  say: Refunds are there.\n", "  say\n    | Refunds are there.\n    |\n    | Join: "+file+" says what is new\n",
				writes, "  edit: "+file+"\n    | "+card+"\n")
			w.say("Please refund")
			k := w.run("the work", "Give refunds", finished)
			if !strings.Contains(k.Join, file) || k.JoinID == "" || w.read(file) == card+"\n" {
				t.Fatalf("not asked: %+v", k)
			}
			if why := w.connects(k, true); why != "" {
				t.Fatal(why)
			}
			w.p.until("the news of it", rawHas("is connected. Look at the changes, then accept the work."))
			k = w.run("the connected work", "Give refunds", chosenOnce)
			if why := w.accept(k); why != "" || !w.has("screens/refunds.js") || w.read(file) != card+"\n" {
				t.Fatalf("%q %q", why, w.read(file))
			}
		})
	}
}

// Work that reaches sideways is not offered to be connected, in neither window, and the one who
// goes on with it is told why it was refused.
func TestSidewaysWorkIsNotConnected(t *testing.T) {
	w := keptAsTree(t)
	const there = "  say: The basket is there.\n"
	w.playing(there, "  say\n    | The basket is there.\n    |\n    | Join: main.js calls the basket\n")
	w.click(w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow }), "suggest", map[string]any{"words": "basket"})
	w.click(w.tree("the suggestion", func(s web.TreeState) bool { return s.Suggestion != nil }), "grow", nil)
	const sideways = "basket points sideways to lists"
	k := w.run("the refused work", "basket", func(k web.Run) bool { return k.State == web.RunFailed && strings.Contains(k.Why, sideways) })
	if on := w.onGlass(k); k.JoinID != "" || k.Join != "" || len(on.Connections) != 0 {
		t.Fatalf("connecting is offered: %+v %+v", k, on.Connections)
	}
	if why := w.accept(k); why == "" {
		t.Fatal("merged all the same")
	}
	soonTrue(t, "the start of the other worker", func() bool { // the page hears of the end a little later
		return w.p.ask("/api/do", map[string]any{"section": "work", "action": "goon", "id": k.ID})["status"] == "done"
	})
	soonTrue(t, "the reason with the worker that goes on", func() bool {
		return strings.Contains(w.heard.message("The previous work failed."), "basket/index.js, line 1: "+sideways)
	})
}

// A feature is put where the code for it is, in a project with a Go part and a site in
// TypeScript, and each other place that fits is one click away.
func TestFeatureIsPutWhereItsCodeIs(t *testing.T) {
	w := plant(t, map[string]string{
		"go.mod":          "module example.org/shop\n\ngo 1.24\n",
		"main.go":         "package main\n\nimport \"example.org/shop/web\"\n\nfunc main() { web.Serve() }\n",
		"web/web.go":      "package web\n\nimport \"example.org/shop/price\"\n\nfunc Serve() { println(price.Total(2)) }\n",
		"price/price.go":  "package price\n\nimport \"example.org/shop/store\"\n\nfunc Total(n int) int { return n * store.Tea * 112 / 100 }\n",
		"store/store.go":  "package store\n\nconst Tea = 350\n",
		"site/money.ts":   "export function money(cents: number) { return (cents / 100).toFixed(2) }\n",
		"site/label.ts":   "import { money } from './money'\nexport const label = (name: string, cents: number) => name + ' ' + money(cents)\n",
		"tools/report.py": "print('Prices')\n",
	})
	const parts = `    | {"title":"Shop","parts":[
    | {"id":"start","name":"Start","does":"Starts the shop.","files":["main.js"]},
    | {"id":"screens","name":"Screens","does":"Shows the shop.","files":["screens/"]},
    | {"id":"lists","name":"Lists","does":"Keeps the goods.","files":["lists/"]}],
    | "lines":[{"from":"start","to":"screens","label":"opens the shop"}]}`
	w.playing(parts, `    | {"title":"Small shop","parts":[
    | {"id":"helpers","name":"Python helpers","does":"Small Python helpers that tidy product names and print a price list.","files":["tools/"]},
    | {"id":"pricing","name":"Price calculation","does":"Works out what a customer pays for a number of items, adding 12% tax.","files":["price/"]},
    | {"id":"site-view","name":"Price text formatting","does":"Turns amounts in cents into text such as 3.50 and builds a name-and-price label for display.","files":["site/"]},
    | {"id":"start","name":"Server start-up","does":"Starts the shop's web server on port 8080 and puts one product, tea, into the store.","files":["main.go","go.mod"]},
    | {"id":"store","name":"Product store","does":"Keeps the list of products in memory and finds a product by its name.","files":["store/"]},
    | {"id":"web","name":"Web page","does":"Answers web requests by showing the price of the product named in the address.","files":["web/"]}]}`)
	w.click(w.study(), "choose", map[string]any{"choice": w.tree("the proposal", func(s web.TreeState) bool { return s.Study != nil }).Study.Proposal.Choice})
	w.click(w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow }), "suggest", map[string]any{"words": "Give a discount of ten percent on a total in cents"})
	s := w.tree("the suggestion", func(s web.TreeState) bool { return s.Suggestion != nil })
	var names []string
	for _, c := range s.Suggestion.Choices {
		names = append(names, c.Label)
	}
	if len(names) == 0 || !strings.HasPrefix(names[0], "Price calculation") || !slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, "Price text formatting") }) {
		t.Fatalf("%q with the places %q", s.Suggestion.Question, names)
	}
	w.click(s, "father", map[string]any{"choice": s.Suggestion.Choices[0].ID})
	s = w.tree("the place", func(s web.TreeState) bool { return s.Suggestion != nil && len(s.Suggestion.Choices) == 0 })
	w.click(s, "grow", nil)
	soonTrue(t, "the new branch below the prices", func() bool {
		found, _ := filepath.Glob(filepath.Join(w.folder, "price", "*", "node.json"))
		return len(found) == 1
	})
}
