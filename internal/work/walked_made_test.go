//go:build unix

package work

import (
	"slices"
	"strings"
	"testing"
)

// The order named price/price.go, so the worker of price/discount gave Total its new input itself.
// Its only request was the card.
var discountMade = attempt{
	folder: "price/discount", order: "price/discount: a Go function that takes a percent off a sum. Total in price/price.go must take the percent as a new argument and use it.",
	project: oldShop,
	worker: map[string]string{
		"price/discount/node.json":   `{"address":"price/discount","does":"Takes a percent off a sum.","children":[],"imports":[]}`,
		"price/discount/discount.go": "package discount\n\n// Apply takes percent (0 to 100) off sum, rounding the result down to whole cents.\nfunc Apply(sum, percent int) int {\n\treturn sum * (100 - percent) / 100\n}\n",
		"price/price.go":             discountTotal,
	},
	join: []string{"price/node.json Create the price card listing discount as a child."},
	obeys: func(order string, edits map[string]string) map[string]string {
		if _, card := edits["price/node.json"]; card || strings.Contains(order, "work had already given it other inputs") {
			return edits
		}
		return map[string]string{"price/price.go": oldTotalBack} // as the order asked where no request names the input
	},
}

const (
	discountCard  = "{\n  \"address\": \"price\",\n  \"does\": \"Calculates the total in cents by applying tax and then a percentage discount.\",\n  \"children\": [\"discount\"],\n  \"imports\": []\n}\n"
	discountTotal = "// Package price works out what a customer pays.\npackage price\n\nimport (\n\t\"example.invalid/shop/price/discount\"\n\t\"example.invalid/shop/store\"\n)\n\n// Tax is in percent.\nconst Tax = 12\n\n// Total applies the percentage discount to the taxed price of n pieces in cents.\nfunc Total(p store.Product, n, percent int) int {\n\ttaxed := p.Cents * n * (100 + Tax) / 100\n\treturn discount.Apply(taxed, percent)\n}\n"
	oldTotalBack  = "// Package price works out what a customer pays.\npackage price\n\nimport (\n\t\"example.invalid/shop/price/discount\"\n\t\"example.invalid/shop/store\"\n)\n\n// Tax is in percent.\nconst Tax = 12\n\n// Total returns the taxed price of n pieces in cents.\nfunc Total(p store.Product, n int) int {\n\treturn TotalWithDiscount(p, n, 0)\n}\n\n// TotalWithDiscount applies a percentage discount after tax.\nfunc TotalWithDiscount(p store.Product, n, percent int) int {\n\ttaxed := p.Cents * n * (100 + Tax) / 100\n\treturn discount.Apply(taxed, percent)\n}\n"
	optionalTotal = "// Package price works out what a customer pays.\npackage price\n\nimport (\n\t\"example.invalid/shop/price/discount\"\n\t\"example.invalid/shop/store\"\n)\n\n// Tax is in percent.\nconst Tax = 12\n\n// Total takes an optional discount in percent.\nfunc Total(p store.Product, n int, percent ...int) int {\n\ttaxed := p.Cents * n * (100 + Tax) / 100\n\tif len(percent) == 0 {\n\t\treturn taxed\n\t}\n\treturn discount.Apply(taxed, percent[0])\n}\n"
)

// Connect took back what the worker had made and was then refused for it, three times out of three.
func TestAConnectionKeepsWhatTheWorkerMade(t *testing.T) {
	web := strings.Replace(oldShop["web/web.go"], ", 1)", ", 1, 0)", 1)
	test := strings.Replace(oldShop["price/price_test.go"], ", 2)", ", 2, 0)", 1)
	card := map[string]string{"price/node.json": discountCard}
	t.Run("and repairs the callers", func(t *testing.T) {
		c := discountMade.after(card, map[string]string{"web/web.go": web, "price/price_test.go": test})
		r := c.acceptedAfterConnect(t)
		if got := r.files[r.refs["main"]]["price/price.go"]; got != discountTotal {
			t.Error("the work of the worker is changed:\n", got)
		}
		h, _, sent, _ := c.connect(t)
		runs, err := h.SavedRuns()
		if err != nil || !slices.Equal(runs[0].Connected.Also, []string{"price/price_test.go", "web/web.go"}) {
			t.Error("the card does not name the callers: ", runs, err)
		}
		for _, order := range sent {
			if !strings.Contains(order, "What the work in this copy has made stays") {
				t.Error("the order lets the engine take the work back:\n", order)
			}
		}
		c.builds = &Built{State: CheckFailed, Output: "vet: web/web.go:10:67: not enough arguments in call to price.Total"}
		if _, _, sent, _ = c.connect(t); !strings.Contains(sent[0], "Bring these calls along") || !strings.Contains(sent[0], "web/web.go:10:67") {
			t.Error("the first order does not say what is known already:\n", sent[0])
		}
	})
	// The engine can still do otherwise. Connecting once more ended the same way each time; what
	// helped was to send the work back with the names of these files.
	refused := func(t *testing.T, c attempt, callers string) {
		t.Helper()
		c.obeys = nil
		h, _, _, last := c.connect(t)
		if last.Kind != Failed || !strings.Contains(last.Text, "price/price.go") || strings.Contains(last.Text, "Connect the branch again") || !strings.Contains(last.Text, "Send the work back and name "+callers) {
			t.Errorf("%s: %q", last.Kind, last.Text)
		}
		if runs, err := h.SavedRuns(); err != nil || !strings.Contains(runs[0].Why, last.Text) {
			t.Error("not on the card: ", runs, err)
		}
	}
	t.Run("or says what helps", func(t *testing.T) {
		refused(t, discountMade.after(card, map[string]string{"price/price.go": oldTotalBack}), "price/price_test.go and web/web.go")
	})
	t.Run("or says what still helps when one caller is left", func(t *testing.T) {
		c := discountMade.after(map[string]string{"price/node.json": discountCard, "price/price.go": optionalTotal})
		c.worker = with(c.worker, map[string]string{"web/web.go": web})
		refused(t, c, "price/price_test.go")
	})
}
