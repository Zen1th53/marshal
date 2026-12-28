package marshal

import (
	"strings"
	"testing"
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
