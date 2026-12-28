//go:build unix

package work

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The second branch of a file that has the first one already: its request was written before the
// first was accepted, and the card names it since it was grown.
var secondBadge = attempt{
	folder: "site/badge_site_typescript",
	order:  `A badge in site: a TypeScript function that puts "sale" before a name when the price is below 100 cents.`,
	project: map[string]string{
		"node.json":                      `{"address":"","does":"Serves the shop.","children":["site"]}`,
		"site/node.json":                 "{\n  \"address\": \"site\",\n  \"does\": \"Labels for the goods.\",\n  \"children\": [\"stock_note_site\", \"badge_site_typescript\"]\n}\n",
		"site/money.ts":                  badgeScript.project["site/money.ts"],
		"site/stock_note_site/index.ts":  "export function stockNote(name: string, pieces: number): string {\n  return pieces < 3 ? name + \" few left\" : name;\n}\n",
		"site/stock_note_site/node.json": `{"address":"site/stock_note_site","does":"Adds few left.","children":[]}`,
		"site/label.ts":                  "import { cents } from \"./money\";\nimport { stockNote } from \"./stock_note_site\";\n\nexport function label(name: string, n: number, pieces: number): string {\n  return stockNote(name, pieces) + \": \" + cents(n);\n}\n"},
	worker: map[string]string{
		"site/badge_site_typescript/index.ts":  "export function badge(name: string, priceCents: number): string {\n  return priceCents < 100 ? \"sale \" + name : name;\n}\n",
		"site/badge_site_typescript/node.json": `{"address":"site/badge_site_typescript","does":"Puts sale before a name.","children":[],"imports":[]}`},
	join: []string{`site/label.ts import { badge } from "./badge_site_typescript"; and label returns badge(name, n) + ": " + cents(n) instead of name + ": " + cents(n)`, "site/node.json list badge_site_typescript as a child"},
}

const (
	bothLabels    = "import { badge } from \"./badge_site_typescript\";\nimport { cents } from \"./money\";\nimport { stockNote } from \"./stock_note_site\";\n\nexport function label(name: string, n: number, pieces: number): string {\n  return badge(stockNote(name, pieces), n) + \": \" + cents(n);\n}\n"
	noteGone      = "import { badge } from \"./badge_site_typescript\";\nimport { cents } from \"./money\";\n\nexport function label(name: string, n: number, pieces: number): string {\n  return badge(name, n) + \": \" + cents(n);\n}\n"
	noteUnused    = "import { badge } from \"./badge_site_typescript\";\nimport { cents } from \"./money\";\nimport { stockNote } from \"./stock_note_site\";\n\nexport function label(name: string, n: number, pieces: number): string {\n  return badge(name, n) + \": \" + cents(n);\n}\n"
	pageOfTheShop = "import { goods } from './goods/index.js'\nimport { createBasket } from './basket/index.js'\nimport { placeOrder } from './order/index.js'\n\nconst basket = createBasket()\nfor (const product of goods) show(product)\nform.onsubmit = event => {\n  const order = placeOrder(pickup.value, basket.items())\n  message.textContent = order.id\n}\n"
)

func (c attempt) after(turns ...map[string]string) attempt { c.turns = turns; return c }

func TestACardThatAlreadyNamesTheBranchIsNotLeftOut(t *testing.T) {
	t.Run("a second branch", func(t *testing.T) {
		r := secondBadge.after(map[string]string{"site/label.ts": bothLabels}).acceptedAfterConnect(t)
		if got := r.files[r.refs["main"]]["site/label.ts"]; got != bothLabels {
			t.Error(got)
		}
	})
	t.Run("one branch", func(t *testing.T) {
		attempt{folder: "screens_counter", order: "screens: counter",
			project: map[string]string{"main.js": "import './screens/shop.js'\n", "node.json": `{"address":"","does":"Runs.","children":["screens","screens_counter"]}`, "screens/node.json": `{"address":"screens","children":[]}`},
			worker:  map[string]string{"screens_counter/index.js": "export function counter() { return 0 }\n", "screens_counter/node.json": `{"address":"screens_counter","children":[]}`},
			join:    []string{"main.js imports counter from ./screens_counter/index.js and calls it", "node.json lists screens_counter as a child"},
			turns:   []map[string]string{{"main.js": "import './screens/shop.js'\nimport { counter } from './screens_counter/index.js'\ncounter()\n"}},
		}.acceptedAfterConnect(t)
	})
}

