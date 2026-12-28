package architecture

import (
	"go/format"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// grownShop is the same shop later: every branch has a card, and a stock note, a badge, a
// receipt and a gift wrap fee have grown. The price has a bulk discount already.
func grownShop(t *testing.T) *Project {
	t.Helper()
	p := shopFrom(t, "testdata/branches.json")
	must(p.FollowTree(t.Context()))
	return p
}

// startedShop is a new shop just after "Start this tree".
func startedShop(t *testing.T, language string) (*Project, TreeStart) {
	t.Helper()
	p := holding(t, nil)
	p.converseWith = says(`{"name":"Shop","does":"Runs a small shop: goods, a basket and orders.","language":"` + language + `","branches":[
{"name":"goods","does":"Keeps the list of goods with names, prices and stock."},
{"name":"basket","does":"Holds the chosen goods with quantities and totals, given the goods as plain data."},
{"name":"order","does":"Turns the items and total it is given into an order with a status."}]}`)
	finished(t, p.PlanTreeWith(t.Context(), "Make a small shop: a list of goods, a basket, an order.", Worker{}))
	return p, must(p.StartTree(t.Context()))
}

const bulkWish = "10 percent off when somebody buys five or more pieces of one good"

func TestPriceIsOfferedAmongGrownBranches(t *testing.T) {
	p := grownShop(t)
	for _, wish := range []string{bulkWish, "A discount: " + bulkWish, "Give a 10 percent discount for ten or more pieces of one product"} {
		s := must(p.SuggestBranch(t.Context(), wish, ""))
		if s.Father != "price" && !slices.ContainsFunc(s.Choices, func(c Choice) bool { return c.Label == "price (price)" }) {
			t.Errorf("%s: price is not among the places: %+v", wish, s)
		}
		for _, c := range s.Choices {
			if strings.HasPrefix(c.Label, "badge") || strings.HasPrefix(c.Label, "receipt") {
				t.Errorf("%s: %s has only small words of the wish", wish, c.Label)
			}
		}
	}
}

func TestOrderFindsPriceAmongGrownBranches(t *testing.T) {
	found := must(grownShop(t).FindPlace(t.Context(), bulkWish))
	if len(found.Matches) == 0 || found.Matches[0].Address != "price" {
		t.Fatalf("%+v", found)
	}
}

func TestNamedNewFolder(t *testing.T) {
	const wish = "Under src add a new folder currencies with a plain list of the currencies the shop takes (code and sign), as data only, no functions. The root should hand this list on, so that others can read it from src/main.js; it does not use it itself."
	p, _ := startedShop(t, "javascript")
	ctx := t.Context()
	for _, words := range []string{wish, "Under src add a new folder currencies with a plain list of the currencies the s…"} {
		if found := must(p.FindPlace(ctx, words)); len(found.Matches)+len(found.Choices) > 0 {
			t.Errorf("places that were not named are offered: %+v", found)
		}
		if s := must(p.SuggestBranch(ctx, words, "")); s.Address != "currencies" || s.Father != "the root" || len(s.Choices) > 0 || s.Yes == "" {
			t.Errorf("the named folder is not offered: %+v", s)
		}
	}
	made := must(p.GrowBranch(ctx, TreeBranch{Address: "currencies", Does: wish}))
	if made.Folder != "src/currencies" {
		t.Fatal(made)
	}
	if found := must(p.FindPlace(ctx, wish)); len(found.Matches) == 0 || found.Matches[0].Address != "currencies" {
		t.Errorf("the folder that is there now is not found: %+v", found)
	}
}

// The lead looks up the father, which is there; the question about a place is about the branch,
// which is not.
func TestNewBranchUnderNamedFather(t *testing.T) {
	const wish = "Give a 10 percent discount for ten or more pieces of one product, in a new branch under price."
	p := grownShop(t)
	if found := must(p.FindPlace(t.Context(), wish)); len(found.Matches)+len(found.Choices) > 0 {
		t.Errorf("%+v", found)
	}
	l := p.Tools("marshal")
	if got := ask(t, l, "tree_find", `{"feature":"`+wish+`"}`); !strings.Contains(got, `"Address":"price"`) || strings.Contains(got, `"Label"`) {
		t.Error(got)
	}
	if got := ask(t, l, "tree_grow", `{"feature":"`+wish+`"}`); !strings.Contains(got, `"Address":"price/`) {
		t.Error(got)
	}
}

func TestNamedPlaces(t *testing.T) {
	p := grownShop(t)
	for wish, want := range map[string]string{
		"Grow a new branch \"refunds\" under the root.":                      "refunds",
		"Add a folder named money-back below price.":                         "price/money-back",
		"In price, add a new folder vouchers":                                "price/vouchers",
		"Create a new folder “coupons”, in price.":                           "price/coupons",
		"In the price folder create a new folder members for members only":   "price/members",
		"A loyalty bonus, in a new branch under price. Let a worker do it.":  "price/loyalty_bonus",
		"Give a worker a new branch below site, in TypeScript: a stock hint": "site/",
	} {
		s := must(p.SuggestBranch(t.Context(), wish, ""))
		if !strings.HasPrefix(s.Address, want) || !strings.HasSuffix(want, "/") && s.Address != want || len(s.Choices) > 0 {
			t.Errorf("%s: %+v", wish, s)
		}
	}
	// A place that is there and named comes first.
	const wrap = "A gift wrap note in price: a Go function that adds 200 cents for each wrapped piece. The web page must be able to use it."
	s := must(p.SuggestBranch(t.Context(), wrap, ""))
	if s.Father != "price" && (len(s.Choices) == 0 || s.Choices[0].Label != "price (price)") {
		t.Errorf("%+v", s)
	}
	// These name no folder.
	for _, wish := range []string{
		"Let a worker build a discount as a new branch, in the folder where prices are worked out: 10 percent off.",
		"Grow a new branch for a receipt: a Go function that writes the lines of a purchase as text.",
		"A new folder that holds pictures",
		"Add a new folder below billing",
	} {
		s := must(p.SuggestBranch(t.Context(), wish, ""))
		for _, wrong := range []string{"for", "that", "in", "below", "billing", "where"} {
			if s.Address == wrong {
				t.Errorf("%s: %+v", wish, s)
			}
		}
	}
}

func TestNamesOfGrownBranches(t *testing.T) {
	p := grownShop(t)
	for wish, want := range map[string][2]string{
		`A seasonal badge in site: a TypeScript function that puts "sale" before a name`: {"node-73697465", "site/seasonal_badge"},
		"A badge in site: a TypeScript function":                                         {"node-73697465", "site/badge"},
		"A stock note in site: a TypeScript function that adds a note":                   {"node-73697465", "site/stock_note"},
		"Currencies: a plain list of the currencies the shop takes, as data only":        {"tree-root", "currencies"},
		"A discount: " + bulkWish:                                                        {"node-7072696365", "price/discount"},
		"A gift card fee in price: a Go function that adds 200 cents":                    {"node-7072696365", "price/gift_card_fee"},
	} {
		if s := must(p.SuggestBranch(t.Context(), wish, want[0])); s.Address != want[1] {
			t.Errorf("%s: %s", wish, s.Address)
		}
	}
}

func TestMadeGoFilesAreFormatted(t *testing.T) {
	p, begun := startedShop(t, "go")
	grown := must(p.GrowBranch(t.Context(), TreeBranch{Address: "order/tax", Does: "Works out the tax."}))
	for _, file := range append(begun.Made, grown.Made...) {
		if !strings.HasSuffix(file, ".go") {
			continue
		}
		made := must(os.ReadFile(filepath.Join(p.folder, file)))
		if right := must(format.Source(made)); string(right) != string(made) {
			t.Errorf("%s is not in Go's format:\n%q\n%q", file, made, right)
		}
	}
}

func TestBranchWithHyphen(t *testing.T) {
	ctx := t.Context()
	for language, file := range map[string]string{"typescript": "index.ts", "go": "doc.go"} {
		p, _ := startedShop(t, language)
		grown, err := p.GrowBranch(ctx, TreeBranch{Address: "goods/stock-note", Does: `Shows "few left" beside a product.`})
		if err != nil {
			t.Errorf("%s: %v", language, err)
			continue
		}
		if grown.Address != "goods/stock-note" || !slices.Contains(grown.Made, "src/goods/stock-note/"+file) {
			t.Errorf("%s: %+v", language, grown)
		}
		if text := string(must(os.ReadFile(filepath.Join(p.folder, "src/goods/stock-note", file)))); language == "go" && !strings.HasSuffix(text, "\npackage stock_note\n") {
			t.Error(text)
		}
		clean(t, check("src", ".", nil, disk(t, p.folder)))
	}
	p, _ := startedShop(t, "python")
	if _, err := p.GrowBranch(ctx, TreeBranch{Address: "goods/stock-note", Does: "Shows a note."}); err == nil || !strings.Contains(err.Error(), "stock_note") {
		t.Errorf("python: %v", err)
	}
}

// Two parts can share a package and also have an import between their files.
func TestImportBesideUseInsidePackage(t *testing.T) {
	p := holding(t, map[string]string{
		"go.mod":                         "module example.org/task",
		"executor.go":                    "package task\nimport \"example.org/task/internal/fingerprint\"\ntype Executor struct{}\nfunc (e *Executor) Run() { fingerprint.Glob(); e.status() }",
		"status.go":                      "package task\nfunc (e *Executor) status() {}",
		"internal/fingerprint/glob.go":   "package fingerprint\nfunc Glob() {}",
		"internal/fingerprint/status.go": "package fingerprint\nimport \"example.org/task/internal/env\"\nfunc Status() { env.Get() }",
		"internal/env/env.go":            "package env\nfunc Get() {}",
		"compiler.go":                    "package task\nfunc compile() {}",
	})
	p.converseWith = says(`{"title":"Task","parts":[
{"id":"run","name":"Task execution","files":["executor.go","go.mod"]},
{"id":"checks","name":"Up-to-date checks","files":["status.go","internal/fingerprint/"]},
{"id":"variables","name":"Variables","files":["compiler.go","internal/env/"]}]}`)
	finished(t, p.CreateWith(t.Context(), "", Worker{}))
	var got []string
	for _, l := range must(p.Show(Look{})).Lines {
		got = append(got, l.ID)
	}
	slices.Sort(got)
	if want := []string{"checks>run>package", "checks>variables", "run>checks", "run>checks>package"}; !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

// Work is called after its beginning, which can end in the middle of a word.
func TestCutOffNameIsNoFolder(t *testing.T) {
	p, _ := startedShop(t, "javascript")
	for _, wish := range []string{"Under src add a new folder curren…", "Under src add a new folder named curren…", "Rewrite the new branch names in goods"} {
		s := must(p.SuggestBranch(t.Context(), wish, ""))
		if strings.HasSuffix(s.Address, "curren") || strings.HasSuffix(s.Address, "/names") {
			t.Errorf("%s: %+v", wish, s)
		}
	}
}

func TestNamedFolderOfSeveralParts(t *testing.T) {
	s := must(piecesShop(t).SuggestBranch(t.Context(), "A price tag in site", ""))
	if !strings.HasPrefix(s.Address, "site/") && (len(s.Choices) == 0 || !strings.HasSuffix(s.Choices[0].Label, "(site)")) {
		t.Fatalf("%+v", s)
	}
}

func TestFatherIsTheSameEachTime(t *testing.T) {
	p := grownShop(t)
	v := must(p.view(nil))
	for range 50 {
		if part := v.partIn("."); part != "tree-root" {
			t.Fatalf("the root is %q", part)
		}
	}
}
