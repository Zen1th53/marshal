package connect

import (
	"context"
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
	var restored string
	git := func(_ context.Context, _ string, args ...string) (string, string, int) {
		switch args[0] {
		case "diff-tree":
			return "M\x00price/price.go\x00A\x00price/work_out_price/member.go\x00", "", 0
		case "diff":
			return "", "", 0
		case "--literal-pathspecs":
			if args[1] == "restore" && args[2] == "--source=base" {
				restored = args[len(args)-1]
				return "", "", 0
			}
		}
		t.Fatal(args)
		return "", "", 1
	}
	separate := func(text string) string {
		return Separate(t.Context(), git, "worker", "", "price/work_out_price", "base", "tip", text)
	}
	if separate("Work on another/price.go") != "" || restored != "" {
		t.Fatal("an unrelated file was treated as part of the order")
	}
	if got := separate(order); got != "price/price.go" || restored != got {
		t.Fatal("parent edit was not set aside for connection", got, restored)
	}
}

func TestNoParentSourceForCall(t *testing.T) {
	if _, err := MissingEdit(t.TempDir(), "orders", []string{"node.json add orders"}); err == nil {
		t.Fatal("a card alone cannot call orders")
	}
}