func TestTheFirstBranchStaysInTheSharedFile(t *testing.T) {
	for name, dropped := range map[string]string{"with its import": noteGone, "but not its import": noteUnused} {
		t.Run(name+" taken out once", func(t *testing.T) {
			c := secondBadge.after(map[string]string{"site/label.ts": dropped}, map[string]string{"site/label.ts": bothLabels})
			r := c.acceptedAfterConnect(t)
			if got := r.files[r.refs["main"]]["site/label.ts"]; got != bothLabels {
				t.Error(got)
			}
		})
		t.Run(name+" taken out twice", func(t *testing.T) {
			h, _, sent, last := secondBadge.after(map[string]string{"site/label.ts": dropped}).connect(t)
			runs, err := h.SavedRuns()
			if err != nil || last.Kind != Failed || !strings.Contains(last.Text, "stock_note_site") || len(sent) != 2 || !strings.Contains(sent[1], "stock_note_site") || runs[0].Connection == nil {
				t.Fatalf("%d turns, %+v", len(sent), last)
			}
		})
	}
	_, _, sent, _ := secondBadge.after(map[string]string{"site/label.ts": bothLabels}).connect(t)
	if !strings.Contains(sent[0], "older version") || !strings.Contains(sent[0], "as it is now") {
		t.Error("the engine is not told that the file has moved on")
	}
}

// The lead wrote the page itself, and with it every call that its workers ask for.
func written(branch, code, request string) attempt {
	project := map[string]string{"src/node.json": `{"address":"","does":"Connects the goods list, basket and order.","children":["goods","basket","order"]}`, "src/main.js": pageOfTheShop}
	for _, name := range []string{"goods", "basket", "order"} {
		project["src/"+name+"/node.json"], project["src/"+name+"/index.js"] = `{"address":"`+name+`","children":[]}`, "export {}\n"
	}
	return attempt{folder: "src/" + branch, order: "Small JavaScript shop.", project: project, worker: map[string]string{"src/" + branch + "/index.js": code}, join: []string{request}}
}

func TestWhatIsConnectedAlreadyIsAccepted(t *testing.T) {
	const (
		goodsAsked  = "src/main.js Import goods from ./goods/index.js and render the catalog."
		basketAsked = "src/main.js Import createBasket from ./basket/index.js, create one basket instance, and connect it to the shop controls and rendering."
		orderAsked  = "src/main.js Import placeOrder from ./order/index.js, call it with the pickup name and basket items, and render the confirmation or validation error."
	)
	t.Run("order, nothing changed", func(t *testing.T) {
		written("order", "export function placeOrder(name, items) { return { id: 1 } }\n", orderAsked).acceptedAfterConnect(t)
	})
	t.Run("basket, nothing changed", func(t *testing.T) {
		written("basket", "export function createBasket() { return {} }\n", basketAsked).acceptedAfterConnect(t)
	})
	t.Run("goods, something else changed", func(t *testing.T) {
		written("goods", "export const goods = []\n", goodsAsked).after(map[string]string{"src/main.js": strings.NewReplacer(
			"import { createBasket }", "import * as basketModule", "const basket = createBasket()", "const basket = basketModule.createBasket?.()").Replace(pageOfTheShop)}).acceptedAfterConnect(t)
	})
	t.Run("only a card was asked for", func(t *testing.T) { // the root called price long before its card named it
		c := attempt{folder: "price", order: "In price/price.go change the tax to 15 percent.",
			project: map[string]string{"node.json": `{"address":"","does":"Serves the shop.","children":["web"]}`, "web/node.json": `{"address":"web","children":[]}`,
				"main.go": "package main\n\nimport \"example.invalid/shop/price\"\n\nfunc main() { println(price.Tax) }\n", "price/node.json": `{"address":"price","children":[]}`},
			worker: map[string]string{"price/price.go": "package price\n\nconst Tax = 15\n"}, join: []string{"node.json Add price to children."},
			turns: []map[string]string{{"node.json": `{"address":"","does":"Serves the shop.","children":["web","price"]}`}}}
		c.acceptedAfterConnect(t)
		if _, _, sent, _ := c.connect(t); strings.Contains(sent[0], "No file is named that uses the branch") {
			t.Error("asked for a call that is there")
		}
	})
}

