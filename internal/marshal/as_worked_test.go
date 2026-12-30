package marshal

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// playing is trees.play with some of its lines changed, for the project that is open.
func (w *wood) playing(changes ...string) {
	w.Helper()
	w.nextPlay(changes...)
	w.restart()
}

// nextPlay is playing for the engines that are started from now on.
func (w *wood) nextPlay(changes ...string) {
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
}

// What a worker asks for and what cannot make its code run is no wish to be connected: "none
// needed", and the card of its own folder, which it writes itself. The work is merged at once.
func TestNothingToConnectIsNotAsked(t *testing.T) {
	for name, asked := range map[string]string{"none needed": "none needed.", "its own card": "screens/node.json says what is new"} {
		t.Run(name, func(t *testing.T) {
			w := keptAsTree(t)
			w.playing("    head: refunds\n", "    head: screens\n", "  edit: refunds/index.js\n", "  edit: screens/refunds.js\n",
				"  say: Refunds are there.\n", "  say\n    | Refunds are there.\n    |\n    | Join: "+asked+"\n")
			w.say("Please refund")
			k := w.run("the work", "Give refunds", finished)
			if on := w.onGlass(k); k.JoinID != "" || k.Join != "" || len(on.Connections) != 0 {
				t.Fatalf("asked: %+v %+v", k, on.Connections)
			}
			if why := w.accept(k); why != "" || !w.has("screens/refunds.js") {
				t.Fatalf("not merged: %q", why)
			}
		})
	}
}

// The discount of the walks: a branch below an old folder that has no card, in Go. Connecting
// writes the card of the father and the call that uses the branch, and both are merged.
func TestDiscountIsConnectedInAnOldFolder(t *testing.T) {
	const price = "package price\n\nfunc Total(n int) int { return n * 350 }\n"
	const uses = "package price\n\nimport \"example.org/shop/price/discount\"\n\nfunc Total(n int) int { return discount.Off(n * 350) }\n"
	const card = `{"address":"price","does":"Works out what a customer pays.","children":["discount"]}`
	const root, rootAfter = `{"address":"","does":"Runs the shop.","children":[]}`, `{"address":"","does":"Runs the shop.","children":["price"]}`
	for name, asked := range map[string]string{"the call": "price/price.go call the discount from Total", "the card": "price/node.json list the discount",
		"below a root with a card": "price/price.go call the discount from Total"} { // it names the old folder as soon as that has a card
		t.Run(name, func(t *testing.T) {
			files := map[string]string{
				"go.mod":         "module example.org/shop\n\ngo 1.24\n",
				"main.go":        "package main\n\nimport \"example.org/shop/web\"\n\nfunc main() { web.Serve() }\n",
				"web/web.go":     "package web\n\nimport \"example.org/shop/price\"\n\nfunc Serve() { println(price.Total(2)) }\n",
				"price/price.go": price,
				"store/store.go": "package store\n\nimport \"example.org/shop/web\"\n\nvar Serve = web.Serve\n",
			}
			above := ""
			if strings.HasPrefix(name, "below") {
				files["node.json"] = root
				above = "  wait: 200ms\n  edit: node.json\n    | " + rootAfter + "\n"
			}
			w := plant(t, files)
			w.playing(`{"id":"start","name":"Start","does":"Starts the shop.","files":["main.js"]}`, `{"id":"start","name":"Start","does":"Starts the shop.","files":["main.go","go.mod","store/"]}`,
				`"files":["screens/"]`, `"files":["web/"]`, `"files":["lists/"]`, `"files":["price/"]`,
				"    head: refunds\n", "    head: price/discount\n",
				"  edit: refunds/index.js\n    | export const refunds = []\n", "  edit: price/discount/discount.go\n    | package discount\n    |\n    | func Off(n int) int { return n * 9 / 10 }\n",
				"  say: Refunds are there.\n", "  say\n    | The discount is there.\n    |\n    | Join: "+asked+"\n",
				"  edit: main.js\n    | import './screens/shop.js'\n    | import * as screens from './screens/counter.js'\n    | open(screens)\n  wait: 200ms\n  edit: node.json\n    | {\"does\":\"Runs the shop.\",\"children\":[\"screens\"]}\n",
				"  edit: price/node.json\n    | "+card+"\n  wait: 200ms\n  edit: price/price.go\n    | "+strings.ReplaceAll(strings.TrimSpace(uses), "\n", "\n    | ")+"\n"+above)
			w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
			w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
			k := w.ordersRefunds()
			if !strings.Contains(k.Join, "price/node.json") || !strings.Contains(k.Join, "price/price.go") {
				t.Fatalf("not both are asked: %+v", k)
			}
			if why := w.connects(k, true); why != "" {
				t.Fatal(why)
			}
			k = w.isConnected("Give refunds")
			if k.Tree != nil && k.Tree.Refused {
				t.Fatalf("the connection breaks the tree: %+v", k.Tree)
			}
			if why := w.accept(k); why != "" || w.read("price/node.json") != card+"\n" || w.read("price/price.go") != uses {
				t.Fatalf("%q %q %q", why, w.read("price/node.json"), w.read("price/price.go"))
			}
			if above != "" && w.read("node.json") != rootAfter+"\n" {
				t.Errorf("the card of the root is %q", w.read("node.json"))
			}
		})
	}
}

