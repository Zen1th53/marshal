//go:build unix

package work

import (
	"strings"
	"testing"
)

const (
	startOfTheShop = `(function startShop(base) {
  if (!window.goods || !window.createBasket) {
    const script = document.createElement('script')
    script.src = new URL(window.goods ? 'basket/index.js' : 'goods/index.js', base).href
    script.onload = () => startShop(base)
    document.head.append(script)
    return
  }
`
	restOfTheShop = `
  const basket = window.createBasket()
  show(document.createTextNode('Your order'))
  byId('checkout').onclick = () => show(window.createOrder(basket.lines()))
})(document.currentScript.src)
`
	loadsByName = `  if (missing) {
    const script = document.createElement('script')
    script.src = new URL(missing + '/index.js', base).href
    script.onload = () => startShop(base)
    document.head.append(script)
    return
  }
`
)

// The shop of the walk: classic scripts, which the page loads one after the other. It called the
// order before there was one.
var orderScript = attempt{
	folder: "src/order", order: "Build only src/order/index.js for the shop.",
	project: map[string]string{
		"src/node.json":        `{"address":"","does":"Connects the goods list, basket, and order.","children":["goods","basket","order"]}`,
		"src/main.js":          startOfTheShop + restOfTheShop,
		"src/goods/node.json":  `{"address":"goods","children":[]}`,
		"src/goods/index.js":   "window.goods = [{ id: 'rice', cents: 349 }]\n",
		"src/basket/node.json": `{"address":"basket","children":[]}`,
		"src/basket/index.js":  "window.createBasket = function createBasket() { return { lines() { return [] } } }\n",
		"src/order/node.json":  `{"address":"order","children":[]}`,
	},
	worker: map[string]string{"src/order/index.js": "window.createOrder = function createOrder(lines) {\n  return 'Demo order ' + lines.length\n}\n"},
	join:   []string{"src/main.js Load src/order/index.js as a classic script and call window.createOrder(lines) at checkout."},
}

func (c attempt) starting(start string) attempt {
	return c.after(map[string]string{"src/main.js": start + restOfTheShop})
}

// The branch was loaded by a name that the code puts together, and called where the call stood
// already. The answer must not depend on how the engine writes that.
func TestABranchLoadedByItsNameIsConnected(t *testing.T) {
	const page = "(function startShop(base) {\n"
	for name, start := range map[string]string{
		"a choice over lines": page + "  const missing = !window.goods ? 'goods'\n    : !window.createBasket ? 'basket'\n    : !window.createOrder ? 'order' : null\n" + loadsByName,
		"a choice in a line":  page + "  const missing = !window.goods ? 'goods' : !window.createBasket ? 'basket' : !window.createOrder ? 'order' : null\n" + loadsByName,
		"one after the other": page + "  let missing\n  if (!window.goods) missing = 'goods'\n  else if (!window.createBasket) missing = 'basket'\n  else if (!window.createOrder) missing = 'order'\n" + loadsByName,
		"a list of names":     page + "  const missing = ['goods', 'basket', 'order'].find(name => !document.querySelector('#' + name))\n" + loadsByName,
		"a list of files":     page + "  for (const file of [\n    'goods/index.js',\n    'basket/index.js',\n    'order/index.js',\n  ]) load(new URL(file, base))\n",
		"a table":             page + "  const missing = Object.entries({\n    goods: 'goods/index.js',\n    createBasket: 'basket/index.js',\n    createOrder: 'order/index.js',\n  }).find(([name]) => !window[name])\n" + loadsByName,
		"a template":          page + "  for (const file of [`${base}/goods/index.js`, `${base}/basket/index.js`, `${base}/order/index.js`]) load(file)\n",
	} {
		t.Run(name, func(t *testing.T) { orderScript.starting(start).acceptedAfterConnect(t) })
	}
	t.Run("and stands there already", func(t *testing.T) {
		c := orderScript
		c.project = with(c.project, map[string]string{"src/main.js": page + "  for (const name of ['goods', 'basket', 'order']) load(name)\n" + restOfTheShop})
		c.acceptedAfterConnect(t)
	})
}

func TestANameAloneIsNoConnection(t *testing.T) {
	never := orderScript
	never.project = with(never.project, map[string]string{"src/main.js": strings.Replace(startOfTheShop+restOfTheShop, "window.createOrder(basket.lines())", "'Thanks'", 1)})
	for name, c := range map[string]attempt{
		"nothing is changed":   orderScript,
		"only a comment":       orderScript.starting("// load('order/index.js')\n" + startOfTheShop),
		"only words to read":   orderScript.starting("const title = 'Make an order here'\n" + startOfTheShop),
		"named and never used": never.after(map[string]string{"src/main.js": "const parts = ['goods', 'basket', 'order']\n" + never.project["src/main.js"] + "/* window.createOrder() */\n"}),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, _, last := c.connect(t); last.Kind != Failed {
				t.Fatal("connected: ", last)
			}
		})
	}
}
