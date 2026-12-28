//go:build unix

package work

import (
	"maps"
	"strings"
	"testing"
)

// A small shop in Go and TypeScript that was no tree before: no folder has a card, main.go starts
// the server, and only web uses price.
var oldShop = map[string]string{
	"go.mod":              "module example.invalid/shop\n\ngo 1.22\n",
	"main.go":             "// Command shop serves the shop on port 8080.\npackage main\n\nimport (\n\t\"example.invalid/shop/store\"\n\t\"example.invalid/shop/web\"\n)\n\nfunc main() {\n\ts := store.New()\n\ts.Add(store.Product{Name: \"tea\", Cents: 350})\n\tprintln(web.Cost(s))\n}\n",
	"store/store.go":      "// Package store keeps the products in memory.\npackage store\n\n// Product is one thing the shop sells. Cents is its price before tax.\ntype Product struct {\n\tName  string\n\tCents int\n}\n\n// Store holds the products by name.\ntype Store struct{ products map[string]Product }\n\n// New makes an empty store.\nfunc New() *Store { return &Store{products: map[string]Product{}} }\n\n// Add keeps a product.\nfunc (s *Store) Add(p Product) { s.products[p.Name] = p }\n\n// Get finds a product.\nfunc (s *Store) Get(name string) Product { return s.products[name] }\n",
	"price/price.go":      "// Package price works out what a customer pays.\npackage price\n\nimport \"example.invalid/shop/store\"\n\n// Tax is in percent.\nconst Tax = 12\n\n// Total is the price of n pieces with tax, in cents.\nfunc Total(p store.Product, n int) int { return p.Cents * n * (100 + Tax) / 100 }\n",
	"price/price_test.go": "package price\n\nimport \"example.invalid/shop/store\"\n\nvar tea = Total(store.Product{Name: \"tea\", Cents: 100}, 2)\n",
	"web/web.go":          "// Package web answers the shop's requests.\npackage web\n\nimport (\n\t\"example.invalid/shop/price\"\n\t\"example.invalid/shop/store\"\n)\n\n// Cost is the price of one tea.\nfunc Cost(s *store.Store) int { return price.Total(s.Get(\"tea\"), 1) }\n",
	"site/money.ts":       "export function cents(n: number): string {\n  return (n / 100).toFixed(2);\n}\n",
	"site/label.ts":       "import { cents } from \"./money\";\n\nexport function label(name: string, n: number): string {\n  return name + \": \" + cents(n);\n}\n",
}

func with(project, more map[string]string) map[string]string {
	all := maps.Clone(project)
	maps.Copy(all, more)
	return all
}

var wrapped = map[string]string{
	"price/giftwrap.go": "package price\n\n// GiftWrapFee returns the fee in cents for the wrapped pieces.\nfunc GiftWrapFee(wrapped int) int {\n\tif wrapped <= 0 {\n\t\treturn 0\n\t}\n\treturn 200 * wrapped\n}\n",
	"price/node.json":   "{\n  \"address\": \"price\",\n  \"does\": \"Calculates taxed product totals and gift wrap fees in cents.\",\n  \"children\": []\n}\n",
}

const wrapReport = "Added GiftWrapFee in price/giftwrap.go, charging 200 cents per wrapped piece. Added price/giftwrap_test.go and price/node.json.\n\nAll Go tests passed.\n\nJoin: price/price.go Add GiftWrapFee(wrapped) to Total using the wrapped piece count.\nJoin: node.json Create the root card and list price as a child."

