package connect

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestNamedFilesStillRespectBranchLimits(t *testing.T) {
	for _, edit := range []struct{ status, file string }{
		{"M", "src/basket/basket.go"},
		{"A", "src/extra.go"},
		{"A", "src/catalog/node.json"},
		{"D", "src/node.json"},
		{"A", "../node.json"},
	} {
		git := func(context.Context, string, ...string) (string, string, int) {
			return edit.status + "\x00shop/" + edit.file + "\x00", "", 0
		}
		if Check(t.Context(), git, ".", "shop/", "src/basket", "worker", "joined", []string{edit.file + " change"}) == nil {
			t.Error("allowed", edit)
		}
	}
}

func TestDiscountNeedsMoreThanACard(t *testing.T) {
	git := func(context.Context, string, ...string) (string, string, int) {
		return "A\x00price/node.json\x00", "", 0
	}
	if Check(t.Context(), git, ".", "", "price/give_discount_ten", "worker", "joined", []string{
		`price/node.json add a card with address "price", does "Work out what a customer pays", children ["give_discount_ten"], imports []`,
		"price/price.go call the discount from Total",
	}) == nil {
		t.Fatal("a card alone left the discount unused")
	}
}

func TestDiscountMustBeUsed(t *testing.T) {
	const original = "package price\nfunc Total(n int) int { return n }"
	card := `{"children":["give_discount_ten"]}`
	code := original + "\n// give_discount_ten.Apply(n)"
	git := func(_ context.Context, _ string, args ...string) (string, string, int) {
		switch args[0] {
		case "diff-tree":
			return "A\x00price/node.json\x00M\x00price/price.go\x00", "", 0
		case "show":
			if args[1] == "joined:price/node.json" {
				return card, "", 0
			}
			if args[1] == "worker:price/price.go" {
				return original, "", 0
			}
			if args[1] == "joined:price/price.go" {
				return code, "", 0
			}
		}
		t.Fatal(args)
		return "", "", 1
	}
	check := func() error {
		return Check(t.Context(), git, ".", "", "price/give_discount_ten", "worker", "joined", []string{"price/node.json add child", "price/price.go call the discount"})
	}
	if check() == nil {
		t.Error("a comment was enough to connect the discount")
	}
	code = `package price
import discount "shop/price/give_discount_ten"
func Total(n int) int { return discount.Apply(n) }`
	if err := check(); err != nil {
		t.Fatal(err)
	}
	card = `{"children":[]}`
	if check() == nil {
		t.Error("the parent card did not list the discount")
	}
}

func TestOrderedParentEdit(t *testing.T) {
	const order = "Work out the price for a member: five percent off a total in cents, and let price.go offer it as MemberTotal"
	files := OrderedFiles("price/work_out_price", order+" Also update ./app/start.js and `docs/my file.md`.")
	if !slices.Equal(files, []string{"price/price.go", "price.go", "app/start.js", "docs/my file.md"}) {
		t.Fatal(files)
	}
	if files := OrderedFiles("price/work_out_price", "Work on another/price.go and ../bad.go"); !slices.Equal(files, []string{"another/price.go"}) {
		t.Fatal(files)
	}
}

func TestNoParentSourceForCall(t *testing.T) {
	if _, err := MissingEdit(t.TempDir(), "orders", []string{"node.json add orders"}); err == nil {
		t.Fatal("a card alone cannot call orders")
	}
}

func TestParentCardAloneIsNotAConnection(t *testing.T) {
	git := func(context.Context, string, ...string) (string, string, int) {
		return "A\x00price/node.json\x00", "", 0
	}
	if Check(t.Context(), git, ".", "", "price/discount", "before", "after", []string{"price/node.json list discount"}) == nil {
		t.Fatal("accepted a card without a call")
	}
}

func TestExistingCardStillNeedsUse(t *testing.T) {
	git := func(_ context.Context, _ string, args ...string) (string, string, int) {
		switch args[0] {
		case "diff-tree":
			return "M\x00price/price.go\x00", "", 0
		case "show":
			if args[1] == "after:price/node.json" {
				return `{"children":["discount"]}`, "", 0
			}
			return "package price\n// discount.Apply()", "", 0
		}
		t.Error(args)
		return "", "", 1
	}
	if Check(t.Context(), git, ".", "", "price/discount", "before", "after", []string{"price/price.go call discount"}) == nil {
		t.Error("comment accepted with an existing card")
	}
}

func TestScriptConnectionNeedsRegistration(t *testing.T) {
	code := "// register(basket)"
	git := func(_ context.Context, _ string, args ...string) (string, string, int) {
		switch args[0] {
		case "diff-tree":
			return "M\x00app.js\x00", "", 0
		case "show":
			switch args[1] {
			case "after:node.json":
				return `{"children":["basket"]}`, "", 0
			case "before:app.js":
				return "start()", "", 0
			case "after:app.js":
				return code, "", 0
			}
		}
		t.Error(args)
		return "", "", 1
	}
	check := func() error {
		return Check(t.Context(), git, ".", "", "basket", "before", "after", []string{"app.js register basket"})
	}
	if check() == nil {
		t.Error("a comment connected the basket")
	}
	code = "register(orders)"
	if check() == nil {
		t.Error("another branch connected the basket")
	}
	code = "register(basket)"
	if err := check(); err != nil {
		t.Error(err)
	}
}

// Only the card was asked for and the parent has several code files. The connection may use
// the branch in one of them, and has to.
func TestConnectionChoosesTheCaller(t *testing.T) {
	changed, code := "M\x00price/node.json\x00M\x00price/total.go\x00", ""
	git := func(_ context.Context, _ string, args ...string) (string, string, int) {
		switch {
		case args[0] == "diff-tree":
			return changed, "", 0
		case args[1] == "after:price/node.json":
			return `{"children":["discount"]}`, "", 0
		case args[1] == "after:price/total.go":
			return code, "", 0
		}
		return "package price", "", 0
	}
	requests := []string{"price/node.json list discount"}
	check := func() error {
		return Check(t.Context(), git, ".", "", "price/discount", "before", "after", requests)
	}
	code = "package price\nimport \"shop/price/discount\"\nvar Off = discount.Off(1)"
	if err := check(); err != nil {
		t.Error(err)
	}
	if told := Choose("price/discount", requests); !strings.Contains(told, "price") {
		t.Error(told)
	}
	if Choose("price/discount", append(requests, "price/total.go call discount")) != "" {
		t.Error("the file was named already")
	}
	code = "package price"
	if check() == nil {
		t.Error("nothing calls the branch")
	}
	for _, more := range []string{"M\x00price/other.go\x00", "M\x00orders/orders.go\x00", "A\x00price/new.go\x00"} {
		code = "package price\nimport \"shop/price/discount\"\nvar Off = discount.Off(1)"
		changed = "M\x00price/node.json\x00M\x00price/total.go\x00" + more
		if check() == nil {
			t.Error("allowed more", more)
		}
	}
}