func TestWhatIsNotConnectedIsStillRefused(t *testing.T) {
	const suggestions = "src/main.js Pass goods to basket.suggestions(goods) and display the returned names as suggestions in #lines."
	basket := written("basket", "export function createBasket() { return { suggestions() {} } }\n", suggestions)
	unused := func(main string) attempt {
		c := written("order", "export function placeOrder() {}\n", "src/main.js Import placeOrder from ./order/index.js and call it.")
		c.project = maps.Clone(c.project)
		c.project["src/main.js"] = main
		return c
	}
	for name, c := range map[string]attempt{
		"another function of the branch is in use": basket,
		"and an edit does not use it":              basket.after(map[string]string{"src/main.js": strings.Replace(pageOfTheShop, "order.id", "'Thanks'", 1)}),
		"only an import":                           unused("import { placeOrder } from './order/index.js'\n"),
		"only a comment":                           unused("// placeOrder() of ./order/index.js comes here\n"),
		"only text":                                unused("show('placeOrder()')\n"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, _, last := c.connect(t); last.Kind != Failed {
				t.Fatal("connected: ", last)
			}
		})
	}
}

// The page showed that Marshal builds the connection anew, and then the same question again.
func TestAConnectionThatWasNotMadeKeepsItsReason(t *testing.T) {
	reason := func(h *Head) string {
		runs, err := h.SavedRuns()
		if err != nil || runs[0].Connection == nil {
			t.Fatal("not offered again", runs, err)
		}
		return runs[0].Why
	}
	t.Run("after the click", func(t *testing.T) {
		h, _, _, last := secondBadge.after(map[string]string{"site/label.ts": noteGone}).connect(t)
		if why := reason(h); !strings.Contains(why, last.Text) || last.Text == "" {
			t.Errorf("%q does not say %q", why, last.Text)
		}
		runs, _ := h.SavedRuns()
		if err := h.AnswerJoin("run", runs[0].Decision, false); err != nil {
			t.Fatal(err)
		}
		if runs, _ = h.SavedRuns(); runs[0].Why != "" || runs[0].Connected != nil {
			t.Error("kept separate, and still says: ", runs[0].Why)
		}
	})
	t.Run("built anew after Accept", func(t *testing.T) {
		c := secondBadge
		both := maps.Clone(c.project)
		c.project = maps.Clone(c.project)
		c.project["site/label.ts"] = badgeScript.project["site/label.ts"]
		c.turns = []map[string]string{{"site/label.ts": strings.Replace(strings.Replace(badgeScript.project["site/label.ts"], "name + \"", "badge(name, n) + \"", 1), "import", "import { badge } from \"./badge_site_typescript\";\nimport", 1)}, {"site/label.ts": noteGone}}
		h, r, _, last := c.connect(t)
		if last.Kind != Finished {
			t.Fatal(last)
		}
		r.files["stock"], r.refs["main"] = both, "stock" // the first branch is accepted meanwhile
		runs, _ := h.SavedRuns()
		if _, _, err := h.Decide(t.Context(), "run", runs[0].Decision, true, "", nil); err == nil || !strings.Contains(err.Error(), "no longer fits") {
			t.Fatal(err)
		}
		h.wait.Wait()
		if why := reason(h); !strings.Contains(why, "stock_note_site") {
			t.Errorf("no reason: %q", why)
		}
	})
}

