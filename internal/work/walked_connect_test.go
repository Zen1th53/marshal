//go:build unix

package work

import (
	"maps"
	"strings"
	"testing"
)

// A small shop in Go and TypeScript that was no tree before: no folder has a card, main.go starts
// the server, and only web uses price.
var oldShop = map[string]string{
	"go.mod":              "module example.invalid/shop\n\ngo 1.22\n",
	"main.go":             "// Command shop serves the shop on port 8080.\npackage main\n\nimport (\n\t\"example.invalid/shop/store\"\n\t\"example.invalid/shop/web\"\n)\n\nfunc main() {\n\ts := store.New()\n\ts.Add(store.Product{Name: \"tea\", Cents: 350})\n\tprintln(web.Cost(s))\n}\n",
	"store/store.go":      "// Package store keeps the products in memory.\npackage store\n\n// Product is one thing the shop sells. Cents is its price before tax.\ntype Product struct {\n\tName  string\n\tCents int\n}\n\n// Store holds the products by name.\ntype Store struct{ products map[string]Product }\n\n// New makes an empty store.\nfunc New() *Store { return &Store{products: map[string]Product{}} }\n\n// Add keeps a product.\nfunc (s *Store) Add(p Product) { s.products[p.Name] = p }\n\n// Get finds a product.\nfunc (s *Store) Get(name string) Product { return s.products[name] }\n",
	"price/price.go":      "// Package price works out what a customer pays.\npackage price\n\nimport \"example.invalid/shop/store\"\n\n// Tax is in percent.\nconst Tax = 12\n\n// Total is the price of n pieces with tax, in cents.\nfunc Total(p store.Product, n int) int { return p.Cents * n * (100 + Tax) / 100 }\n",
	"price/price_test.go": "package price\n\nimport \"example.invalid/shop/store\"\n\nvar tea = Total(store.Product{Name: \"tea\", Cents: 100}, 2)\n",
	"web/web.go":          "// Package web answers the shop's requests.\npackage web\n\nimport (\n\t\"example.invalid/shop/price\"\n\t\"example.invalid/shop/store\"\n)\n\n// Cost is the price of one tea.\nfunc Cost(s *store.Store) int { return price.Total(s.Get(\"tea\"), 1) }\n",
	"site/money.ts":       "export function cents(n: number): string {\n  return (n / 100).toFixed(2);\n}\n",
	"site/label.ts":       "import { cents } from \"./money\";\n\nexport function label(name: string, n: number): string {\n  return name + \": \" + cents(n);\n}\n",
}

func with(project, more map[string]string) map[string]string {
	all := maps.Clone(project)
	maps.Copy(all, more)
	return all
}

var wrapped = map[string]string{
	"price/giftwrap.go": "package price\n\n// GiftWrapFee returns the fee in cents for the wrapped pieces.\nfunc GiftWrapFee(wrapped int) int {\n\tif wrapped <= 0 {\n\t\treturn 0\n\t}\n\treturn 200 * wrapped\n}\n",
	"price/node.json":   "{\n  \"address\": \"price\",\n  \"does\": \"Calculates taxed product totals and gift wrap fees in cents.\",\n  \"children\": []\n}\n",
}

const wrapReport = "Added GiftWrapFee in price/giftwrap.go, charging 200 cents per wrapped piece. Added price/giftwrap_test.go and price/node.json.\n\nAll Go tests passed.\n\nJoin: price/price.go Add GiftWrapFee(wrapped) to Total using the wrapped piece count.\nJoin: node.json Create the root card and list price as a child."

