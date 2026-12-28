//go:build unix

package work

import (
	"maps"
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