// The worker of price asked for a change in price/price.go. The card left that out and asked for a
// call of price in main.go, which web calls already, and Connect put a line there that nobody needs.
func TestARequestInTheWorkersOwnFolderIsItsOwnToMake(t *testing.T) {
	project := with(oldShop, wrapped)
	invented := func(t *testing.T, run Run) {
		t.Helper()
		if len(run.Join) != 1 || !strings.HasPrefix(run.Join[0], "node.json ") || run.Connection == nil {
			t.Errorf("not only the card is left to connect: %q", run.Join)
		}
	}
	t.Run("and it makes it", func(t *testing.T) {
		sent, run := workedIn(t, project, "price", "price", nil, wrapReport, "Total adds the fee now.\nJoin: node.json Create the root card and list price as a child.")
		if len(sent) != 2 || !strings.Contains(sent[1], "price/price.go Add GiftWrapFee(wrapped) to Total") || !strings.Contains(sent[1], "yourself") {
			t.Errorf("not sent back to make its own edit: %d turns", len(sent))
		}
		invented(t, run)
		if strings.Contains(run.Why, "price/price.go") {
			t.Error(run.Why)
		}
	})
	t.Run("and it only asks again", func(t *testing.T) { // the order told it to ask
		_, run := workedIn(t, project, "price", "price", nil, wrapReport)
		if !strings.Contains(run.Why, "price/price.go Add GiftWrapFee(wrapped) to Total") {
			t.Errorf("left out without a word: %q", run.Why)
		}
		invented(t, run)
	})
}

var priceCard = attempt{
	folder: "price", order: "A gift wrap fee in price.", project: oldShop, worker: wrapped,
	join:  []string{"node.json Create the root card and list price as a child."},
	turns: []map[string]string{{"node.json": `{"address":"","does":"Starts the shop server.","children":["price"]}`}},
}

// Its card is all that such a folder needs, because the shop calls it already. A line in main.go
// that prints one fee is no connection.
func TestAFolderInUseIsConnectedByItsCard(t *testing.T) {
	t.Run("in Go", func(t *testing.T) {
		priceCard.acceptedAfterConnect(t)
		if _, _, sent, _ := priceCard.connect(t); !strings.Contains(sent[0], "uses price already") || strings.Contains(sent[0], "No file is named that uses the branch") {
			t.Error("asked for a call that nobody needs:\n", sent[0])
		}
	})
	t.Run("with a call that nobody asked for", func(t *testing.T) {
		main := strings.NewReplacer("import (\n", "import (\n\t\"example.invalid/shop/price\"\n", "\tprintln(web", "\tprintln(\"Gift wrap costs\", price.GiftWrapFee(1))\n\tprintln(web").Replace(oldShop["main.go"])
		c := priceCard.after(with(priceCard.turns[0], map[string]string{"main.go": main}))
		if _, _, _, last := c.connect(t); last.Kind != Failed {
			t.Error("a line that nobody needs is offered to the user")
		}
	})
	t.Run("in a script of another folder", func(t *testing.T) {
		c := priceCard
		c.project = map[string]string{"main.js": "import { cost } from './web/index.js'\ncost()\n", "price/total.js": "export const total = n => n\n",
			"web/index.js": "import { total } from '../price/total.js'\nexport const cost = () => total(1)\n"}
		c.worker = map[string]string{"price/node.json": `{"address":"price","children":[]}`, "price/wrap.js": "export const wrap = n => 200 * n\n"}
		c.acceptedAfterConnect(t)
	})
	for name, web := range map[string]string{
		"used nowhere":                      "package web\n",
		"a package of that name from afar":  "package web\n\nimport \"example.org/price\"\n\nvar Cost = price.Total(1)\n",
		"only imported":                     "package web\n\nimport _ \"example.invalid/shop/price\"\n",
		"only named in a comment of others": "package web\n\n// price.Total comes here\n",
	} {
		t.Run(name, func(t *testing.T) {
			c := priceCard
			c.project = with(oldShop, map[string]string{"web/web.go": web})
			if _, _, sent, last := c.connect(t); last.Kind != Failed || !strings.Contains(last.Text, "still needs a call") || !strings.Contains(sent[0], "No file is named that uses the branch") {
				t.Error("a card alone was enough: ", last)
			}
		})
	}
}