// The worker of price asked for a change in price/price.go. The card left that out and asked for a
// call of price in main.go, which web calls already, and Connect put a line there that nobody needs.
func TestARequestInTheWorkersOwnFolderIsItsOwnToMake(t *testing.T) {
	project := with(oldShop, wrapped)
	invented := func(t *testing.T, run Run) {
		t.Helper()
		if len(run.Join) != 1 || !strings.HasPrefix(run.Join[0], "node.json ") || run.Connection == nil {
			t.Errorf("not only the card is left to connect: %q", run.Join)
		}
	}
	t.Run("and it makes it", func(t *testing.T) {
		sent, run := workedIn(t, project, "price", "price", nil, wrapReport, "Total adds the fee now.\nJoin: node.json Create the root card and list price as a child.")
		if len(sent) != 2 || !strings.Contains(sent[1], "price/price.go Add GiftWrapFee(wrapped) to Total") || !strings.Contains(sent[1], "yourself") {
			t.Errorf("not sent back to make its own edit: %d turns", len(sent))
		}
		invented(t, run)
		if strings.Contains(run.Why, "price/price.go") {
			t.Error(run.Why)
		}
	})
	t.Run("and it only asks again", func(t *testing.T) { // the order told it to ask
		_, run := workedIn(t, project, "price", "price", nil, wrapReport)
		if !strings.Contains(run.Why, "price/price.go Add GiftWrapFee(wrapped) to Total") {
			t.Errorf("left out without a word: %q", run.Why)
		}
		invented(t, run)
		c := priceCard
		c.join, c.why = run.Join, run.Why
		h, _, _, last := c.connect(t) // the card makes no use of the new function
		runs, err := h.SavedRuns()
		if err != nil || last.Kind != Finished || runs[0].Connected == nil || !strings.HasPrefix(runs[0].Why, run.Why) || !strings.HasSuffix(runs[0].Why, "still builds with this connection.") {
			t.Errorf("connected, and the missing edit is forgotten: %v %+v %v", last, runs, err)
		}
	})
}

var priceCard = attempt{
	folder: "price", order: "A gift wrap fee in price.", project: oldShop, worker: wrapped,
	join:  []string{"node.json Create the root card and list price as a child."},
	turns: []map[string]string{{"node.json": `{"address":"","does":"Starts the shop server.","children":["price"]}`}},
}

// Its card is all that such a folder needs, because the shop calls it already. A line in main.go
// that prints one fee is no connection.
func TestAFolderInUseIsConnectedByItsCard(t *testing.T) {
	t.Run("in Go", func(t *testing.T) {
		priceCard.acceptedAfterConnect(t)
		if _, _, sent, _ := priceCard.connect(t); !strings.Contains(sent[0], "uses price already") || strings.Contains(sent[0], "No file is named that uses the branch") {
			t.Error("asked for a call that nobody needs:\n", sent[0])
		}
	})
	t.Run("with a call that nobody asked for", func(t *testing.T) {
		main := strings.NewReplacer("import (\n", "import (\n\t\"example.invalid/shop/price\"\n", "\tprintln(web", "\tprintln(\"Gift wrap costs\", price.GiftWrapFee(1))\n\tprintln(web").Replace(oldShop["main.go"])
		c := priceCard.after(with(priceCard.turns[0], map[string]string{"main.go": main}))
		if _, _, _, last := c.connect(t); last.Kind != Failed {
			t.Error("a line that nobody needs is offered to the user")
		}
	})
	t.Run("in a script of another folder", func(t *testing.T) {
		c := priceCard
		c.project = map[string]string{"main.js": "import { cost } from './web/index.js'\ncost()\n", "price/total.js": "export const total = n => n\n",
			"web/index.js": "import { total } from '../price/total.js'\nexport const cost = () => total(1)\n"}
		c.worker = map[string]string{"price/node.json": `{"address":"price","children":[]}`, "price/wrap.js": "export const wrap = n => 200 * n\n"}
		c.acceptedAfterConnect(t)
	})
	for name, web := range map[string]string{
		"used nowhere":                      "package web\n",
		"a package of that name from afar":  "package web\n\nimport \"example.org/price\"\n\nvar Cost = price.Total(1)\n",
		"only imported":                     "package web\n\nimport _ \"example.invalid/shop/price\"\n",
		"only named in a comment of others": "package web\n\n// price.Total comes here\n",
	} {
		t.Run(name, func(t *testing.T) {
			c := priceCard
			c.project = with(oldShop, map[string]string{"web/web.go": web})
			if _, _, sent, last := c.connect(t); last.Kind != Failed || !strings.Contains(last.Text, "still needs a call") || !strings.Contains(sent[0], "No file is named that uses the branch") {
				t.Error("a card alone was enough: ", last)
			}
		})
	}
}

