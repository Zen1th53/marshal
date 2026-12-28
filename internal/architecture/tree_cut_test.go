package architecture

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

const shopCard = `{"address":"","does":"Serves the shop.","children":["price"]}`

// The branch price/coupon was grown for an order whose work was declined: it goes again, with its
// name in the card above, and only while nobody has put anything into it.
func TestABranchThatNobodyFilledGoesAgain(t *testing.T) {
	shop := map[string]string{"main.go": "package main\n\nfunc main() {}\n", "go.mod": "module example.invalid/shop\n\ngo 1.22\n", "node.json": shopCard,
		"price/price.go": "package price\n\n// Tax is in percent.\nconst Tax = 12\n", "price/node.json": `{"address":"price","does":"Prices.","children":["cart"]}`,
		"price/cart/cart.go": "package cart\n", "price/cart/node.json": `{"address":"price/cart","does":"A cart.","children":[]}`}
	for name, c := range map[string]struct {
		more map[string]string // put into it after it had grown
		goes bool
	}{
		"nothing else in it": {goes: true},
		"a file more":        {more: map[string]string{"price/coupon/coupon.go": "package coupon\n"}},
		"its file changed":   {more: map[string]string{"price/coupon/doc.go": "// Takes 5 off.\npackage coupon\n\nconst Off = 5\n"}},
		"a branch in it":     {more: map[string]string{"price/coupon/code/node.json": `{"address":"price/coupon/code","does":"Codes.","children":[]}`}},
		"used by other code": {more: map[string]string{"price/price.go": "package price\n\nimport _ \"example.invalid/shop/price/coupon\"\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			p := holding(t, shop)
			grown, err := p.GrowBranch(t.Context(), TreeBranch{Address: "price/coupon", Does: "Takes a coupon off."})
			if err != nil {
				t.Fatal(err)
			}
			written(t, p.folder, c.more)
			before := disk(t, p.folder)
			removed, changed, err := p.RemoveBranch(t.Context(), "price/coupon")
			if err != nil {
				t.Fatal(err)
			}
			if !c.goes {
				if len(removed)+len(changed) > 0 || !reflect.DeepEqual(before, disk(t, p.folder)) {
					t.Errorf("taken away: %q %q", removed, changed)
				}
				return
			}
			if !slices.Equal(removed, grown.Made) || !slices.Equal(changed, grown.Changed) {
				t.Errorf("%q %q, grown were %q %q", removed, changed, grown.Made, grown.Changed)
			}
			if _, err := os.Stat(filepath.Join(p.folder, "price", "coupon")); err == nil {
				t.Error("the folder is still there")
			}
			if _, err := p.TreeHead(t.Context(), "price/coupon", ""); err != ErrNoBranch {
				t.Error(err)
			}
			if again, changed, err := p.RemoveBranch(t.Context(), "price/coupon"); err != nil || len(again)+len(changed) > 0 {
				t.Errorf("a second time: %q %q %v", again, changed, err)
			}
			if _, err := p.GrowBranch(t.Context(), TreeBranch{Address: "price/coupon", Does: "Takes a coupon off."}); err != nil {
				t.Error("it cannot grow again: ", err)
			}
		})
	}
}
