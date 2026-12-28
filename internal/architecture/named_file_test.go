package architecture

import (
	"testing"
)

// plannedShop is a shop just after "Start this tree", with the plan that a real engine
// drew, and then the code that the lead wrote itself: the map was not drawn again.
func plannedShop(t *testing.T) *Project {
	t.Helper()
	p := holding(t, nil)
	p.converseWith = says(`{"name":"Shop","does":"Runs a small shop with goods, a basket and orders.","language":"go","branches":[
{"name":"goods","does":"Keeps the list of goods with their prices."},
{"name":"basket","does":"Holds what a customer has picked and counts the total."},
{"name":"orders","does":"Takes an order and keeps it."}]}`)
	finished(t, p.PlanTreeWith(t.Context(), "Make a small shop: a list of goods, a basket, an order", Worker{}))
	must(p.StartTree(t.Context()))
	written(t, p.folder, map[string]string{
		"src/goods/goods.go":   "package goods\n\ntype Good struct {\n\tID, Name string\n\tPrice int\n}\n\ntype Catalog struct{ Goods []Good }\n",
		"src/basket/basket.go": "package basket\n\ntype Item struct {\n\tName string\n\tPrice, Count int\n}\n\ntype Basket struct{ Items []Item }\n\nfunc (b *Basket) Total() int { return 0 }\n",
		"src/orders/orders.go": "package orders\n\ntype Order struct{ Total int }\n\nfunc Take(total int) Order { return Order{total} }\n",
	})
	return p
}

// settled is what Marshal needs so as not to ask: one place and no buttons.
func settled(t *testing.T, p *Project, words, want string) {
	t.Helper()
	found := must(p.FindPlace(t.Context(), words))
	if len(found.Choices) > 0 || len(found.Matches) == 0 || found.Matches[0].Address != want {
		t.Errorf("%s\nwants %s without a question, got choices %+v, matches %+v", words, want, found.Choices, found.Matches)
	}
}

// The titles under which the two orders were asked about, cut as they were.
const (
	countOrder = "In src/orders/orders.go add a function CountFromBasket that takes a *ba…"
	addOrder   = "In src/basket/basket.go add a function AddFromCatalog that takes a *goo…"
)

func TestNamedFileDecidesThePlace(t *testing.T) {
	p := plannedShop(t)
	settled(t, p, countOrder, "orders")
	settled(t, p, addOrder, "basket")
}

// The same rule for other ways of naming a file, on the map as it was and as it is drawn anew.
func TestNamedFileInOtherWords(t *testing.T) {
	p := plannedShop(t)
	for range 2 {
		for words, want := range map[string]string{
			"In src/orders/orders.go count what src/basket/basket.go holds": "orders",
			"Change `src/orders/orders.go` so that it imports src/basket.":  "orders",
			"Under src/basket/discount.go keep the discount of an order":    "basket",
			"In orders/orders.go add a count of the basket's pieces":        "orders",
			"In ./src/orders/orders.go, count the basket.":                  "orders",
			// The folder that is named as the place counts before a file that is only read.
			"In src/basket add a count, as src/orders/orders.go does it": "basket",
			// A folder that is asked for by its name counts before the file that is to read it.
			"Add a new folder orders, so that src/main.go can read it": "orders",
		} {
			settled(t, p, words, want)
		}
		must(p.FollowTree(t.Context()))
	}
}
