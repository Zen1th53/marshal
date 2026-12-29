package connect

import (
	"context"
	"path"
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
		if Check(t.Context(), git, ".", "shop/", "src/basket", "worker", "joined", Asked{Requests: []string{edit.file + " change"}}) == nil {
			t.Error("allowed", edit)
		}
	}
}

func TestDiscountNeedsMoreThanACard(t *testing.T) {
	git := func(context.Context, string, ...string) (string, string, int) {
		return "A\x00price/node.json\x00", "", 0
	}
	if Check(t.Context(), git, ".", "", "price/give_discount_ten", "worker", "joined", Asked{Requests: []string{
		`price/node.json add a card with address "price", does "Work out what a customer pays", children ["give_discount_ten"], imports []`,
		"price/price.go call the discount from Total",
	}}) == nil {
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
			if args[1] == "worker:price/node.json" {
				return "", "", 128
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
		return Check(t.Context(), git, ".", "", "price/give_discount_ten", "worker", "joined", Asked{Requests: []string{"price/node.json add child", "price/price.go call the discount"}})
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

func TestQuotedWordsAreNotFiles(t *testing.T) {
	const order = "A stock note in site: a TypeScript function that adds \"few left\" after a name when fewer than 3 pieces are left. The function label in site/label.ts must call it."
	if files := OrderedFiles("site/stock_note_site", order); !slices.Equal(files, []string{"site/label.ts"}) {
		t.Fatal(files)
	}
	if files := OrderedFiles("site/stock_note_site", `Change "money.ts" and "docs/my notes"`); !slices.Equal(files, []string{"site/money.ts", "money.ts", "docs/my notes"}) {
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
	if Check(t.Context(), git, ".", "", "price/discount", "before", "after", Asked{Requests: []string{"price/node.json list discount"}}) == nil {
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
	if Check(t.Context(), git, ".", "", "price/discount", "before", "after", Asked{Requests: []string{"price/price.go call discount"}}) == nil {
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
			case "before:node.json", "after:node.json":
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
		return Check(t.Context(), git, ".", "", "basket", "before", "after", Asked{Requests: []string{"app.js register basket"}})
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
		return Check(t.Context(), git, ".", "", "price/discount", "before", "after", Asked{Requests: requests})
	}
	code = "package price\nimport \"shop/price/discount\"\nvar Off = discount.Off(1)"
	if err := check(); err != nil {
		t.Error(err)
	}
	if told := Choose("", "price/discount", requests); !strings.Contains(told, "price") {
		t.Error(told)
	}
	if Choose("", "price/discount", append(requests, "price/total.go call discount")) != "" {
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

// A script takes functions out of the branch by name; the name of the folder is in the import only.
func TestScriptConnectionUsesAnImportedName(t *testing.T) {
	const before = "export function label(cents: number): string {\n  return `${cents}`;\n}\n"
	for _, c := range []struct {
		name, folder, file, before, after string
		connected                         bool
	}{
		{"typescript", "site/badge_site_typescript", "site/label.ts", before,
			"import { badge } from \"./badge_site_typescript/index.js\";\n\nexport function label(cents: number): string {\n  return badge(`${cents}`, cents);\n}\n", true},
		{"renamed", "site/discount", "site/label.js", "f(3)", "import {off as less} from './discount/index.js'\nless(3)", true},
		{"whole module", "site/discount", "site/label.js", "f(3)", "import * as d from './discount/index.js'\nd.off(3)", true},
		{"require", "site/discount", "site/label.js", "f(3)", "const { off } = require('./discount')\noff(3)", true},
		{"python", "shop/discount", "shop/total.py", "f(3)", "from .discount import off\n\ntotal = off(3)", true},
		{"python alias", "shop/discount", "shop/total.py", "f(3)", "import shop.discount.rule as r\nr.off(3)", true},
		{"moved from another file", "site/discount", "site/label.js", "import {off} from './old.js'\noff(3)", "import {off} from './discount/index.js'\noff(3)", true},
		{"over several lines", "site/discount", "site/label.ts", "f(3)", "import {\n  off,\n} from './discount/index.js'\nreturn off(\n  3,\n)", true},
		{"element", "site/badge", "site/label.tsx", "f(3)", "import Mark from './badge/index.js'\nreturn <Mark cents={3} />", true},
		{"handed on directly", "src/goods", "src/main.js", "export {}", "export { goods } from './goods/index.js'", true},
		{"all handed on", "src/goods", "src/main.js", "export {}", "export * from './goods/index.js'", true},
		{"spread", "src/goods", "src/main.js", "export {}", "import { goods } from './goods/index.js'\nexport const all = [...goods]", true},
		{"list in python", "shop/goods", "shop/main.py", "a = 1", "from .goods import goods\n\nSHOP = {\"goods\": goods}", true},
		{"in a template", "src/goods", "src/main.js", "f(3)", "import { goods } from './goods/index.js'\nexport const text = `we have ${goods}`", true},
		{"only its name", "src/goods", "src/main.js", "export {}", "import { goods } from './goods/index.js'\nexport const text = 'goods'", false},
		{"text of a template", "src/goods", "src/main.js", "export {}", "import { goods } from './goods/index.js'\nexport const text = `goods`", false},
		{"a key", "src/goods", "src/main.js", "export {}", "import { goods as list } from './goods/index.js'\nexport const shop = { list: [] }", false},
		{"a field", "src/goods", "src/main.js", "export {}", "import { list } from './goods/index.js'\nexport const all = [shop.list]", false},
		{"only a type", "src/goods", "src/main.ts", "export {}", "import type { Good } from './goods/index.js'\nexport const all = [] as Good[]", false},
		{"another list handed on", "src/goods", "src/main.js", "export {}", "export { goods } from './basket/index.js'", false},
		{"handed on before", "src/goods", "src/main.js", "export { goods } from './goods/index.js'", "// more\nexport { goods } from './goods/index.js'", true},
		{"a list of its own", "src/goods", "src/main.js", "export {}", "const goods = []\nexport { goods }", false},
		{"import alone", "site/discount", "site/label.js", "f(3)", "import {off} from './discount/index.js'\nf(3)", false},
		{"require alone", "site/discount", "site/label.js", "f(3)", "const { off } = require('./discount')\nf(3)", false},
		{"python import alone", "shop/discount", "shop/total.py", "f(3)", "from .discount import off\nf(3)", false},
		{"python trailing comment", "shop/discount", "shop/total.py", "f(3)", "from .discount import off\nf(3)  # off(3)", false},
		{"in a comment", "site/discount", "site/label.js", "f(3)", "import {off} from './discount/index.js'\n// off(3)\nf(3)", false},
		{"another branch", "site/discount", "site/label.js", "f(3)", "import {off} from './basket/index.js'\noff(3)", false},
		{"nested in another branch", "site/discount", "site/label.js", "f(3)", "import {off} from './basket/discount/index.js'\noff(3)", false},
		{"longer name", "site/discount", "site/label.js", "f(3)", "import {off} from './discount/index.js'\nturnoff(3)", false},
	} {
		git := func(_ context.Context, _ string, args ...string) (string, string, int) {
			switch {
			case args[0] == "diff-tree":
				return "M\x00" + c.file + "\x00", "", 0
			case strings.HasSuffix(args[1], "/node.json"):
				return `{"children":["` + path.Base(c.folder) + `"]}`, "", 0
			case args[1] == "before:"+c.file:
				return c.before, "", 0
			}
			return c.after, "", 0
		}
		err := Check(t.Context(), git, ".", "", c.folder, "before", "after", Asked{Requests: []string{c.file + " use the branch"}})
		if (err == nil) != c.connected {
			t.Error(c.name, err)
		}
	}
}

// A list in Go has nothing to call either.
func TestGoDataIsConnectedWithoutACall(t *testing.T) {
	for code, connected := range map[string]bool{
		"var Goods = goods.List":                        true,
		"var Shop = shop{Goods: goods.List}":            true,
		"var _ = goods.List":                            false,
		"func f() { _ = goods.List }":                   false,
		"// goods.List":                                 false,
		"var Goods = other.List":                        false,
		"var Goods []goods.Good":                        false,
		"type shop struct{ all []goods.Good }":          false,
		"func f(all map[string]goods.Good) {}":          false,
		"var Best = goods.Good{Name: \"tea\"}":          true,
		"var cart goods.Cart\nfunc f() { cart.Set(1) }": true,
		"func f(cart *goods.Cart) { cart.Set(1) }":      true,
		"type shop struct{ cart goods.Cart }\nfunc (s *shop) f() { s.cart.Set(1) }":                    true,
		"func f(all map[string]*goods.Cart) { for _, c := range all { c.Set(1) } }":                    true,
		"var cart goods.Cart\nfunc f() {}":                                                             false,
		"var cart goods.Cart\nfunc f(cart other) { cart.Set(1) }":                                      false,
		"type a struct{ cart goods.Cart }\ntype b struct{ cart other }\nfunc f(x b) { x.cart.Set(1) }": false,
	} {
		git := func(_ context.Context, _ string, args ...string) (string, string, int) {
			switch {
			case args[0] == "diff-tree":
				return "M\x00shop.go\x00", "", 0
			case args[1] == "after:node.json":
				return `{"children":["goods"]}`, "", 0
			case args[1] == "after:shop.go":
				return "package shop\n\nimport \"example.invalid/shop/goods\"\n\n" + code, "", 0
			}
			return "package shop", "", 0
		}
		if err := Check(t.Context(), git, ".", "", "goods", "before", "after", Asked{Requests: []string{"shop.go offer the list"}}); (err == nil) != connected {
			t.Error(code, err)
		}
	}
}

// The folder is gift-wrap, and Go allows no such name for its package.
func TestAPackageNamedOtherwiseThanItsFolder(t *testing.T) {
	const old = "package price\n\nimport \"example.invalid/shop/store\"\n\nvar Total = store.Sum(1)\n"
	for call, connected := range map[string]bool{"gift_wrap.Fee(1)": true, "giftwrap.Fee(1)": true, "fee.Of(1)": true, "store.Sum(2)": false} {
		now := strings.NewReplacer("import ", "import \"example.invalid/shop/price/gift-wrap\"\nimport ", "Sum(1)", "Sum(1) + "+call).Replace(old)
		if got := usesChild("price/price.go", old, now, "price/gift-wrap"); got != connected {
			t.Error(call, got)
		}
	}
}

func TestWordsOfARequestAreNotFunctions(t *testing.T) {
	const page = "import { placeOrder } from './order/index.js'\nplaceOrder(name)\n"
	for request, there := range map[string]bool{
		"main.js Import placeOrder and call it (once) with the name, e.g. on submit, i.e. at the end.": true,
		"main.js call placeOrder(name)":     true,
		"main.js call order.cancel(name)":   false,
		"main.js import and call dropOrder": false,
	} {
		if inPlace("main.js", page, request) != there {
			t.Error(!there, request)
		}
	}
}

// The usual ways in which a Python file takes a branch and uses it.
func TestPythonImportsOfABranch(t *testing.T) {
	const folder = "tools/stars"
	for name, c := range map[string]struct {
		file, text string
		used       bool
	}{
		"from the package":          {"tools/report.py", "from tools import stars\nprint(stars.stars('a'))", true},
		"beside another name":       {"tools/report.py", "from tools import names, stars\nprint(stars.stars('a'))", true},
		"over several lines":        {"tools/report.py", "from tools import (\n    names,\n    stars,\n)\nprint(stars.stars('a'))", true},
		"over a broken line":        {"tools/report.py", "from tools import names, \\\n    stars\nprint(stars.stars('a'))", true},
		"under another name":        {"tools/report.py", "from tools import stars as s\nprint(s.stars('a'))", true},
		"from the same folder":      {"tools/report.py", "from . import stars\nprint(stars.stars('a'))", true},
		"a name of it":              {"tools/report.py", "from tools.stars import stars\nprint(stars('a'))", true},
		"a name of it as another":   {"tools/report.py", "from tools.stars import stars as mark\nprint(mark('a'))", true},
		"the whole module":          {"tools/report.py", "import tools.stars\nprint(tools.stars.stars('a'))", true},
		"beside another module":     {"tools/report.py", "import os, tools.stars\nprint(tools.stars.stars('a'))", true},
		"the module as another":     {"tools/report.py", "import os, tools.stars as s\nprint(s.stars('a'))", true},
		"a file of it":              {"tools/report.py", "import tools.stars.rule\ntools.stars.rule.stars('a')", true},
		"below a source folder":     {"tools/report.py", "from shop.tools import stars\nstars.stars('a')", true},
		"in a formatted text":       {"tools/report.py", "from tools import stars\nprint(f'{stars.stars(\"a\")} costs {1:>3}')", true},
		"handed on":                 {"tools/report.py", "from tools import stars\nHELPERS = [stars]", true},
		"from another folder":       {"web/page.py", "from tools import stars\nstars.stars('a')", true},
		"whole from another folder": {"web/page.py", "import tools.stars\ntools.stars.stars('a')", true},
		"up and down":               {"web/page.py", "from ..tools import stars\nstars.stars('a')", true},

		"only the import":           {"tools/report.py", "from tools import stars\nprint('a')", false},
		"only the whole import":     {"tools/report.py", "import tools.stars\nprint('a')", false},
		"only the other name":       {"tools/report.py", "from tools import names, stars\nprint(names.nice('a'))", false},
		"only in a comment":         {"tools/report.py", "from tools import stars\n# stars.stars('a')", false},
		"only in a text":            {"tools/report.py", "from tools import stars\n\"\"\"stars.stars('a')\"\"\"", false},
		"words of a formatted text": {"tools/report.py", "from tools import stars\nprint(f'stars {1} {{stars}}')", false},
		"another module of it":      {"tools/report.py", "import tools.stars, tools.names\ntools.names.nice('a')", false},
		"a longer name":             {"tools/report.py", "import tools.stars\ntools.starship('a')", false},
		"a name of another module":  {"tools/report.py", "from sky import stars\nstars.shine()", false},
		"another branch's child":    {"tools/report.py", "from tools.names import stars\nstars('a')", false},
		"its name from elsewhere":   {"web/page.py", "from . import stars\nstars.stars('a')", false},
		"a package of others there": {"web/page.py", "import stars\nstars.shine()", false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := useOf(c.file, c.text, folder, ""); got != c.used {
				t.Errorf("used: %v", got)
			}
			if c.used && path.Dir(c.file) == "tools" && !addedCall(c.file, "print('a')", c.text, folder) {
				t.Error("not seen as a new use")
			}
		})
	}
	// Another branch of the same parent stays in use when this one is added beside it.
	card := []byte(`{"children":["names","stars"]}`)
	const before = "from tools import names\nprint(names.nice('a'))"
	if got := lost("tools/report.py", before, "from tools import names, stars\nprint(stars.stars(names.nice('a')))", folder, card, nil); got != "" {
		t.Error("lost: ", got)
	}
	if got := lost("tools/report.py", before, "from tools import stars\nprint(stars.stars('a'))", folder, card, nil); got != "tools/names" {
		t.Errorf("not seen that another use is gone: %q", got)
	}
}