// Work that reaches sideways is not offered to be connected before the user has taken it as it is.
func TestSidewaysWorkIsNotConnected(t *testing.T) {
	w := keptAsTree(t)
	const there = "  say: The basket is there.\n"
	w.playing(there, "  say\n    | The basket is there.\n    |\n    | Join: main.js calls the basket\n")
	w.click(w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow }), "suggest", map[string]any{"words": "basket"})
	w.click(w.tree("the suggestion", func(s web.TreeState) bool { return s.Suggestion != nil }), "grow", nil)
	k := w.broken()
	if on := w.onGlass(k); k.JoinID != "" || k.Join != "" || len(on.Connections) != 0 {
		t.Fatalf("connecting is offered: %+v %+v", k, on.Connections)
	}
	// The first Accept takes the break. The connection is asked only then, with its buttons.
	if why := w.accept(k); !strings.Contains(why, "Choose whether to connect the branch") {
		t.Fatalf("%q", why)
	}
	k = w.later("the question about the connection", "basket", asksAgain)
	if on := w.onGlass(k); len(on.Connections) != 1 {
		t.Fatalf("not in the terminal: %+v", on)
	}
	if why := w.connects(k, false); why != "" {
		t.Fatal(why)
	}
	if why := w.accept(w.later("the choice", "basket", chosenOnce)); why != "" {
		t.Fatalf("not merged: %s", why)
	}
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

// A change that the worker needs in the files of another branch cannot be connected. The card says
// so before the work is accepted, in both windows.
func TestNeighbourChangeIsNamed(t *testing.T) {
	w := keptAsTree(t)
	w.playing("  say: Refunds are there.\n", "  say\n    | Refunds are there.\n    |\n    | Join: lists/old/kept.js exports the old goods\n")
	k := w.ordersRefunds()
	const want = "The worker also asks for a change in lists/old/kept.js, which belongs to another branch."
	if on := w.onGlass(k); !strings.Contains(k.Why, want) || !strings.Contains(on.Why, want) {
		t.Fatalf("%q, in the terminal %q", k.Why, on.Why)
	}
	if why := w.accept(k); why != "" {
		t.Fatal(why)
	}
}

// The card above a father without a card is no other branch's change: connecting the branch gives the
// father its first card and names it there. Once the father has a card, nobody makes that change.
func TestFirstCardOfTheFatherIsNotAskedOfTheUser(t *testing.T) {
	w := keptAsTree(t)
	k := work.Run{State: work.RunFinished, Task: work.Task{Head: "lists/own"}, Report: "Done.\n\nJoin: node.json lists the folder lists"}
	if why := w.r.alsoNeeds(k).Why; why != "" {
		t.Error(why)
	}
	w.write("lists/node.json", `{"address":"lists","does":"Keeps lists.","children":["own"]}`)
	if why := w.r.alsoNeeds(k).Why; !strings.Contains(why, "a change in node.json") {
		t.Errorf("not named: %q", why)
	}
}

