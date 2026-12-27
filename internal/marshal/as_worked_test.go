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
			w.p.until("nobody is told to accept it any more", func(f frame) bool {
				text, _ := f.notice("is connected.")
				return text == "" && len(f.Told) > 0 || !strings.Contains(f.raw, "then accept the work.")
			})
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
		return w.p.ask("/api/do", map[string]any{"section": "work", "action": "goon", "id": k.ID, "treeRepair": true})["status"] == "done"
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

// ordersRefunds lets the conversation order a worker for a new branch, and waits for its work.
func (w *wood) ordersRefunds() web.Run {
	w.Helper()
	w.say("Please refund")
	w.p.decide(w.p.until("the question", asks), "Grow this branch", "")
	return w.run("the refunds", "Give refunds", finished)
}

// connected is true when no engine writes the connection any more.
func connected(k web.Run) bool { return chosenOnce(k) && !k.Joining && k.JoinID != "" }

const asksForRefunds = "  say\n    | Refunds are there.\n    |\n    | Join: main.js calls the refunds\n"

// Two workers were finished before either was connected, and both want a line in the same file. The
// second is connected after the first was merged, on the file as it is by then.
func TestConnectedAfterTheProjectMoved(t *testing.T) {
	w := keptAsTree(t)
	const shop, counter, refunds = "import './screens/shop.js'\n", "import './screens/counter.js'\n", "import './refunds/index.js'\n"
	w.playing("  say: Refunds are there.\n", asksForRefunds,
		"when it begins: Connect the branch at", "when it begins: Connect the branch at refunds\n  edit: main.js\n    | "+
			strings.ReplaceAll(strings.TrimSpace(shop+counter+refunds), "\n", "\n    | ")+"\n  say: The start calls the refunds now.\n\nwhen it begins: Connect the branch at")
	order := w.at("screens")
	order["action"], order["words"] = "order", "Add a counter"
	if got := w.p.ask("/api/do", order); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	first := w.run("the counter", "counter", finished)
	second := w.ordersRefunds()
	for _, one := range []struct {
		k     web.Run
		title string
		main  string
	}{{first, "counter", shop + counter}, {second, "Give refunds", shop + counter + refunds}} {
		if one.k.JoinID == "" {
			t.Fatalf("not asked: %+v", one.k)
		}
		k := w.run("the question as it stands now", one.title, asksAgain)
		if why := w.connects(k, true); why != "" {
			t.Fatal(why)
		}
		k = w.later("the connected work", one.title, connected)
		if why := w.accept(k); why != "" || w.read("main.js") != one.main {
			t.Fatalf("%s: %q %q", one.title, why, w.read("main.js"))
		}
	}
}

// Two workers are connected before the first Accept. When the second connection does not fit any
// more, connecting is offered again at once, and both are in at the end.
func TestTwoConnectedBeforeTheFirstAccept(t *testing.T) {
	w := keptAsTree(t)
	const shop, counter, refunds = "import './screens/shop.js'\n", "import './screens/counter.js'\n", "import './refunds/index.js'\n"
	w.playing("  say: Refunds are there.\n", asksForRefunds,
		"when it begins: Connect the branch at", "when it begins: Connect the branch at refunds\n  edit: main.js\n    | "+
			strings.ReplaceAll(strings.TrimSpace(shop+counter+refunds), "\n", "\n    | ")+"\n  say: The start calls the refunds now.\n\nwhen it begins: Connect the branch at")
	order := w.at("screens")
	order["action"], order["words"] = "order", "Add a counter"
	if got := w.p.ask("/api/do", order); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	w.run("the counter", "counter", finished)
	w.ordersRefunds()
	for _, title := range []string{"counter", "Give refunds"} {
		if why := w.connects(w.run("the question", title, asksAgain), true); why != "" {
			t.Fatal(why)
		}
		w.later("the connected work", title, connected)
	}
	if why := w.accept(w.run("the first", "counter", connected)); why != "" {
		t.Fatal(why)
	}
	k := w.run("the second", "Give refunds", connected)
	if why := w.accept(k); why != "" {
		k = w.later("connecting is offered again", "Give refunds", asksAgain)
		if why := w.connects(k, true); why != "" {
			t.Fatal(why)
		}
		if why := w.accept(w.later("the second connection", "Give refunds", connected)); why != "" {
			t.Fatal(why)
		}
	}
	if got := w.read("main.js"); got != shop+counter+refunds {
		t.Fatalf("%q", got)
	}
}

// A review that ends while an engine writes the connection does not undo it, and Accept takes the
// work with its connection.
func TestReviewEndsWhileABranchConnects(t *testing.T) {
	w, k := withCounter(t)
	w.playing("when it begins: Connect the branch at\n  wait: 600ms\n", "when it begins: Connect the branch at\n  wait: 4s\n",
		"when it begins: You review the work of somebody else.\n  wait: 200ms\n", "when it begins: You review the work of somebody else.\n  wait: 1500ms\n")
	k = w.run("the work after a restart", "counter", asksAgain)
	if got := w.p.ask("/api/do", map[string]any{"section": "work", "action": "review", "id": k.ID}); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	k = w.later("the start of the review", "counter", func(k web.Run) bool { return k.Reviewing && asksAgain(k) })
	if why := w.connects(k, true); why != "" {
		t.Fatal(why)
	}
	w.later("the end of the review before that of the connection", "counter", func(k web.Run) bool { return k.Joining && !k.Reviewing && k.Review != nil })
	w.p.until("the news of it", rawHas("is connected. Look at the changes, then accept the work."))
	k = w.run("the connected work", "counter", chosenOnce)
	if why := w.accept(k); why != "" || !strings.Contains(w.read("main.js"), "counter") {
		t.Fatalf("%q %q", why, w.read("main.js"))
	}
}

// A worker of a new branch below a folder without a card asks for one there, which names the
// branch: a new file outside the branch, in a project that has no card at its root.
func TestBranchIsConnectedByACardAboveIt(t *testing.T) {
	w := plant(t, tangled)
	w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
	w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
	const file, card = "screens/node.json", `{"address":"screens","does":"Shows the shop.","children":["refunds"]}`
	w.playing("    head: refunds\n", "    head: screens/refunds\n", "  edit: refunds/index.js\n", "  edit: screens/refunds/index.js\n",
		"  say: Refunds are there.\n", "  say\n    | Refunds are there.\n    |\n    | Join: "+file+" add the child refunds\n",
		"  edit: main.js\n    | import './screens/shop.js'\n    | import './screens/counter.js'\n", "  edit: "+file+"\n    | "+card+"\n")
	k := w.ordersRefunds()
	if !strings.Contains(k.Join, file) || k.JoinID == "" {
		t.Fatalf("not asked: %+v", k)
	}
	if why := w.connects(k, true); why != "" {
		t.Fatal(why)
	}
	k = w.later("the connected work", "Give refunds", connected)
	if why := w.accept(k); why != "" || !w.has("screens/refunds/index.js") || w.read(file) != card+"\n" {
		t.Fatalf("%q %q", why, w.read(file))
	}
}
