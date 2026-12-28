//go:build unix

package work

import (
	"maps"
	"strings"
	"testing"
)

// The shop of the walk after two labels were grown: a real engine tested the Python files too, and
// brought the sentence of the card up to date.
var saleBadge = attempt{
	folder: "site/sale-badge", order: `Grow the branch site/sale-badge: a TypeScript function that puts "sale" before a name when the price is below 100 cents.`,
	project: with(oldShop, map[string]string{
		"site/node.json":            "{\n  \"address\": \"site\",\n  \"does\": \"Formats product labels with a price and a note when few pieces are left.\",\n  \"children\": [\"stock-note\"]\n}\n",
		"site/stock-note/node.json": `{"address":"site/stock-note","does":"Adds few left.","children":[]}`,
		"site/stock-note/index.ts":  "export function stockNote(name: string, left: number): string {\n  return left < 3 ? name + \" few left\" : name;\n}\n",
		"site/label.ts":             "import { cents } from \"./money\";\nimport { stockNote } from \"./stock-note\";\n\nexport function label(name: string, n: number, left: number): string {\n  return stockNote(name, left) + \": \" + cents(n);\n}\n",
		"tools/__init__.py":         "",
		"tools/names.py":            "def tidy(name):\n    return name.strip()\n",
	}),
	worker: map[string]string{
		"site/sale-badge/node.json": `{"address":"site/sale-badge","does":"Puts sale before a name.","children":[]}`,
		"site/sale-badge/index.ts":  "export function saleBadge(name: string, n: number): string {\n  return n < 100 ? \"sale \" + name : name;\n}\n",
	},
	join: []string{`site/label.ts import { saleBadge } from "./sale-badge" and have label call saleBadge(name, n) so the name passes through it before the price is added.`, "site/node.json list sale-badge as a child"},
	turns: []map[string]string{{
		"site/label.ts":  "import { cents } from \"./money\";\nimport { saleBadge } from \"./sale-badge\";\nimport { stockNote } from \"./stock-note\";\n\nexport function label(name: string, n: number, left: number): string {\n  return stockNote(saleBadge(name, n), left) + \": \" + cents(n);\n}\n",
		"site/node.json": "{\n  \"address\": \"site\",\n  \"does\": \"Formats product labels with a sale badge, a price and a note when few pieces are left.\",\n  \"children\": [\"stock-note\", \"sale-badge\"]\n}\n",
		"tools/__pycache__/__init__.cpython-313.pyc": "compiled",
		"tools/__pycache__/names.cpython-313.pyc":    "compiled",
	}},
}

// The connection was right, and it was refused because of what running the Python files had left.
func TestWhatAToolLeavesBehindIsNoChange(t *testing.T) {
	r := saleBadge.acceptedAfterConnectBut(t, "tools/__pycache__/__init__.cpython-313.pyc", "tools/__pycache__/names.cpython-313.pyc")
	for file := range r.files[r.refs["main"]] {
		if strings.Contains(file, "__pycache__") {
			t.Error("merged:", file)
		}
	}
	h, _, _, _ := saleBadge.connect(t)
	if runs, err := h.SavedRuns(); err != nil || !strings.Contains(runs[0].Why, "tools/__pycache__") {
		t.Errorf("the card does not say what was left out: %q %v", runs[0].Why, err)
	}
	t.Run("also where the project keeps one", func(t *testing.T) {
		c := saleBadge
		c.project = with(c.project, map[string]string{"tools/__pycache__/names.cpython-313.pyc": "older"})
		r := c.acceptedAfterConnectBut(t, "tools/__pycache__/__init__.cpython-313.pyc")
		if got := r.files[r.refs["main"]]["tools/__pycache__/names.cpython-313.pyc"]; got != "older" {
			t.Errorf("changed to %q", got)
		}
	})
	for _, file := range []string{"tools/build/names.py", "tools/cache.py", "tools/names.pyi", "vendor/names.go"} {
		if _, _, _, last := saleBadge.after(with(saleBadge.turns[0], map[string]string{file: "x"})).connect(t); last.Kind != Failed || !strings.Contains(last.Text, file) {
			t.Errorf("%s: %q", file, last.Text)
		}
	}
}

const giftWrapAsked = `price/price.go import "example.invalid/shop/price/gift-wrap" and change Total to func Total(p store.Product, n int, wrapped int) int, keeping the existing bulk and tax calculation on the product total and returning total + gift_wrap.Fee(wrapped)`

// The order says that the card of the father may be brought up to date, and the check refused it.
func TestTheCardOfTheFatherMayBeBroughtUpToDate(t *testing.T) {
	const old = `{"address":"price","does":"Works out what a customer pays.","children":["gift_wrap"]}`
	c := attempt{folder: "price/gift_wrap", order: "Grow the branch price/gift_wrap.", project: with(oldShop, map[string]string{"price/node.json": old}), worker: feeOfWrapping,
		join: []string{lastAsked}, turns: []map[string]string{{
			"price/price.go":  strings.NewReplacer("import \"", "import (\n\t\"example.invalid/shop/price/gift_wrap\"\n\t\"", "store\"\n", "store\"\n)\n", "n int) int { return ", "n int, wrapped ...int) int { return gift_wrap.Fee(len(wrapped)) + ").Replace(oldShop["price/price.go"]),
			"price/node.json": strings.Replace(old, "pays.", "pays, with the fee for gift wrapping.", 1)}}}
	_, _, sent, last := c.connect(t)
	if last.Kind != Finished {
		t.Fatal("not connected: ", last.Text)
	}
	if !strings.Contains(sent[0], "bring the line does up to date") {
		t.Error("the order does not say what may be changed in the card")
	}
	c.acceptedAfterConnect(t)
	for name, card := range map[string]string{
		"another address": strings.Replace(old, `"price"`, `"cost"`, 1),
		"a name lost":     strings.Replace(old, `"gift_wrap"`, "", 1),
		"another name":    strings.Replace(old, `"gift_wrap"`, `"gift_wrap","stamp"`, 1),
		"a new field":     strings.Replace(old, `"does"`, `"imports":["x"],"does"`, 1),
	} {
		if _, _, _, last := c.after(with(c.turns[0], map[string]string{"price/node.json": card})).connect(t); last.Kind != Failed || !strings.Contains(last.Text, "price/node.json") {
			t.Errorf("%s: %s %q", name, last.Kind, last.Text)
		}
	}
}

// acceptedAfterConnectBut is acceptedAfterConnect where these files are not to be merged.
func (c attempt) acceptedAfterConnectBut(t *testing.T, files ...string) *history {
	t.Helper()
	h, r, _, last := c.connect(t)
	if last.Kind != Finished {
		t.Fatal("not connected: ", last.Text)
	}
	later := connected(h.needs) // as after a restart
	t.Cleanup(later.Close)
	later.workers.Git, later.runTests = h.workers.Git, h.runTests
	runs, err := later.SavedRuns()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := later.Decide(t.Context(), "run", runs[0].Decision, true, "", nil); err != nil {
		t.Fatal("not accepted: ", err)
	}
	main, turn := r.files[r.refs["main"]], maps.Clone(c.turns[0])
	for _, file := range files {
		if _, there := main[file]; there {
			t.Error("merged:", file)
		}
		delete(turn, file)
	}
	for file := range turn {
		if _, there := main[file]; !there {
			t.Error("not merged:", file)
		}
	}
	return r
}