var feeOfWrapping = map[string]string{
	"price/gift_wrap/node.json": `{"address":"price/gift_wrap","does":"Calculates the gift wrapping fee at 200 cents per piece.","children":[],"imports":[]}`,
	"price/gift_wrap/fee.go":    "package gift_wrap\n\n// Fee returns the cost of wrapping pieces in cents.\nfunc Fee(pieces int) int { return 200 * pieces }\n",
}

const (
	cardAsked   = "price/node.json Create the parent card and list gift_wrap as a child."
	lastAsked   = "price/price.go Add wrapped pieces as the last argument to Total and add gift_wrap.Fee(wrapped) to the taxed total."
	strictAsked = "price/price.go Change Total to exactly func Total(p store.Product, n int, wrapped int) int and add gift_wrap.Fee(wrapped) to the taxed total. No variadic argument or second function."
)

// The engine could not do what was asked, and said why. The card had only Marshal's own sentence.
func TestTheReasonOfTheEngineIsKeptWhenNothingWasConnected(t *testing.T) {
	c := attempt{folder: "price/gift_wrap", order: "Under price add a new folder gift_wrap.", project: oldShop, worker: feeOfWrapping, join: []string{cardAsked, strictAsked},
		turns: []map[string]string{{"price/node.json": `{"address":"price","does":"Calculates the price of products with tax and gift wrapping.","children":["gift_wrap"],"imports":[]}`}},
		says:  "Created `price/node.json` and listed `gift_wrap` as a child.\n\n**The code connection is blocked by conflicting requirements.** The exact three-argument `Total` signature would break existing two-argument calls in `price/price_test.go` and `web/web.go`. Neither file is authorized for changes, and the request prohibits a variadic argument or second function.\n\n**Missing connection:** Please authorize changes to `price/price_test.go` and `web/web.go` so I can pass `0` for wrapped pieces and implement the exact requested signature."}
	h, _, _, last := c.connect(t)
	runs, err := h.SavedRuns()
	if err != nil || last.Kind != Failed || runs[0].Connected == nil || runs[0].Connected.Failed != last.Text || !strings.Contains(runs[0].Why, last.Text) {
		t.Fatal(last, runs, err)
	}
	if said := runs[0].Connected.Said; !strings.Contains(said, "would break existing two-argument calls in price/price_test.go and web/web.go") {
		t.Errorf("the engine's reason is lost: %q", said)
	}
}

// Sent back for another connection, the worker asked for it, and the card listed both.
func TestALaterRequestTakesThePlaceOfTheEarlierOne(t *testing.T) {
	project := with(oldShop, feeOfWrapping)
	const first = "Added Fee in price/gift_wrap/fee.go to charge 200 cents per wrapped piece.\n\nJoin: " + cardAsked + "\nJoin: " + lastAsked + "\nJoin: price/price_test.go Update Total calls and test the wrapping fee.\nJoin: web/web.go Pass zero wrapped pieces to the existing Total call."
	again := func(t *testing.T, note, report string) []string {
		h, sent := playedWorker(t, project, "price/gift_wrap", "price/gift_wrap", nil, first, report)
		run := built(t, h, "price/gift_wrap")
		if len(run.Join) != 2 || run.Join[1] != lastAsked {
			t.Fatalf("%q", run.Join)
		}
		var last Event
		for last = range h.Rework(t.Context(), ReworkOrder{Run: run.ID, Note: note}) {
		}
		runs, err := h.SavedRuns()
		if err != nil || last.Kind != Finished || len(runs) != 2 || runs[0].From != run.ID {
			t.Fatal(last, runs, err)
		}
		if !strings.Contains((*sent)[1], "takes the place") {
			t.Error("the worker is not told what a new request does")
		}
		return runs[0].Join
	}
	const note = "Do not change your code. Ask for this connection instead: price/price.go gets exactly the signature func Total(p store.Product, n int, wrapped int) int, not variadic."
	if got := again(t, note, "No files changed.\n\nJoin: "+strictAsked); len(got) != 2 || got[0] != cardAsked || got[1] != strictAsked {
		t.Errorf("%q", got)
	}
	if got := again(t, "Give the fee a better comment.", "Done."); len(got) != 2 || got[1] != lastAsked {
		t.Errorf("a request that still counts is gone: %q", got)
	}
	const both = "price/price.go export gift_wrap.Fee as Wrapping"
	if got := again(t, note, "No files changed.\n\nJoin: "+strictAsked+"\nJoin: "+both); len(got) != 3 || got[1] != strictAsked || got[2] != both {
		t.Errorf("two requests of one report: %q", got)
	}
}