// What the connection has changed is not asked of the user, and work that breaks the build is not
// said to do nothing only.
func TestWhatAlsoNeedsAChangeIsSaidTruly(t *testing.T) {
	w := keptAsTree(t)
	k := work.Run{State: work.RunFinished, Task: work.Task{Head: "lists/own"}, Report: "Done.\n\nJoin: web/web.go Pass 0 to Total."}
	if why := w.r.alsoNeeds(k).Why; !strings.Contains(why, "a change in web/web.go") || !strings.Contains(why, "may do nothing") {
		t.Error(why)
	}
	k.Builds = &work.Built{State: work.CheckFailed, Why: "The project does not build with this work: web/web.go:7:40: x."}
	if why := w.r.alsoNeeds(k).Why; !strings.Contains(why, "or the project does not build with this work") {
		t.Error(why)
	}
	k.Connected = &work.Connected{Failed: "The engine ended."}
	if why := w.r.alsoNeeds(k).Why; !strings.Contains(why, "or the project does not build with this work") {
		t.Error("after a connection that failed: ", why)
	}
	k.Connected = &work.Connected{Built: work.CheckPassed, Also: []string{"web/web.go"}}
	if why := w.r.alsoNeeds(k).Why; why != "" {
		t.Error("asked for what is done: ", why)
	}
}

// A worker is told to run the tree check only where there is an accepted map to compare with.
func TestAWorkerChecksTheTreeOnlyWithAnAcceptedMap(t *testing.T) {
	w := keptAsTree(t)
	if maps, err := w.r.mapped.History(); err != nil || w.r.hasAcceptedMap() {
		t.Fatal("nobody has accepted a map: ", maps, err)
	}
	m, err := w.r.mapped.Map()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.r.mapped.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	if !w.r.hasAcceptedMap() {
		t.Error("the accepted map is not found")
	}
}

// connected is true when no engine writes the connection any more.
func connected(k web.Run) bool { return chosenOnce(k) && !k.Joining && k.JoinID != "" }

// isConnected waits until the engine has written the connection, and tells at once why it did not.
func (w *wood) isConnected(title string) web.Run {
	w.Helper()
	return w.later("the connected work", title, func(k web.Run) bool {
		if why := w.r.before.textOf("run/" + k.ID); strings.Contains(why, "was not connected") {
			w.Fatal(why)
		}
		return connected(k)
	})
}

// bothChildren is the card of the project's root once both branches are connected there.
const bothChildren = `{"does":"Runs the shop.","children":["screens","refunds"]}`

const asksForRefunds = "  say\n    | Refunds are there.\n    |\n    | Join: main.js calls the refunds\n"

// Two workers were finished before either was connected, and both want a line in the same file. The
// second is connected after the first was merged, on the file as it is by then.
func TestConnectedAfterTheProjectMoved(t *testing.T) {
	w := keptAsTree(t)
	const shop, counter, refunds = "import './screens/shop.js'\n", "import * as screens from './screens/counter.js'\nopen(screens)\n", "import * as refunds from './refunds/index.js'\nopen(refunds)\n"
	w.playing("  say: Refunds are there.\n", asksForRefunds,
		"when it begins: Connect the branch at", "when it begins: Connect the branch at refunds\n  edit: main.js\n    | "+
			strings.ReplaceAll(strings.TrimSpace(shop+counter+refunds), "\n", "\n    | ")+"\n  wait: 200ms\n  edit: node.json\n    | "+bothChildren+"\n  say: The start calls the refunds now.\n\nwhen it begins: Connect the branch at")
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
		k = w.isConnected(one.title)
		if why := w.accept(k); why != "" || w.read("main.js") != one.main {
			t.Fatalf("%s: %q %q", one.title, why, w.read("main.js"))
		}
	}
}

