package marshal

import (
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// ordersIn gives an order in the form of Tasks, presses Grow where that is asked, and returns what
// was asked and the branch in which the work began.
func (w *wood) ordersIn(order string) (asked []string, head string) {
	w.Helper()
	window := w.r.needsOfTerminal(nil).Work
	for e := range window.Build(w.Context(), terminal.Task{Do: order}, terminal.Choice{}) {
		if e.Kind != terminal.Question || e.Withdrawn {
			continue
		}
		asked = append(asked, e.Text)
		press := e.Choices[len(e.Choices)-1]
		for _, c := range e.Choices {
			if c.Label == "Grow this branch" {
				press = c
			}
		}
		if err := window.AnswerJob(e.Job, e.QuestionID, press.ID); err != nil {
			w.Fatal(err)
		}
	}
	all, err := w.r.work.SavedRuns()
	if err != nil {
		w.Fatal(err)
	}
	at := slices.IndexFunc(all, func(k work.Run) bool { return strings.TrimSpace(k.Task.Do) == strings.TrimSpace(order) })
	if at < 0 {
		return asked, ""
	}
	return asked, all[at].Task.Head
}

const receiptOrder = "Folder: receipt\nDoes: writes the lines of a purchase as text.\nWrite only inside that folder."

// An order that begins with its father and its folder goes there and nowhere else.
func TestAnOrderSaysItsFatherAndFolder(t *testing.T) {
	grows := func(t *testing.T, w *wood, order, address string) {
		t.Helper()
		asked, head := w.ordersIn(order)
		if len(asked) != 1 || !strings.HasPrefix(asked[0], "Grow the branch "+address+" for “") || head != address {
			t.Errorf("asked %q, begun in %q", asked, head)
		}
	}
	inNewTree := func(t *testing.T) *wood {
		w := plant(t, nil)
		w.playing(`    | {"name":"Shop","does":"Runs the shop.","language":"go","branches":[
    | {"name":"accounts","does":"Keeps the customers.","imports":[]},
    | {"name":"orders","does":"Takes orders.","imports":[]}]}`, `    | {"name":"Shop","does":"Connects the goods, basket and order.","language":"javascript","branches":[
    | {"name":"goods","does":"Lists the goods.","imports":[]},{"name":"basket","does":"Adds goods and gives the total.","imports":[]},
    | {"name":"orders","does":"Takes orders.","imports":[]}]}`,
			"when: start\n  call: marshal-work work_build\n    head: accounts\n    order: Keep customers by their name\n  say: A worker keeps the customers now.\n", "when: start\n  say: I begin.\n")
		w.say("Make a small shop")
		w.click(w.tree("the plan", waitsForClick), "start", nil)
		w.tree("the tree", func(s web.TreeState) bool { return s.CanGrow && s.Plan == nil })
		w.p.shows("the reply to the start", ended(2))
		return w
	}
	t.Run("under the folder of the root", func(t *testing.T) { grows(t, inNewTree(t), "Father: src\n"+receiptOrder, "receipt") })
	t.Run("in a new tree", func(t *testing.T) {
		w := inNewTree(t)
		grows(t, w, "Under src add a new folder currencies with a plain list of the currencies the shop takes (code and sign), as data only, no functions. The root should hand this list on, so that others can read it from src/main.js; it does not use it itself.", "currencies")
		grows(t, w, "Father: goods\n"+receiptOrder, "goods/receipt")
	})
	shop := func(t *testing.T) *wood {
		w := plant(t, map[string]string{
			"go.mod":          "module example.invalid/shop\n\ngo 1.22\n",
			"price/price.go":  "// Package price works out what a customer pays.\npackage price\n\n// Total is the price of n pieces.\nfunc Total(cents, n int) int { return cents * n }\n",
			"web/web.go":      "// Package web shows prices.\npackage web\n\nimport \"example.invalid/shop/price\"\n\n// Show prints a price.\nfunc Show() { println(price.Total(350, 2)) }\n",
			"main.go":         "// Command shop shows prices.\npackage main\n\nimport \"example.invalid/shop/web\"\n\nfunc main() { web.Show() }\n",
			"node.json":       `{"address":"","does":"Runs the shop.","children":["price","web"]}` + "\n",
			"price/node.json": `{"address":"price","does":"Works out what a customer pays.","children":[]}` + "\n",
			"web/node.json":   `{"address":"web","does":"Shows prices.","children":[]}` + "\n",
		})
		return w
	}
	t.Run("in a project with cards", func(t *testing.T) { grows(t, shop(t), "Father: web\n"+receiptOrder, "web/receipt") })
	t.Run("a branch that is there", func(t *testing.T) {
		if asked, head := shop(t).ordersIn("Father: `.`\nFolder: web/\nDoes: says welcome."); len(asked) != 0 || head != "web" {
			t.Errorf("asked %q, begun in %q", asked, head)
		}
	})
	t.Run("a father that is not there", func(t *testing.T) { // it goes on as without these lines
		if _, head := shop(t).ordersIn("Father: cellar\n" + receiptOrder); strings.HasPrefix(head, "cellar") {
			t.Errorf("begun in %q", head)
		}
	})
	t.Run("a path before a colon", func(t *testing.T) {
		grows(t, shop(t), "web/greeting: a function that says welcome.", "web/greeting")
	})
}