// compiles stands for the compiler: it reads a Go module, tests included, and prints what is wrong.
func compiles(_ context.Context, folder, _ string, out io.Writer) int {
	files := map[string][]*ast.File{}
	set := token.NewFileSet()
	_ = filepath.WalkDir(folder, func(at string, d fs.DirEntry, err error) error {
		if err == nil && path.Ext(at) == ".go" {
			name, _ := filepath.Rel(folder, at)
			data, _ := os.ReadFile(at)
			if f, err := parser.ParseFile(set, filepath.ToSlash(name), data, 0); err == nil {
				files[path.Dir(filepath.ToSlash(name))] = append(files[path.Dir(filepath.ToSlash(name))], f)
			}
		}
		return err
	})
	code, read := 0, map[string]*types.Package{}
	var load modules
	load = func(name string) (*types.Package, error) {
		at := strings.TrimPrefix(name, "example.invalid/shop/")
		if read[at] == nil {
			c := types.Config{Importer: load, Error: func(err error) {
				code = 1
				_, _ = io.WriteString(out, "vet: "+err.Error()+"\n")
			}}
			read[at], _ = c.Check(name, set, files[at], nil)
		}
		return read[at], nil
	}
	for _, at := range slices.Sorted(maps.Keys(files)) {
		_, _ = load("example.invalid/shop/" + at)
	}
	return code
}

type modules func(string) (*types.Package, error)

func (m modules) Import(name string) (*types.Package, error) { return m(name) }

// The branch adds a fee, and the one who connects it gives Total one more argument.
var giftWrap = attempt{
	folder: "price/gift_wrap_fee",
	order:  "Grow a branch in price for a gift wrap fee of 200 cents for each wrapped piece.",
	project: map[string]string{"go.mod": "module example.invalid/shop\n\ngo 1.24\n", "node.json": `{"address":"","does":"Runs a small shop.","children":["price","store","web"]}`,
		"price/node.json": `{"address":"price","does":"Prices with tax.","children":["gift_wrap_fee"]}`, "web/node.json": `{"address":"web","children":[]}`, "store/node.json": `{"address":"store","children":[]}`,
		"store/store.go":      "package store\n\ntype Product struct {\n\tName  string\n\tCents int\n}\n",
		"price/price.go":      "package price\n\nimport \"example.invalid/shop/store\"\n\nconst Tax = 12\n\n// Total is the price of n pieces with tax, in cents.\nfunc Total(p store.Product, n int) int {\n\treturn p.Cents * n * (100 + Tax) / 100\n}\n",
		"price/price_test.go": "package price\n\nimport \"example.invalid/shop/store\"\n\nvar tea = Total(store.Product{Name: \"tea\", Cents: 100}, 2)\n",
		"web/web.go":          "package web\n\nimport (\n\t\"example.invalid/shop/price\"\n\t\"example.invalid/shop/store\"\n)\n\nfunc Cost(p store.Product) int { return price.Total(p, 1) }\n"},
	worker: map[string]string{"price/gift_wrap_fee/node.json": `{"address":"price/gift_wrap_fee","does":"Gives the fee for wrapped pieces.","children":[]}`,
		"price/gift_wrap_fee/gift_wrap_fee.go": "package gift_wrap_fee\n\nfunc Fee(wrapped int) int { return 200 * wrapped }\n"},
	join: []string{"price/price.go import gift_wrap_fee and add gift_wrap_fee.Fee(wrapped) to the total after tax", "price/node.json list gift_wrap_fee as a child"},
	says: "`price/gift_wrap_fee` is now connected to `price`, but the `Total` signature change breaks the build.\n\n- `go build ./...` fails in `web/web.go`, which passes two arguments.",
}

const (
	thirdArgument = "package price\n\nimport (\n\t\"example.invalid/shop/price/gift_wrap_fee\"\n\t\"example.invalid/shop/store\"\n)\n\nconst Tax = 12\n\n// Total is the price of n pieces with tax, in cents, plus the gift wrap fee.\nfunc Total(p store.Product, n, wrapped int) int {\n\treturn p.Cents*n*(100+Tax)/100 + gift_wrap_fee.Fee(wrapped)\n}\n"
	besideTotal   = "package price\n\nimport (\n\t\"example.invalid/shop/price/gift_wrap_fee\"\n\t\"example.invalid/shop/store\"\n)\n\nconst Tax = 12\n\n// Total is the price of n pieces with tax, in cents.\nfunc Total(p store.Product, n int) int {\n\treturn p.Cents * n * (100 + Tax) / 100\n}\n\n// Wrapped is Total with the gift wrap fee.\nfunc Wrapped(p store.Product, n, wrapped int) int {\n\treturn Total(p, n) + gift_wrap_fee.Fee(wrapped)\n}\n"
)