// Two workers are connected before the first Accept. When the second connection does not fit any
// more, it is written again without a click, both windows say so, and both are in at the end.
func TestTwoConnectedBeforeTheFirstAccept(t *testing.T) {
	w := keptAsTree(t)
	const shop, counter, refunds = "import './screens/shop.js'\n", "import * as screens from './screens/counter.js'\nopen(screens)\n", "import * as refunds from './refunds/index.js'\nopen(refunds)\n"
	w.playing("  say: Refunds are there.\n", asksForRefunds,
		"when it begins: Connect the branch at", "when it begins: Connect the branch at refunds\n  edit: main.js\n    | "+
			strings.ReplaceAll(strings.TrimSpace(shop+counter+refunds), "\n", "\n    | ")+"\n  wait: 200ms\n  edit: node.json\n    | "+bothChildren+"\n  say: The start calls the refunds now.\n\nwhen it begins: Connect the branch at")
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
		w.isConnected(title)
	}
	if why := w.accept(w.run("the first", "counter", connected)); why != "" {
		t.Fatal(why)
	}
	k := w.run("the second", "Give refunds", connected)
	if why := w.accept(k); why != "" {
		if !strings.Contains(why, "Marshal started to make the connection again") {
			t.Fatal(why)
		}
		shown := k.Decision
		k = w.later("the connection written again", "Give refunds", func(k web.Run) bool { return connected(k) && k.Decision != shown })
		if on := w.onGlass(k); on.Decision != k.Decision || !on.CanUndoJoin {
			t.Fatalf("not in the terminal: %+v", on)
		}
		w.p.until("the news of it", rawHas("The branch of “Give refunds” is connected. Look at the changes"))
		if why := w.accept(k); why != "" {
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
		"  edit: main.js\n    | import './screens/shop.js'\n    | import * as screens from './screens/counter.js'\n    | open(screens)\n  wait: 200ms\n  edit: node.json\n    | {\"does\":\"Runs the shop.\",\"children\":[\"screens\"]}\n",
		"  edit: "+file+"\n    | "+card+"\n  wait: 200ms\n  edit: screens/shop.js\n    | import '../lists/goods.js'\n    | import * as refunds from './refunds/index.js'\n    | open(refunds)\n")
	k := w.ordersRefunds()
	// A card alone calls nothing, so what is asked names the file that is to use the branch too.
	if !strings.Contains(k.Join, file) || !strings.Contains(k.Join, "screens/shop.js") || k.JoinID == "" {
		t.Fatalf("not asked: %+v", k)
	}
	if why := w.connects(k, true); why != "" {
		t.Fatal(why)
	}
	k = w.isConnected("Give refunds")
	if why := w.accept(k); why != "" || !w.has("screens/refunds/index.js") || w.read(file) != card+"\n" || !strings.Contains(w.read("screens/shop.js"), "./refunds/index.js") {
		t.Fatalf("%q %q", why, w.read(file))
	}
}

// A connection that the user asked for stays on the map when the next wish says nothing of it.
func TestAskedConnectionStaysOnTheMap(t *testing.T) {
	w := plant(t, grown)
	draw := func(words, name, link string) (stated []string) {
		w.nextPlay(`"name":"Screens"`, `"name":"`+name+`"`, `"lines":[{"from":"start","to":"screens","label":"opens the shop"}]`, `"areas":[]`+link)
		before, _ := w.r.mapped.Map()
		w.p.do("map", "create", map[string]any{"words": words})
		soonTrue(t, "the map after "+words, func() bool {
			m, err := w.r.mapped.Map()
			if err != nil || m.Revision == before.Revision {
				return false
			}
			stated = nil
			for _, l := range m.Lines {
				if l.Stated {
					stated = append(stated, l.From+" "+l.To)
				}
			}
			return true
		})
		// The page takes no other wish before the engine has ended, which is a moment after the map is there.
		soonTrue(t, "the end of the drawing", func() bool { return !strings.Contains(w.p.get("/api/board"), `"state":"running"`) })
		return stated
	}
	if got := draw("Show that the lists are printed by the screens", "Screens", `,"links":[{"from":"lists","to":"screens","label":"are printed by"}]`); len(got) != 1 {
		t.Fatalf("%q", got)
	}
	if got := draw("Call the screens Front", "Front", ""); len(got) != 1 {
		t.Fatalf("it is gone: %q", got)
	}
}
