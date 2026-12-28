package marshal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// What users met in the walks after those of walked_fourth_test.go. Only the engine is played.

// smallShop is a new project just after "Start this tree", with the plan that a real engine drew.
// Then the lead wrote the code itself, so the map was not drawn again.
func smallShop(t *testing.T) *wood {
	t.Helper()
	w := plant(t, nil)
	w.playing(`    | {"name":"Shop","does":"Runs the shop.","language":"go","branches":[
    | {"name":"accounts","does":"Keeps the customers.","imports":[]},
    | {"name":"orders","does":"Takes orders.","imports":[]}]}`, `    | {"name":"Shop","does":"Runs a small shop with goods, a basket and orders.","language":"go","branches":[
    | {"name":"goods","does":"Keeps the list of goods with their prices.","imports":[]},
    | {"name":"basket","does":"Holds what a customer has picked and counts the total.","imports":[]},
    | {"name":"orders","does":"Takes an order and keeps it.","imports":[]}]}`,
		"when: start\n  call: marshal-work work_build\n    head: accounts\n    order: Keep customers by their name\n  say: A worker keeps the customers now.\n", "when: start\n  say: I begin.\n")
	w.say("Make a small shop: a list of goods, a basket, an order")
	w.click(w.tree("the plan", waitsForClick), "start", nil)
	w.tree("the tree", func(s web.TreeState) bool { return s.CanGrow && s.Plan == nil })
	w.p.shows("the reply to the start", ended(2))
	w.write("src/goods/goods.go", "package goods\n\ntype Good struct {\n\tID, Name string\n\tPrice int\n}\n\ntype Catalog struct{ Goods []Good }\n")
	w.write("src/basket/basket.go", "package basket\n\ntype Item struct {\n\tName string\n\tPrice, Count int\n}\n\ntype Basket struct{ Items []Item }\n\nfunc (b *Basket) Total() int { return 0 }\n")
	w.write("src/orders/orders.go", "package orders\n\ntype Order struct{ Total int }\n\nfunc Take(total int) Order { return Order{total} }\n")
	w.commit()
	return w
}

// An order that names the file to change is not asked where it belongs, also when it speaks of the
// folder beside it.
func TestANamedFileIsNotAskedAbout(t *testing.T) {
	w := smallShop(t)
	for _, c := range []struct{ order, head string }{
		{"In src/orders/orders.go add a function CountFromBasket that takes a *basket.Basket and counts its pieces; it imports the neighbour src/basket directly.", "orders"},
		{"In src/basket/basket.go add a function AddFromCatalog that takes a *goods.Catalog and an id and puts that good into the basket; it imports the neighbour src/goods directly.", "basket"},
	} {
		if asked, head := w.ordersIn(c.order); len(asked) != 0 || head != c.head {
			t.Errorf("%s\nasked %q, begun in %q", c.order, asked, head)
		}
	}
}

// journalled are the lines of Activity and Logs about builds.
func (w *wood) journalled() (said string) {
	w.Helper()
	lines, err := w.r.needsOfWeb().Logs.LastLines(50)
	if err != nil {
		w.Fatal(err)
	}
	for _, l := range lines {
		if strings.Contains(l.Text, "Build") {
			said += l.Text + "\n"
		}
	}
	return said
}

// The user closes the offer of a new branch with "Not now". That is no failed build in Logs and
// Activity, whoever gave the order.
func TestNotNowIsNoFailedBuild(t *testing.T) {
	t.Run("ordered in Tasks", func(t *testing.T) {
		w := keptAsTree(t)
		window := w.r.needsOfWeb().Work
		for e := range window.Build(t.Context(), web.Task{Do: "screens/gift-wrap: a function that gives 200 cents for each wrapped piece."}, web.WorkWith{}) {
			if e.Kind != web.WorkAsked || e.Question.Withdrawn {
				continue
			}
			if !strings.HasPrefix(e.Question.Text, "Grow the branch screens/gift-wrap for") {
				t.Fatalf("asked %q", e.Question.Text)
			}
			if err := window.AnswerJob(e.Job, e.Question.ID, "no"); err != nil {
				t.Fatal(err)
			}
		}
		if said := w.journalled(); strings.Contains(said, "failed") || !strings.Contains(said, "started") {
			t.Errorf("the log says\n%s", said)
		}
	})
	t.Run("ordered by the lead", func(t *testing.T) {
		w := keptAsTree(t)
		w.say("Please refund the last order")
		w.p.decide(w.p.until("the question", asks), "Not now", "")
		w.p.shows("the end", ended(1))
		if said := w.journalled(); strings.Contains(said, "failed") {
			t.Errorf("the log says\n%s", said)
		}
	})
}

