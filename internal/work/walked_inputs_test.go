//go:build unix

package work

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"
)

const totalWrapped = `// Package price works out what a customer pays.
package price

import (
	"example.invalid/shop/price/gift-wrap"
	"example.invalid/shop/store"
)

// Tax is in percent.
const Tax = 12

// Total is the price of n pieces with tax and the fee for the wrapped ones, in cents.
func Total(p store.Product, n int, wrapped int) int {
	total := p.Cents * n * (100 + Tax) / 100
	return total + gift_wrap.Fee(wrapped)
}
`

// The branch of the walk gives Total one more input, and the order asked for exactly that. A real
// engine did it and brought the callers along: web, and the test beside it.
var moreInputs = attempt{
	folder: "price/gift-wrap", order: "Grow the branch price/gift-wrap: a fee of 200 cents for each wrapped piece.",
	project: with(oldShop, map[string]string{"price/node.json": `{"address":"price","does":"Works out the price with tax.","children":[]}`}),
	worker: map[string]string{
		"price/gift-wrap/node.json": `{"address":"price/gift-wrap","does":"Gives the fee for wrapped pieces.","children":[]}`,
		"price/gift-wrap/fee.go":    "// Package gift_wrap is the fee for wrapping.\npackage gift_wrap\n\n// Fee is 200 cents for each wrapped piece.\nfunc Fee(wrapped int) int { return 200 * wrapped }\n",
	},
	join: []string{
		`price/price.go import "example.invalid/shop/price/gift-wrap" and change Total to func Total(p store.Product, n int, wrapped int) int, keeping the existing bulk and tax calculation on the product total and returning total + gift_wrap.Fee(wrapped)`,
		"price/node.json list gift-wrap as a child",
	},
	turns: []map[string]string{{
		"price/price.go":      totalWrapped,
		"price/price_test.go": strings.Replace(oldShop["price/price_test.go"], ", 2)", ", 2, 0)", 1) + "\nvar wrappedTea = Total(store.Product{Name: \"tea\", Cents: 100}, 2, 1)\n",
		"web/web.go":          strings.Replace(oldShop["web/web.go"], ", 1)", ", 1, 0)", 1),
		"price/node.json":     `{"address":"price","does":"Works out the price with tax and gift wrap.","children":["gift-wrap"]}`,
	}},
}

