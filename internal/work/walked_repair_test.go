//go:build unix

package work

import (
	"context"
	"strings"
	"testing"
	"time"
)

const (
	discountOrder = "price/discount: a Go function that takes a percent off a sum. Total in price/price.go must take the percent as a new argument and use it."

	// price.go as the accepted cart left it, as the worker of the discount wrote it, with both, and
	// as the worker that solved the conflict made it.
	cartPrice     = "// Package price works out what a customer pays.\npackage price\n\nimport (\n\t\"example.invalid/shop/price/cart\"\n\t\"example.invalid/shop/store\"\n)\n\n// Tax is in percent.\nconst Tax = 12\n\n// Total is the price of n pieces with tax, in cents.\nfunc Total(p store.Product, n int) int {\n\tvar cart cart.Cart\n\tcart.Add(p.Cents, n)\n\treturn cart.Sum() * (100 + Tax) / 100\n}\n"
	discountPrice = "// Package price works out what a customer pays.\npackage price\n\nimport (\n\t\"example.invalid/shop/price/discount\"\n\t\"example.invalid/shop/store\"\n)\n\n// Tax is in percent.\nconst Tax = 12\n\n// Total returns the taxed price of n pieces in cents, less percent off.\nfunc Total(p store.Product, n, percent int) int {\n\ttaxed := p.Cents * n * (100 + Tax) / 100\n\treturn discount.Apply(taxed, percent)\n}\n"
	bothPrice     = "// Package price works out what a customer pays.\npackage price\n\nimport (\n\t\"example.invalid/shop/price/cart\"\n\t\"example.invalid/shop/price/discount\"\n\t\"example.invalid/shop/store\"\n)\n\n// Tax is in percent.\nconst Tax = 12\n\n// Total returns the taxed price of n pieces in cents, less percent off.\nfunc Total(p store.Product, n, percent int) int {\n\tvar cart cart.Cart\n\tcart.Add(p.Cents, n)\n\ttaxed := cart.Sum() * (100 + Tax) / 100\n\treturn discount.Apply(taxed, percent)\n}\n"
	besidePrice   = "// Package price works out what a customer pays.\npackage price\n\nimport (\n\t\"example.invalid/shop/price/cart\"\n\t\"example.invalid/shop/price/discount\"\n\t\"example.invalid/shop/store\"\n)\n\n// Tax is in percent.\nconst Tax = 12\n\n// Total is the price of n pieces with tax, in cents.\nfunc Total(p store.Product, n int) int {\n\tvar cart cart.Cart\n\tcart.Add(p.Cents, n)\n\treturn cart.Sum() * (100 + Tax) / 100\n}\n\n// DiscountedTotal applies percent off the taxed total in cents.\nfunc DiscountedTotal(p store.Product, n, percent int) int {\n\treturn discount.Apply(Total(p, n), percent)\n}\n"
)

// solved is the walk: the discount was finished and connected, the cart was accepted before it, both
// had changed Total, and a worker was asked to solve that. writes is what it leaves of price.go
// after it read its message. mine is what the user committed themselves meanwhile.
func solved(t *testing.T, mine map[string]string, says string, writes func(message string) string) (told string, _ Run) {
	t.Helper()
	discount := map[string]string{"price/price.go": discountPrice,
		"price/discount/discount.go": "package discount\n\n// Apply takes percent off a sum.\nfunc Apply(sum, percent int) int { return sum * (100 - percent) / 100 }\n",
		"price/discount/node.json":   `{"address":"price/discount","does":"Takes a percent off a sum.","children":[]}`}
	n := shop(t)
	r := newHistory(n.Folder, oldShop, discount)
	r.files["joined"], r.parent["joined"] = with(r.files["worker"], map[string]string{
		"price/node.json":     `{"address":"price","does":"Works out what a customer pays.","children":["discount"]}`,
		"price/price_test.go": strings.Replace(oldShop["price/price_test.go"], ", 2)", ", 2, 0)", 1),
		"web/web.go":          strings.Replace(oldShop["web/web.go"], ", 1)", ", 1, 0)", 1)}), "worker"
	r.files["cart"], r.parent["cart"] = with(oldShop, map[string]string{"price/price.go": cartPrice,
		"price/cart/cart.go": "package cart\n\n// Cart holds what is bought.\ntype Cart struct{ sum int }\n\n// Add puts n pieces in.\nfunc (c *Cart) Add(cents, n int) { c.sum += cents * n }\n\n// Sum is the price without tax.\nfunc (c Cart) Sum() int { return c.sum }\n"}), "base"
	r.refs["main"] = "cart"
	r.log = "cart\t10\tbase cart-tip\tMerge marshal/cart: Grow the branch price/cart\x00"
	if mine != nil {
		r.files["mine"], r.parent["mine"], r.refs["main"] = with(r.files["cart"], mine), "cart", "mine"
		r.log = "mine\t20\tcart\tMy own change\x00" + r.log
	}
	n.CheckTree = func(context.Context, TreeChange) (string, error) { return "", nil }
	place := TreeHead{Head: "price/discount", Folder: "price/discount", Revision: 1, Digest: "digest", Reference: "place"}
	n.Resolve = func(context.Context, Task) (TreeHead, error) { return place, nil }
	n.OpenWorker = func(_ context.Context, o Opening, _ TreeHead) (Session, error) { return o.Folder, nil }
	n.Engine.Close = func(Session) {}
	n.Engine.Send = func(_ context.Context, s Session, m Message) <-chan Event {
		told = m.Text
		write(t, s.(string), "price/price.go", writes(m.Text))
		ch := make(chan Event, 2)
		ch <- Event{Kind: TextPiece, Text: says}
		ch <- Event{Kind: Finished}
		close(ch)
		return ch
	}
	h := connected(n)
	t.Cleanup(h.Close)
	h.workers.Git = r.brings(t)
	yes := true
	for _, k := range []kept{
		{Run: Run{ID: "bought", Task: Task{Title: "Grow the branch price/cart"}, Branch: "marshal/cart", Commit: "cart-tip", Base: "base", Into: "main", State: RunAccepted, Started: time.Now().Add(-time.Hour)}, Top: n.Folder},
		{Run: Run{ID: "run", Task: Task{Do: discountOrder}, Branch: "topic", Commit: "worker", Base: "base", Into: "main", State: RunFinished, Started: time.Now().Add(-time.Minute),
			Conflict: []string{"price/price.go"}, Join: []string{"price/node.json name discount as a child", "web/web.go pass the percent to price.Total"}, Connected: &Connected{Built: CheckPassed}},
			Top: n.Folder, Owner: "run", Scope: place, Choice: EngineChoice{Engine: "played"}, Joined: "joined", JoinJob: "job", JoinBase: "base", ConnectBranch: &yes},
	} {
		if err := h.save(k); err != nil {
			t.Fatal(err)
		}
	}
	var last Event
	for last = range h.Rework(t.Context(), ReworkOrder{Run: "run", Solve: true}) {
	}
	runs, err := h.SavedRuns()
	if err != nil || last.Kind != Finished {
		t.Fatal(last, err)
	}
	for _, run := range runs {
		if run.ID == last.Job {
			return told, run
		}
	}
	t.Fatal("the repair is not in the list")
	return
}