func TestAConnectionThatBreaksItsCallersIsShownBeforeAccept(t *testing.T) {
	shown := func(t *testing.T, c attempt) (*Head, Run, []string) {
		t.Helper()
		h, _, sent, last := c.connect(t)
		runs, err := h.SavedRuns()
		if err != nil || last.Kind != Finished || runs[0].Connected == nil {
			t.Fatal(last, runs, err)
		}
		return h, runs[0], sent
	}
	t.Run("and stays broken", func(t *testing.T) {
		h, run, sent := shown(t, giftWrap.after(map[string]string{"price/price.go": thirdArgument}))
		if len(sent) != 2 || !strings.Contains(sent[1], "web/web.go") || !strings.Contains(sent[1], "price/price_test.go") {
			t.Error("not sent back once with what broke", len(sent))
		}
		if c := run.Connected; c.Built != CheckFailed || !strings.Contains(c.Output, "web/web.go") || !strings.Contains(c.Said, "go build ./... fails in web/web.go") {
			t.Errorf("%+v", c)
		}
		if !strings.Contains(run.Why, "does not build with this connection: price/price_test.go:5") || len(run.Breaks) != 0 {
			t.Error(run.Why, run.Breaks)
		}
		if _, _, err := h.Decide(t.Context(), run.ID, run.Decision, true, "", nil); err != nil {
			t.Error("the user may still accept it: ", err)
		}
	})
	t.Run("and is repaired", func(t *testing.T) {
		_, run, sent := shown(t, giftWrap.after(map[string]string{"price/price.go": thirdArgument}, map[string]string{"price/price.go": besideTotal}))
		if len(sent) != 2 || run.Connected.Built != CheckPassed || run.Why != "The project still builds with this connection." {
			t.Errorf("%d %+v %s", len(sent), run.Connected, run.Why)
		}
	})
	t.Run("but was broken before", func(t *testing.T) {
		c := giftWrap.after(map[string]string{"price/price.go": besideTotal})
		c.project = maps.Clone(c.project)
		c.project["web/web.go"] = "package web\n\nvar Lost = nothing\n"
		_, run, sent := shown(t, c)
		if len(sent) != 1 || run.Connected.Built != CheckNotRun || run.Connected.Why != brokenBefore {
			t.Errorf("%d %+v", len(sent), run.Connected)
		}
	})
	t.Run("where nothing can be compiled", func(t *testing.T) {
		_, run, _ := shown(t, secondBadge.after(map[string]string{"site/label.ts": bothLabels}))
		if run.Connected.Built != CheckNotRun || run.Connected.Why != notBuilt || run.Why != notBuilt {
			t.Errorf("%+v %s", run.Connected, run.Why)
		}
	})
	t.Run("where nothing had to change", func(t *testing.T) {
		_, run, _ := shown(t, written("order", "export function placeOrder(name, items) { return { id: 1 } }\n", "src/main.js Import placeOrder from ./order/index.js and call it."))
		if !run.Connected.Same || !strings.Contains(run.Why, "nothing had to be changed") {
			t.Errorf("%+v %s", run.Connected, run.Why)
		}
	})
}

// worked plays a worker with two replies: its work, and what it makes of being sent back.
func worked(t *testing.T, head, folder string, found TreeFindings, replies ...string) (sent []string, run Run) {
	t.Helper()
	return workedIn(t, map[string]string{"main.go": "package main\n\nfunc main() {}\n", "src/main.go": "package main\n\nfunc main() {}\n", "src/node.json": `{"address":"","children":["orders"]}`}, head, folder, found, replies...)
}

func workedIn(t *testing.T, project map[string]string, head, folder string, found TreeFindings, replies ...string) (sent []string, run Run) {
	t.Helper()
	h, told := playedWorker(t, project, head, folder, found, replies...)
	run = built(t, h, head)
	return *told, run
}