func TestTheCallersOfAChangedFunctionComeAlong(t *testing.T) {
	t.Run("connected and accepted", func(t *testing.T) {
		r := moreInputs.acceptedAfterConnectBut(t)
		main := r.files[r.refs["main"]]
		if !strings.Contains(main["web/web.go"], ", 1, 0)") || !strings.Contains(main["price/price_test.go"], ", 2, 0)") {
			t.Error("the callers are as they were")
		}
	})
	t.Run("and shown before Accept", func(t *testing.T) {
		h, _, sent, _ := moreInputs.connect(t)
		runs, err := h.SavedRuns()
		if err != nil || !strings.Contains(runs[0].Why, "price/price_test.go and web/web.go") || !strings.Contains(runs[0].Why, "still builds with this connection") {
			t.Fatalf("%q %v", runs[0].Why, err)
		}
		if got := runs[0].Connected.Also; !slices.Equal(got, []string{"price/price_test.go", "web/web.go"}) {
			t.Errorf("%q", got)
		}
		if strings.Contains(sent[0], "do not change the arguments") || !strings.Contains(sent[0], "asks for other inputs of a function") {
			t.Error("the order still contradicts itself:\n", sent[0])
		}
	})
	t.Run("after it was sent back", func(t *testing.T) {
		first := with(moreInputs.turns[0], nil)
		delete(first, "web/web.go")
		delete(first, "price/price_test.go")
		moreInputs.after(first, moreInputs.turns[0]).acceptedAfterConnectBut(t)
	})
	// Go does not check a package while one that it imports has an error, so main.go is named only
	// after web/web.go is right.
	t.Run("one after the other", func(t *testing.T) {
		c := moreInputs
		main := strings.NewReplacer("import (\n", "import (\n\t\"example.invalid/shop/price\"\n", "println(web.Cost(s))", "println(web.Cost(s), price.Total(s.Get(\"tea\"), 2))").Replace(oldShop["main.go"])
		c.project = with(c.project, map[string]string{"main.go": main})
		c = c.after(with(c.turns[0], map[string]string{"main.go": strings.Replace(main, "\"), 2)", "\"), 2, 0)", 1)}))
		c.compiler = func(ctx context.Context, folder, command string, out io.Writer) int {
			var all strings.Builder
			code := compiles(ctx, folder, command, &all)
			for line := range strings.Lines(all.String()) {
				if !strings.Contains(line, "main.go") || !strings.Contains(all.String(), "web/web.go") {
					_, _ = io.WriteString(out, line)
				}
			}
			return code
		}
		h, _, _, last := c.connect(t)
		runs, err := h.SavedRuns()
		if err != nil || last.Kind != Finished {
			t.Fatal("not connected: ", last.Text, err)
		}
		if got := runs[0].Connected.Also; len(got) != 3 || !slices.Contains(got, "main.go") {
			t.Errorf("%q", got)
		}
	})
	t.Run("in a project below the top of its repository", func(t *testing.T) {
		c := moreInputs
		c.sub = "shop/"
		h, r, _, last := c.connect(t)
		runs, err := h.SavedRuns()
		if err != nil || last.Kind != Finished {
			t.Fatal("not connected: ", last.Text, err)
		}
		if got := runs[0].Connected.Also; !slices.Equal(got, []string{"price/price_test.go", "web/web.go"}) {
			t.Errorf("%q", got)
		}
		if _, _, err := h.Decide(t.Context(), "run", runs[0].Decision, true, "", nil); err != nil {
			t.Fatal(err)
		}
		if got := r.files[r.refs["main"]]["shop/web/web.go"]; !strings.Contains(got, ", 1, 0)") {
			t.Error(got)
		}
	})
	refused := func(t *testing.T, c attempt, file string) string {
		t.Helper()
		h, _, _, last := c.connect(t)
		if last.Kind != Failed || !strings.Contains(last.Text, file) {
			t.Fatalf("%s: %q", last.Kind, last.Text)
		}
		if runs, err := h.SavedRuns(); err != nil || !strings.Contains(runs[0].Why, last.Text) {
			t.Error(runs, err)
		}
		return last.Text
	}
	also := func(more map[string]string) attempt { return moreInputs.after(with(moreInputs.turns[0], more)) }
	t.Run("but not a file that needs nothing", func(t *testing.T) {
		refused(t, also(map[string]string{"store/store.go": oldShop["store/store.go"] + "\n// Changed.\n"}), "store/store.go")
	})
	t.Run("nor one that loses its call", func(t *testing.T) {
		refused(t, also(map[string]string{"web/web.go": "package web\n\nimport \"example.invalid/shop/store\"\n\nfunc Cost(s *store.Store) int { return 0 }\n"}), "web/web.go")
	})
	t.Run("nor where main did not build before", func(t *testing.T) {
		c := moreInputs
		c.project = with(c.project, map[string]string{"main.go": "package main\n\nfunc main() { lost() }\n"})
		if text := refused(t, c, "web/web.go"); strings.Contains(text, "Connect the branch again") {
			t.Error("offers what cannot help: ", text)
		}
	})
	t.Run("nor where nothing can be compiled", func(t *testing.T) {
		c := saleBadge.after(with(saleBadge.turns[0], map[string]string{"site/money.ts": "export function cents(n: number, sale: boolean): string {\n  return (n / 100).toFixed(2);\n}\n"}))
		c.project = with(c.project, nil)
		delete(c.project, "go.mod")
		if text := refused(t, c, "site/money.ts"); strings.Contains(text, "Connect the branch again") {
			t.Error("offers what cannot help: ", text)
		}
	})
}