// "The project still builds" was said of a change in TypeScript, and only the Go code was compiled.
func TestOnlyWhatWasCompiledIsSaidToBuild(t *testing.T) {
	note := attempt{folder: "site/stock-note", order: "Create only site/stock-note.", project: oldShop,
		worker: map[string]string{"site/stock-note/node.json": `{"address":"site/stock-note","children":[]}`,
			"site/stock-note/index.ts": "export function stockNote(name: string, piecesRemaining: number): string {\n  return piecesRemaining < 3 ? name + \" few left\" : name;\n}\n"},
		join: []string{"site/label.ts Call stockNote on the name with a separate stock count, preserving price formatting.", "site/node.json Create the parent card and list stock-note as a child."},
		turns: []map[string]string{{"site/node.json": `{"address":"site","does":"Format product labels with a stock notice and price.","children":["stock-note"],"imports":[]}`,
			"site/label.ts": "import { cents } from \"./money\";\nimport { stockNote } from \"./stock-note\";\n\nexport function label(name: string, n: number, piecesRemaining?: number): string {\n  const displayName = piecesRemaining === undefined ? name : stockNote(name, piecesRemaining);\n  return displayName + \": \" + cents(n);\n}\n"}}}
	fee := attempt{folder: "price/gift_wrap", order: "Under price add a new folder gift_wrap.", project: oldShop, worker: feeOfWrapping, join: []string{cardAsked, lastAsked},
		turns: []map[string]string{{"price/node.json": `{"address":"price","children":["gift_wrap"]}`,
			"price/price.go": "package price\n\nimport (\n\t\"example.invalid/shop/price/gift_wrap\"\n\t\"example.invalid/shop/store\"\n)\n\nfunc Total(p store.Product, n int, wrapped ...int) int {\n\ttotal := p.Cents * n * 112 / 100\n\tfor _, w := range wrapped {\n\t\ttotal += gift_wrap.Fee(w)\n\t}\n\treturn total\n}\n"}}}
	mixed := fee
	mixed.worker = with(fee.worker, map[string]string{"price/gift_wrap/label.ts": "export const label = 'wrapped'\n"})
	compiled := note
	compiled.project = with(oldShop, map[string]string{"tsconfig.json": "{}", "node_modules/.bin/tsc": ""})
	for name, c := range map[string]struct {
		attempt
		built CheckState
		why   string
	}{
		"TypeScript beside Go":        {note, CheckNotRun, "Marshal did not check whether the TypeScript code still builds, because it knows no command for that here. Only the Go code was compiled, and it still builds."},
		"Go":                          {fee, CheckPassed, "The project still builds with this connection."},
		"Go and TypeScript":           {mixed, CheckNotRun, "Marshal did not check whether the TypeScript code still builds, because it knows no command for that here. Only the Go code was compiled, and it still builds."},
		"TypeScript and its compiler": {compiled, CheckPassed, "The project still builds with this connection."},
	} {
		t.Run(name, func(t *testing.T) {
			h, _, _, last := c.connect(t)
			runs, err := h.SavedRuns()
			if err != nil || last.Kind != Finished || runs[0].Connected == nil {
				t.Fatal(last, runs, err)
			}
			if runs[0].Connected.Built != c.built || runs[0].Why != c.why {
				t.Errorf("%s: %q", runs[0].Connected.Built, runs[0].Why)
			}
		})
	}
}
