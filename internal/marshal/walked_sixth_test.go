package marshal

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// What users met in the walks after those of walked_fifth_test.go. Only the engine is played.

// reportShop is a small project in two languages that is a tree already.
func reportShop(t *testing.T) *wood {
	t.Helper()
	return plant(t, map[string]string{
		"go.mod":          "module example.invalid/shop\n\ngo 1.22\n",
		"price/price.go":  "// Package price works out what a customer pays.\npackage price\n\n// Total is the price of n pieces.\nfunc Total(cents, n int) int { return cents * n }\n",
		"web/web.go":      "// Package web shows prices.\npackage web\n\nimport \"example.invalid/shop/price\"\n\n// Show prints a price.\nfunc Show() { println(price.Total(350, 2)) }\n",
		"tools/report.py": "def lines(goods):\n    return [name for name in goods]\n",
		"main.go":         "// Command shop shows prices.\npackage main\n\nimport \"example.invalid/shop/web\"\n\nfunc main() { web.Show() }\n",
		"node.json":       `{"address":"","does":"Runs the shop.","children":["price","tools","web"]}` + "\n",
		"price/node.json": `{"address":"price","does":"Works out what a customer pays.","children":[]}` + "\n",
		"tools/node.json": `{"address":"tools","does":"Writes the report.","children":[]}` + "\n",
		"web/node.json":   `{"address":"web","does":"Shows prices.","children":[]}` + "\n",
	})
}

// An order begins with the branch that it wants grown, and names a file of the branch above that
// has to call it. The place is said, so only the click that grows it is asked for.
func TestABranchToGrowIsAskedForOnce(t *testing.T) {
	for _, c := range []struct{ order, address string }{
		{`Grow the branch tools/shout: a Python function shout(line) that puts "!" at the end of a line whose price is below 100. The function lines in tools/report.py must call it.`, "tools/shout"},
		{"Grow the branch price/gift-wrap: a Go function Fee that gives 200 cents for each wrapped piece. Total in price/price.go must take the number of wrapped pieces and add the fee.", "price/gift-wrap"},
		{"Grow a new branch `price/tax`. price/price.go calls it.", "price/tax"},
		{"price/gift-card: a fee of 100 cents for each gift card. Total in price/price.go must add it.", "price/gift-card"},
	} {
		asked, head := reportShop(t).ordersIn(c.order)
		if len(asked) != 1 || !strings.HasPrefix(asked[0], "Grow the branch "+c.address+" for “") || head != c.address {
			t.Errorf("%s\nasked %q, begun in %q", c.order, asked, head)
		}
	}
	for order, want := range map[string]string{
		"Grow the branch price: a discount, which web/web.go shows.": "price", // it is there, so no click is needed
		"web/hello.go: a function that says hello.":                  "web",   // a new file, and no branch
	} {
		if asked, head := reportShop(t).ordersIn(order); len(asked) != 0 || head != want {
			t.Errorf("%s\nasked %q, begun in %q", order, asked, head)
		}
	}
	// Nothing is grown where no father is, or where no branch is named.
	for order, never := range map[string]string{"Grow the branch cellar/wine: a list of bottles. web/web.go shows it.": "cellar", "Grow the branch that writes receipts.": "that"} {
		if asked, head := reportShop(t).ordersIn(order); strings.HasPrefix(head, never) {
			t.Errorf("%s\nasked %q, begun in %q", order, asked, head)
		}
	}
}

// Work gave price its first card. While it waited for the user, a branch was ordered in price, which
// that card does not name. Accept merges the work all the same, at once: what was ordered meanwhile
// is not its fault, and the connection of the new branch names it.
func TestAcceptAfterABranchWasOrderedMeanwhile(t *testing.T) {
	w := plant(t, map[string]string{
		"go.mod":         "module example.invalid/shop\n\ngo 1.22\n",
		"price/price.go": "package price\n\nfunc Total(cents, n int) int { return cents * n }\n",
		"web/web.go":     "package web\n\nimport \"example.invalid/shop/price\"\n\nfunc Show() { println(price.Total(350, 2)) }\n",
		"main.go":        "package main\n\nimport \"example.invalid/shop/web\"\n\nfunc main() { web.Show() }\n",
		"store/store.go": "package store\n\nimport \"example.invalid/shop/web\"\n\nvar Show = web.Show\n",
	})
	w.playing(`"files":["main.js"]`, `"files":["main.go","go.mod","store/"]`, `"files":["screens/"]`, `"files":["web/"]`, `"files":["lists/"]`, `"files":["price/"]`,
		"when: customers\n", "when: percent\n"+writes("price/price.go", "package price\n\nfunc Total(cents, n int) int {\n\tif n >= 5 {\n\t\treturn cents * n * 9 / 10\n\t}\n\treturn cents * n\n}")+
			writes("price/node.json", `{"address":"price","does":"Works out what a customer pays.","children":[]}`)+"  say: Five or more cost less.\n\n"+
			"when: wrapped\n"+writes("price/gift-wrap/wrap.go", "package giftwrap\n\nfunc Fee(n int) int { return 200 * n }")+"  say: The fee is there.\n\nwhen: customers\n")
	w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
	w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
	if asked, head := w.ordersIn("10 percent off in price/price.go when somebody buys five or more pieces of one good."); len(asked) != 0 || head != "price" {
		t.Fatalf("asked %q, begun in %q", asked, head)
	}
	k := w.run("the discount", "10 percent", finished)
	// The new branch is made at once, and its worker waits until price is free.
	w.p.do("work", "build", map[string]any{"text": "Grow the branch price/gift-wrap: a Go function Fee that gives 200 cents for each wrapped piece."})
	job, question, _ := w.p.card()
	w.p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "grow"})
	soonTrue(t, "the new branch in the project", func() bool {
		return strings.Contains(w.says("ls-files", "price"), "gift-wrap/node.json") && w.says("status", "--porcelain") == ""
	})
	if w.has("price/node.json") {
		t.Fatal("price has a card already, so this is not the case")
	}
	k = w.run("the discount again", "10 percent", finished)
	if why := w.accept(k); why != "" || !strings.Contains(w.read("price/price.go"), "9 / 10") || !w.has("price/node.json") {
		t.Fatalf("not merged by one Accept: %q, and the card says %q", why, w.run("the discount", "10 percent", finished).Why)
	}
}