// Work changes a function that another folder calls, and its worker only asks for the change there.
// The page says before Accept that the project would not build, and so does the terminal. The
// compiler is played.
func TestWorkThatBreaksTheBuildIsToldBeforeAccept(t *testing.T) {
	const broken = "web/web.go:7:40: not enough arguments in call to price.Total"
	w := plant(t, map[string]string{
		"go.mod":          "module example.invalid/shop\n\ngo 1.22\n",
		"price/price.go":  "package price\n\nfunc Total(cents, n int) int { return cents * n }\n",
		"web/web.go":      "package web\n\nimport \"example.invalid/shop/price\"\n\nfunc Show() { println(price.Total(350, 2)) }\n",
		"main.go":         "package main\n\nimport \"example.invalid/shop/web\"\n\nfunc main() { web.Show() }\n",
		"node.json":       `{"address":"","does":"Runs the shop.","children":["price","web"]}` + "\n",
		"price/node.json": `{"address":"price","does":"Works out what a customer pays.","children":[]}` + "\n",
		"web/node.json":   `{"address":"web","does":"Shows prices.","children":[]}` + "\n",
	})
	compiler := "#!/bin/sh\nwhile read -r line; do case \"$line\" in *'signed bool'*) echo '" + broken + "'; exit 1;; esac; done < price/price.go\n"
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "go"), []byte(compiler), 0o700); err != nil {
		t.Fatal(err)
	}
	w.playing("when: customers\n", "when: signfee\n"+writes("price/price.go", "package price\n\nfunc Total(cents, n int, signed bool) int { return cents * n }")+
		"  say\n    | Total takes the fee.\n    |\n    | Join: web/web.go pass false to Total\n\nwhen: customers\n")
	if asked, head := w.ordersIn("A signfee inside the total of price/price.go"); len(asked) != 0 || head != "price" {
		t.Fatalf("asked %q, begun in %q", asked, head)
	}
	k := w.run("the work", "A signfee", finished)
	for window, why := range map[string]string{"page": k.Why, "terminal": w.onGlass(k).Why} {
		if !strings.Contains(why, "The project does not build with this work: "+broken) || !strings.Contains(why, "or the project does not build with this work") || strings.Contains(why, "may do nothing") {
			t.Errorf("the %s says %q", window, why)
		}
	}
}

// A worker is told to run the tree check only where there is an accepted map to compare with. Before
// that every report said that the tree could not be checked.
func TestAWorkerIsToldToCheckOnlyAgainstAnAcceptedMap(t *testing.T) {
	const check = "Run the tree check"
	w := keptAsTree(t)
	order := func(words, title string) string {
		t.Helper()
		body := w.at("screens")
		body["action"], body["words"] = "order", words
		if got := w.p.ask("/api/do", body); got["status"] != "done" {
			t.Fatalf("%v", got)
		}
		w.run("the work", title, finished)
		return w.heard.message(words)
	}
	if told := order("Add a greeting", "greeting"); told == "" || strings.Contains(told, check) {
		t.Errorf("nobody has accepted a map, and the worker is told: %s", told)
	}
	if why := w.accept(w.run("the work", "greeting", finished)); why != "" {
		t.Fatal(why)
	}
	m, err := w.r.mapped.Map()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.r.mapped.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	if told := order("Add the second one", "second"); !strings.Contains(told, check) {
		t.Errorf("there is an accepted map, and the worker is told: %s", told)
	}
}
