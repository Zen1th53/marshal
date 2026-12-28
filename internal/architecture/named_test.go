package architecture

import (
	"slices"
	"strings"
	"testing"
)

// studiedShop is a studied shop without cards, in which a stock note has grown below site.
func studiedShop(t *testing.T) *Project {
	t.Helper()
	p := shopFrom(t, "testdata/named.json")
	must(p.GrowBranch(t.Context(), TreeBranch{Address: "site/stock-note", Does: "Create only site/stock-note with a TypeScript function taking a name an…"}))
	return p
}

const wrapOrder = "price/gift-wrap: a Go function that gives 200 cents for each wrapped piece. Total in price/price.go must take the number of wrapped pieces as a new last argument."

func TestOrderBeginsWithNewFolder(t *testing.T) {
	p := studiedShop(t)
	for _, order := range []string{wrapOrder, "price/gift-wrap: a Go function that gives 200 cents for each wrapped pi…"} {
		s := must(p.SuggestBranch(t.Context(), order, ""))
		if s.Address != "price/gift-wrap" || s.Father != "Price calculation" || len(s.Choices) > 0 || s.Yes == "" {
			var offered []string
			for _, c := range s.Choices {
				offered = append(offered, c.Label)
			}
			t.Errorf("price/gift-wrap is not offered, but %q: %s", offered, s.Question)
		}
		if found := must(p.FindPlace(t.Context(), order)); len(found.Matches)+len(found.Choices) > 0 {
			t.Errorf("places that were not named are found: %+v", found)
		}
	}
	made := must(p.GrowBranch(t.Context(), TreeBranch{Address: "price/gift-wrap", Does: wrapOrder}))
	if !slices.Contains(made.Made, "price/gift-wrap/node.json") {
		t.Fatal(strings.Join(made.Made, " "))
	}
}

func TestPathBeforeColon(t *testing.T) {
	p := studiedShop(t)
	for order, want := range map[string]string{
		"`price/gift-wrap`: a fee for wrapped pieces":              "price/gift-wrap",
		"./price/gift_wrap/: a fee for wrapped pieces":             "price/gift_wrap",
		"Price/Gift-Wrap: a fee for wrapped pieces":                "price/gift-wrap",
		"Add a new folder price/gift-wrap: a fee for wrapped ones": "price/gift-wrap",
		"site/stock-note/colors: the color of each note":           "site/stock-note/colors",
		"price/web: the price that the page shows":                 "price/web",
	} {
		if s := must(p.SuggestBranch(t.Context(), order, "")); s.Address != want || len(s.Choices) > 0 {
			t.Errorf("%s: %+v", order, s)
		}
	}
	// These name no new folder. The place of the last two is not there.
	for _, order := range []string{
		"price/price.go: round the total",
		"The total in price/gift: round it",
		"price/total should round, and more: a test",
		"go/parser: reads the price list",
		"billing/fees: the fees of a card",
	} {
		s := must(p.SuggestBranch(t.Context(), order, ""))
		for _, wrong := range []string{"gift", "total", "parser", "fees"} {
			if s.Address == wrong || strings.HasSuffix(s.Address, "/"+wrong) {
				t.Errorf("%s: %+v", order, s)
			}
		}
	}
}

func TestPathFromRootFolder(t *testing.T) {
	p, _ := startedShop(t, "javascript")
	for order, want := range map[string]string{
		"src/currencies: a plain list of the currencies the shop takes": "currencies",
		"src/goods/labels: a name for each good":                        "goods/labels",
		"goods/labels: a name for each good":                            "goods/labels",
	} {
		if s := must(p.SuggestBranch(t.Context(), order, "")); s.Address != want || len(s.Choices) > 0 {
			t.Errorf("%s: %+v", order, s)
		}
	}
}

// Two folders have the same name here. The one that the order names is there already.
func TestPathOfFolderThatIsThere(t *testing.T) {
	p := studiedShop(t)
	ctx := t.Context()
	must(p.GrowBranch(ctx, TreeBranch{Address: "price/stock-note", Does: "Counts what is left."}))
	for _, father := range []string{"price", "site"} {
		order := father + "/stock-note: say it in capitals"
		if found := must(p.FindPlace(ctx, order)); len(found.Matches) == 0 || found.Matches[0].Address != father+"/stock-note" || len(found.Choices) > 0 {
			t.Errorf("%s: %+v", order, found)
		}
	}
}
