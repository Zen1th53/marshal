package marshal

import (
	"context"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// What a user met who walked through the program with real engines, for the ninth time. Here the
// engines are played.

// couponShop is no tree yet. Its worker makes the coupon, and a study of it makes branches.
func couponShop(t *testing.T) *wood {
	t.Helper()
	w := plant(t, map[string]string{
		"go.mod":         "module example.invalid/shop\n\ngo 1.22\n",
		"price/price.go": "package price\n\nfunc Total(cents, n int) int { return cents * n }\n",
		"web/web.go":     "package web\n\nimport \"example.invalid/shop/price\"\n\nfunc Show() { println(price.Total(350, 2)) }\n",
		"main.go":        "package main\n\nimport \"example.invalid/shop/web\"\n\nfunc main() { web.Show() }\n",
		"store/store.go": "package store\n\nimport \"example.invalid/shop/web\"\n\nvar Show = web.Show\n",
	})
	w.playing(`"files":["main.js"]`, `"files":["main.go","go.mod","store/"]`, `"files":["screens/"]`, `"files":["web/"]`, `"files":["lists/"]`, `"files":["price/"]`,
		"when: customers\n", "when: coupon\n"+writes("price/coupon/coupon.go", "package coupon\n\n// Off takes a coupon off.\nfunc Off(cents int) int { return cents - 500 }\n")+"  say: The coupon is there.\n\nwhen: customers\n")
	return w
}

// An order was worked on before the project was kept as a tree. When it is given again after that,
// it is a new one: the user is asked about its branch, and the work begins there.
func TestTheSameOrderAgainInATree(t *testing.T) {
	const order = "Grow the branch price/coupon: a Go function that takes the cents of a coupon off."
	for name, declined := range map[string]bool{"after a decline": true, "while the first one waits": false} {
		t.Run(name, func(t *testing.T) {
			w := couponShop(t)
			if asked, head := w.ordersIn(order); len(asked) != 0 || head != "" {
				t.Fatalf("asked %q, begun in %q, and there is no tree yet", asked, head)
			}
			first := w.run("the first work", "coupon", finished)
			if declined {
				w.declines("page", first)
			}
			w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
			w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })

			window := w.r.needsOfTerminal(nil).Work
			asked := ""
			for e := range window.Build(t.Context(), terminal.Task{Do: order}, terminal.Choice{}) {
				if e.Kind == terminal.Question && !e.Withdrawn {
					asked = e.Text
					if err := window.AnswerJob(e.Job, e.QuestionID, "grow"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if asked == "" || !w.has("price/coupon/node.json") {
				t.Fatalf("asked %q, and the branch was not grown", asked)
			}
			all, err := w.r.work.SavedRuns()
			if err != nil || len(all) != 2 {
				t.Fatalf("%+v %v", all, err)
			}
			for _, k := range all {
				if want := map[bool]string{true: "", false: "price/coupon"}[k.ID == first.ID]; k.Task.Head != want {
					t.Errorf("%s was begun in %q and not in %q", k.ID, k.Task.Head, want)
				}
			}

			if !declined {
				return // the lead's order cannot be told from going on with the one that waits
			}
			// The lead gives it in the chat once more, with the branch there by now.
			at := all[slices.IndexFunc(all, func(k work.Run) bool { return k.ID == first.ID })]
			ctx := context.WithValue(t.Context(), askerKey{}, asker(func(_ context.Context, text, _ string, _ []work.Choice) (string, bool) {
				t.Errorf("asked: %s", text)
				return "no", true
			}))
			if task, err := w.r.resolve(ctx, at.Task); err != nil || task.Head != "price/coupon" {
				t.Errorf("the lead's order goes to %q: %v", task.Head, err)
			}
		})
	}
}

// The user goes on with work that was accepted before the project was kept as a tree. What it made is
// a branch of the tree now, so it goes on there and nobody is asked. So does the same order when the
// lead gives it in the chat.
func TestAcceptedWorkFromBeforeTheTreeGoesOnInItsBranch(t *testing.T) {
	const order = "Grow the branch price/coupon: a Go function that takes the cents of a coupon off."
	w := couponShop(t)
	w.ordersIn(order)
	first := w.run("the first work", "coupon", finished)
	w.p.do("work", "accept", map[string]any{"id": first.ID, "decision": first.Decision})
	w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
	w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })

	w.p.do("work", "goon", map[string]any{"id": first.ID, "text": "Take ten more."})
	soonTrue(t, "the end of the work that goes on", func() bool {
		for _, j := range w.r.work.Jobs() {
			if j.Question != nil {
				t.Fatalf("asked: %s", j.Question.Text)
			}
		}
		all, _ := w.r.work.SavedRuns()
		return len(all) == 2 && len(w.r.work.Jobs()) == 0
	})
	all, _ := w.r.work.SavedRuns()
	for _, k := range all {
		if k.ID != first.ID && (k.Task.Head != "price/coupon" || k.State != work.RunFinished) {
			t.Errorf("%s in %q is %v: %s", k.ID, k.Task.Head, k.State, k.Why)
		}
	}

	at := all[slices.IndexFunc(all, func(k work.Run) bool { return k.ID == first.ID })]
	ctx := context.WithValue(t.Context(), askerKey{}, asker(func(_ context.Context, text, _ string, _ []work.Choice) (string, bool) {
		t.Errorf("asked: %s", text)
		return "no", true
	}))
	if head, err := w.r.resolve(ctx, at.Task); err != nil || head.Head != "price/coupon" {
		t.Errorf("the lead gives it anew: in %q, %v", head.Head, err)
	}
}