func built(t *testing.T, h *Head, head string) Run {
	t.Helper()
	var last Event
	for last = range h.Build(t.Context(), BuildOrder{Task: Task{Head: head, Title: `Grow a new branch "receipt" under the root.`}, Engine: EngineChoice{Engine: "test"}}) {
	}
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || last.Kind != Finished {
		t.Fatal(last, err)
	}
	return runs[0]
}

func playedWorker(t *testing.T, project map[string]string, head, folder string, found TreeFindings, replies ...string) (*Head, *[]string) {
	t.Helper()
	sent := new([]string)
	n := shop(t)
	n.Resolve = func(context.Context, Task) (TreeHead, error) {
		return TreeHead{Head: head, Folder: folder, Revision: 1, Digest: "digest", Reference: "place"}, nil
	}
	n.CheckTree = func(context.Context, TreeChange) (string, error) {
		if len(*sent) < 2 && len(found) > 0 {
			return "", found
		}
		return "", nil
	}
	n.OpenWorker = func(context.Context, Opening, TreeHead) (Session, error) { return "worker", nil }
	n.Engine.Close = func(Session) {}
	n.Engine.Send = func(_ context.Context, _ Session, m Message) <-chan Event {
		ch := make(chan Event, 2)
		ch <- Event{Kind: TextPiece, Text: replies[min(len(*sent), len(replies)-1)]}
		ch <- Event{Kind: Finished}
		close(ch)
		*sent = append(*sent, m.Text)
		return ch
	}
	h := connected(n)
	t.Cleanup(h.Close)
	var branch string
	fake := workerGit(t, n.Folder, &branch)
	h.workers.Git = func(ctx context.Context, dir string, a ...string) (string, string, int) {
		if a[0] == "worktree" && a[1] == "add" {
			for name, text := range project {
				write(t, a[len(a)-2], name, text)
			}
		}
		return fake(ctx, dir, a...)
	}
	return h, sent
}

var rootCard = TreeFindings{{File: "node.json", Line: 1, Rule: "— The card of the root does not name its child receipt.", Fix: "Each tree folder needs a card that matches its contents. Correct the card's address, one-line description and child list. Keep package lists on branch heads or the root."}}

const registers = "The handler takes the writer from the root.\nJoin: main.go Register web.ReceiptHandler at /receipt and hand it receipt.Write."

// The worker of the root took its request back because it was told to, and the page was never served.
func TestARepairDoesNotAskToWithdrawTheConnection(t *testing.T) {
	sent, _ := worked(t, ".", ".", rootCard, registers, "I named receipt in the card.\nJoin: none needed")
	if len(sent) != 2 || strings.Contains(sent[1], "withdraw") {
		t.Error("told to withdraw", sent)
	}
	if !strings.Contains(sent[1], "main.go Register web.ReceiptHandler") || !strings.Contains(sent[1], "yourself") {
		t.Error("nobody is asked to register the handler:\n", sent[1])
	}
	t.Run("without a finding", func(t *testing.T) {
		sent, _ := worked(t, ".", ".", nil, registers, "Registered.\nJoin: none needed")
		if len(sent) != 2 || !strings.Contains(sent[1], "main.go Register web.ReceiptHandler") {
			t.Error("not sent back", len(sent))
		}
	})
	t.Run("where the tree starts in a folder", func(t *testing.T) {
		sent, run := worked(t, ".", "src", nil, "Built.\nJoin: src/main.go register the receipt", "Still open.\nJoin: src/main.go register the receipt")
		if len(sent) != 2 || !strings.Contains(sent[0], "is yours") || !strings.Contains(sent[1], "src/main.go register the receipt") || !strings.Contains(run.Why, "src/main.go register the receipt") {
			t.Error("dropped without a word", len(sent), run.Why)
		}
	})
	t.Run("and still asked for", func(t *testing.T) {
		_, run := worked(t, ".", ".", rootCard, registers)
		if !strings.Contains(run.Why, "main.go Register web.ReceiptHandler") {
			t.Errorf("dropped without a word: %q", run.Why)
		}
	})
	t.Run("a branch", func(t *testing.T) {
		_, run := worked(t, "orders", "src/orders", TreeFindings{{File: "src/orders/node.json", Line: 1, Rule: "— The card of orders has no sentence.", Fix: "Write one."}},
			"Built.\nJoin: src/main.go call orders", "The card is right now.\nJoin: none needed")
		if run.Connection == nil || len(run.Join) != 1 {
			t.Error("nothing uses the branch, and no connection is offered", run.Join)
		}
	})
}