// leavesOut is a worker that does as it is told: it leaves out what may be left out.
func leavesOut(message string) string {
	if strings.Contains(message, "leave that part of the task out") {
		return besidePrice
	}
	return bothPrice
}

// The order was: Total takes the percent as a new argument. A worker that solved the conflict with
// the accepted cart put the old Total back and wrote a second function that nothing calls.
func TestARepairOfAConflictKeepsTheOrder(t *testing.T) {
	told, run := solved(t, nil, "Both are in Total now.\nJoin: none needed", leavesOut)
	if strings.Contains(told, "the user's own word") {
		t.Error("accepted work is called the user's own word, which the task has to give way to:\n", told)
	}
	for _, want := range []string{discountOrder, "price/price.go", "does what both ask for", "web/web.go"} {
		if !strings.Contains(told, want) {
			t.Errorf("not told %q:\n%s", want, told)
		}
	}
	if strings.Contains(run.Why, "gave way") {
		t.Errorf("a repair that kept both is said to have dropped something: %q", run.Why)
	}
	if run.Connection == nil {
		t.Error("the calls that the earlier version had cannot be connected again")
	}
}

// What a worker drops all the same is on the card before Accept.
func TestTheCardSaysWhatARepairDropped(t *testing.T) {
	_, run := solved(t, nil, "The conflict is solved.\nLeft out: Total does not take the percent.", func(string) string { return besidePrice })
	for _, want := range []string{
		"price/price.go", "“func Total(p store.Product, n, percent int) int {”", "“func Total(p store.Product, n int) int {”", // what stands instead
		"Total does not take the percent",   // what the worker says itself
		"web/web.go", "price/price_test.go", // what the connection of the earlier version had changed
	} {
		if !strings.Contains(run.Why, want) {
			t.Errorf("the card does not say %q: %q", want, run.Why)
		}
	}
	_, run = solved(t, nil, "Solved.", func(string) string { return cartPrice })
	if !strings.Contains(run.Why, "nothing of this order is left in price/price.go") {
		t.Errorf("a whole file is dropped unsaid: %q", run.Why)
	}
}

// What the user's branch has by itself was not dropped by the one that took its version.
func TestWhatIsThereAlreadyIsNotSaidToBeDropped(t *testing.T) {
	_, run := solved(t, map[string]string{"price/price.go": bothPrice + "\n// List is the price of several goods.\nfunc List() int { return 0 }\n"}, "It is there already.", func(string) string {
		return bothPrice + "\n// List is the price of several goods.\nfunc List() int { return 0 }\n"
	})
	if strings.Contains(run.Why, "nothing of this order") {
		t.Error(run.Why)
	}
}

// A line that the user wrote is still not to be given up for the task.
func TestARepairKeepsWhatTheUserWrote(t *testing.T) {
	const tax = "const Tax = 20 // since January"
	told, _ := solved(t, map[string]string{"price/price.go": strings.Replace(cartPrice, "const Tax = 12", tax, 1)}, "Solved.", func(string) string { return bothPrice })
	_, own, found := strings.Cut(told, "the user's own word")
	if !found || !strings.Contains(own, tax) || strings.Contains(own, "cart.Add(p.Cents, n)") {
		t.Errorf("the line of the user is not told apart from the accepted work:\n%s", told)
	}
}