// Accept on work with a finding, which is also to be connected, merges nothing at first. The answer
// and the card in both windows say so and what to press, with the finding, and after Keep separate
// the next Accept merges.
func TestAnAcceptThatMergesNothingSaysSo(t *testing.T) {
	w := keptAsTree(t)
	w.playing(leavesIt, leavesIt, "  say: The basket is there.\n", "  say\n    | The basket is there.\n    |\n    | Join: main.js calls the basket\n")
	w.basket()
	k := w.broken()
	const says = "Nothing was merged yet. Choose whether to connect the branch before merging."
	if why := w.accept(k); !strings.Contains(why, says) {
		t.Fatalf("the answer to Accept is %q", why)
	}
	if strings.Contains(w.read("basket/index.js"), "lists") { // the branch began with an empty one
		t.Fatal("it was merged")
	}
	k = w.later("the question", "basket", asksAgain)
	for window, why := range map[string]string{"page": k.Why, "terminal": w.onGlass(k).Why} {
		if !strings.Contains(why, says) || !strings.Contains(why, "points sideways to lists") {
			t.Errorf("the card in the %s says %q", window, why)
		}
	}
	// It is no failed merge in Activity and Logs either.
	lines, err := w.r.needsOfWeb().Logs.LastLines(50)
	if err != nil {
		t.Fatal(err)
	}
	said := ""
	for _, l := range lines {
		said += l.Text + "\n"
	}
	if !strings.Contains(said, "has to wait: Nothing was merged yet.") || strings.Contains(said, "failed") {
		t.Errorf("Logs say %s", said)
	}
	if why := w.connects(k, false); why != "" {
		t.Fatal(why)
	}
	k = w.later("the card after Keep separate", "basket", func(k web.Run) bool { return finished(k) && chosenOnce(k) })
	if why := w.accept(k); why != "" || !strings.Contains(w.read("basket/index.js"), "lists") {
		t.Errorf("not merged by the next Accept: %q", why)
	}
}

// The engine connects a Go branch by a value of its type, whose methods it calls. That is a use.
func TestABranchUsedThroughItsTypeIsConnectedOnThePage(t *testing.T) {
	const starts = "package main\n\nimport \"example.invalid/shop/basket\"\n\nfunc main() {\n\tvar cart basket.Cart\n\tcart.Set(\"tea\", 2)\n}\n"
	w := plant(t, map[string]string{
		"go.mod":          "module example.invalid/shop\n\ngo 1.22\n",
		"main.go":         "package main\n\nfunc main() {}\n",
		"price/price.go":  "package price\n\nfunc Total(cents, n int) int { return cents * n }\n",
		"node.json":       `{"address":"","does":"Runs the shop.","children":["price"]}` + "\n",
		"price/node.json": `{"address":"price","does":"Works out what a customer pays.","children":[]}` + "\n",
	})
	w.playing("when: customers\n", "when: cart\n"+writes("basket/cart.go", "package basket\n\ntype Cart struct{ n map[string]int }\n\nfunc (c *Cart) Set(id string, n int) {\n\tif c.n == nil {\n\t\tc.n = map[string]int{}\n\t}\n\tc.n[id] = n\n}")+
		"  say\n    | The cart is there.\n    |\n    | Join: main.go calls the basket\n\nwhen: customers\n",
		"when it begins: Connect the branch at", "when it begins: Connect the branch at basket\n"+writes("main.go", starts)+"  wait: 200ms\n"+
			writes("node.json", `{"address":"","does":"Runs the shop.","children":["price","basket"]}`)+"  say: The program holds a cart now.\n\nwhen it begins: Connect the branch at")
	if asked, head := w.ordersIn("Grow the branch basket: a cart that holds what a customer picks."); len(asked) != 1 || head != "basket" {
		t.Fatalf("asked %q, begun in %q", asked, head)
	}
	w.run("the cart", "cart", finished)
	w.connect("cart")
	if why := w.accept(w.isConnected("cart")); why != "" || w.read("main.go") != starts {
		t.Errorf("not merged: %q, main.go is %q", why, w.read("main.go"))
	}
}