func TestALineThatWasAddedIsNotSaidToBeGone(t *testing.T) {
	_, run := worked(t, ".", ".", rootCard, "Done.\nJoin: none needed")
	if !strings.Contains(run.Why, "does not name its child receipt") || strings.Contains(run.Why, "not in the work any more") || strings.Contains(run.Why, "If you ordered it") {
		t.Error(run.Why)
	}
	both := append(TreeFindings{{File: "src/basket/index.js", Line: 1, Rule: "points sideways to goods."}}, rootCard...)
	if _, run = worked(t, ".", ".", both, "Done.\nJoin: none needed"); !strings.Contains(run.Why, "points sideways to goods. That is not in the work any more. If you ordered it") || !strings.Contains(run.Why, "does not name its child receipt. That is put right now.") {
		t.Error(run.Why)
	}
}

func TestWorkIsNotNamedAfterItsPlace(t *testing.T) {
	for order, want := range map[string]string{
		"Father: site\nFolder: stock_note\nDoes: Shows \"few left\" beside a product name when fewer than five units remain.\nImplement in TypeScript. Write only within site/stock_note.": "Shows \"few left\" beside a product name when fewer than five units remain.",
		"Father: web\nFolder: receipt_line\nDoes: Formats a receipt line for a product and count.\nImplement in Go, matching web conventions.":                                             "Formats a receipt line for a product and count.",
		"Father: web\nFolder: receipt_line\n\nImplement a receipt line.":                                                                                                                   "Implement a receipt line.",
		// A lead wrote its whole order in one paragraph, and all that fitted became the name.
		"Implement basket only. Shop interfaces: Go 1.22, standard library. Goods has names and prices.": "Implement basket only.",
		"Change price.go so that Go 1.22 builds it, e.g. with a loop. Then run it.":                      "Change price.go so that Go 1.22 builds it, e.g. with a loop.",
		"Father: web":                      "Father: web",
		"Does: it work?\nLook at main.go.": "Does: it work?",
		"Fix: the total is wrong\nSee it.": "Fix: the total is wrong",
	} {
		if got := TitleOf(Task{Do: order}); got != oneLine(want, 72) {
			t.Errorf("%q, not %q", got, want)
		}
	}
}

// The page went on saying that the folder is no Git repository after the tree was put into one.
func TestAFirstCommitIsNews(t *testing.T) {
	n := shop(t)
	put(t, n.Folder, "node.json", "{}")
	h := connected(n)
	defer h.Close()
	h.workers.Git = func(_ context.Context, _ string, a ...string) (string, string, int) {
		switch a[0] {
		case "rev-parse":
			return "base", "", 0
		case "write-tree", "commit-tree":
			return "made", "", 0
		}
		return "", "", 0
	}
	news := h.Changed(t.Context())
	if err := h.CommitTree(t.Context(), []string{"node.json"}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-news:
	default:
		t.Error("nobody is told")
	}
}

// What the lead queues without a name is called as its work is, and the work that was done for a
// task still counts for it.
func TestAQueuedOrderIsNamedByItsFirstSentence(t *testing.T) {
	h := connected(shop(t))
	defer h.Close()
	task, err := h.AddTask(Task{Head: "orders", Do: "Implement basket only. Shop interfaces: Go 1.22, standard library. Goods has names and prices."})
	if err != nil {
		t.Fatal(err)
	}
	if task.Title != "Implement basket only." {
		t.Errorf("it is called %q", task.Title)
	}
	if err := h.save(kept{Run: Run{ID: "run", Task: task, State: RunAccepted}}); err != nil {
		t.Fatal(err)
	}
	if list, err := h.TaskList(); err != nil || len(list) != 1 || list[0].State != TaskDone {
		t.Errorf("%+v %v", list, err)
	}
}
