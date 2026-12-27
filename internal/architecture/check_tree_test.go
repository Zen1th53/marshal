package architecture

import (
	"io/fs"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture/guard"
)

// disk reads a folder as the check sees a commit.
func disk(t *testing.T, folder string) map[string]treeFile {
	t.Helper()
	out := map[string]treeFile{}
	at := os.DirFS(folder)
	if err := fs.WalkDir(at, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(at, p)
		out[p] = text(string(data))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func text(data string) treeFile { return treeFile{id: data, data: data} }

// with is a snapshot after some files were written.
func with(all map[string]treeFile, file, data string, more ...string) map[string]treeFile {
	out := maps.Clone(all)
	out[file] = text(data)
	for i := 0; i < len(more); i += 2 {
		out[more[i]] = text(more[i+1])
	}
	return out
}

func check(root, reserved string, before, after map[string]treeFile) TreeCheck {
	return checkTree(TreeState{Folder: root}, reserved, before, after, after)
}

func clean(t *testing.T, c TreeCheck) {
	t.Helper()
	if c.NeedsRepair() || c.Unclear || c.First != "" {
		t.Errorf("unexpected finding: %+v", c)
	}
}

func finding(t *testing.T, c TreeCheck, first string) {
	t.Helper()
	if !c.NeedsRepair() || c.First != first {
		t.Errorf("got %q, want %q (%+v)", c.First, first, c.Findings)
	}
}

func TestSidewaysHasFindings(t *testing.T) {
	shop := disk(t, "testdata/shop")
	clean(t, check("src", ".", nil, shop))

	// orders/otp may not use accounts/otp, and the father who may is named.
	finding(t, check("src", "src/orders/otp", shop, with(shop, "src/orders/otp/code.ts", "import {valid} from '../../accounts/otp/code'\n")),
		"src/orders/otp/code.ts, line 1: orders/otp points sideways to accounts/otp. Only accounts may use accounts/otp. Write what orders/otp needs in orders/otp.")
	finding(t, check("src", "src/orders", shop, with(shop, "src/orders/otp/code.ts", "import '../index'\n")),
		"src/orders/otp/code.ts, line 1: orders/otp points up to orders. A branch never uses what stands above it. Write what it needs in orders/otp.")
	finding(t, check("src", ".", shop, with(shop, "src/main.ts", "import './orders/otp/code'\n")),
		"src/main.ts, line 1: the root reaches past its own children to orders/otp. Only orders may use orders/otp.")
	finding(t, check("src", "src/orders", shop, with(shop, "src/orders/index.ts", "import 'left-pad'\n")),
		"src/orders/index.ts, line 1: The card of orders does not list the package left-pad.")

	// The two copies of the code can change by themselves.
	for _, head := range []string{"src/accounts/otp", "src/orders/otp"} {
		clean(t, check("src", head, shop, with(shop, head+"/code.ts", "export const valid = () => true\n")))
	}
}

func TestOutsideHasFindings(t *testing.T) {
	shop := disk(t, "testdata/shop")
	const beside = ", but it lies outside orders, the branch of this work."
	finding(t, check("src", "src/orders", shop, with(shop, "src/accounts/index.ts", "export {}\n")), "src/accounts/index.ts: This file was changed"+beside)
	finding(t, check("src", "src/orders", shop, with(shop, "src/orders2.txt", "")), "src/orders2.txt: This file was added"+beside)
	gone := with(shop, "src/orders/moved.ts", "export {}\n")
	delete(gone, "src/accounts/otp/code.ts")
	finding(t, check("src", "src/orders", shop, gone), "src/accounts/otp/code.ts: This file was deleted"+beside)
	mode := maps.Clone(shop)
	mode["src/accounts/index.ts"] = treeFile{id: shop["src/accounts/index.ts"].id, data: shop["src/accounts/index.ts"].data, mode: 0o111}
	finding(t, check("src", "src/orders", shop, mode), "src/accounts/index.ts: This file was changed"+beside)
	// Also private files and the folders of tools count.
	finding(t, check("src", "src/orders", shop, with(shop, ".env", "A=1")), ".env: This file was added"+beside)

	// Agreed changes that were added when the work was joined are no trespass, but
	// they have to fit the tree too.
	worked := with(shop, "src/orders/index.ts", "export const n = 1\n")
	clean(t, checkTree(TreeState{Folder: "src"}, "src/orders", shop, worked, with(worked, "src/main.ts", "import './orders'\n")))
	if c := checkTree(TreeState{Folder: "src"}, "src/orders", shop, worked, with(worked, "src/accounts/index.ts", "import '../orders'\n")); !c.NeedsRepair() {
		t.Error("a sideways import came in with the joining")
	}
}

func TestCards(t *testing.T) {
	shop := disk(t, "testdata/shop")
	for want, card := range map[string]string{
		"has address twice.": `{"address":"orders","address":"orders","does":"Takes orders.","children":["otp"]}`,
		"gives the address \"order\" instead of \"orders\".": `{"address":"order","does":"Takes orders.","children":["otp"]}`,
		"does not name its child otp.":                       `{"address":"orders","does":"Takes orders.","children":[]}`,
		"names pay, which is no folder in it.":               `{"address":"orders","does":"Takes orders.","children":["otp","pay"]}`,
		"has the unknown field owner.":                       `{"address":"orders","does":"Takes orders.","children":["otp"],"owner":"me"}`,
	} {
		finding(t, check("src", "src/orders", shop, with(shop, "src/orders/node.json", card)), "src/orders/node.json: The card of orders "+want)
	}
	finding(t, check("src", "src/orders", shop, with(shop, "src/orders/pay/pay.ts", "export {}\n")), "src/orders/node.json: The card of orders does not name its child pay.")
	finding(t, check("src", "src/orders/otp", shop, with(shop, "src/orders/otp/node.json", `{"address":"orders/otp","does":"Checks codes.","children":[],"imports":["x"]}`)),
		"src/orders/otp/node.json: Only the card at the top of a branch lists packages: that of orders.")
	bare := maps.Clone(shop)
	delete(bare, "src/node.json")
	if c := check("src", ".", shop, bare); !c.NeedsRepair() || !strings.Contains(c.First, "The card of the root is gone.") {
		t.Errorf("the rules went away with a card: %+v", c)
	}
	link := maps.Clone(shop)
	link["src/orders/link"] = treeFile{id: "../accounts", mode: fs.ModeSymlink}
	if c := check("src", "src/orders", shop, link); !c.NeedsRepair() || !strings.Contains(c.First, "This is a link.") || !strings.Contains(c.Findings[0].Instead, "file itself") {
		t.Errorf("%+v", c)
	}
	// The settings of tools lie above the root, and the root may use packages too.
	clean(t, check("src", ".", shop, with(shop, "vite.config.ts", "import 'vite'\n", "index.html", "<p>",
		"src/node.json", `{"address":"","does":"Runs the shop.","children":["accounts","orders"],"imports":["vue","vite"]}`, "src/main.ts", "import 'vue'\nimport './orders'\n")))
}

func TestLanguages(t *testing.T) {
	shop := with(disk(t, "testdata/shop"), "go.mod", "module shop\nreplace (\n example.org/client => ./src/accounts\n)\n",
		"src/accounts/a.go", "package accounts", "src/accounts/a.py", "", "src/orders/o.go", "package orders", "src/orders/o.py", "", "src/orders/otp/code.go", "package otp",
		"tsconfig.json", `{"compilerOptions":{"paths":{"@shop/*":["src/*"]}}}`,
		"package.json", `{"imports":{"#two":{"default":"./src/orders/index.ts","other":"./src/accounts/index.ts"}}}`)
	clean(t, check("src", ".", nil, shop))
	// The library of Go itself needs neither a card nor a Go installation.
	clean(t, check("src", "src/orders", shop, with(shop, "src/orders/ok_test.go", "package orders_test\nimport (\n \"net/http\"\n _ \"shop/src/orders\"\n . \"shop/src/orders/otp\"\n)")))
	for _, tc := range []struct {
		file, data        string
		sideways, unknown int
	}{
		{"tag_test.go", "//go:build special\n\npackage orders_test\nimport (\n _ \"example.org/client\"\n . \"shop/src/accounts\"\n _ \"shop/src/missing\"\n)", 2, 1},
		{"o.py", "from ..accounts import a\nimport accounts.a\n__import__(name)\nsys.path.append(folder)", 2, 2},
		{"x.ts", "import '@shop/accounts'\nexport * from '../accounts'\nrequire('../accounts')\nimport('../accounts')\nimport('#two')\nimport(name)", 5, 1},
		{"x.vue", "<script src = '../accounts/index.ts'></script>", 1, 0},
		{"x.svelte", "<script>import '../accounts'</script>", 1, 0},
		{"x.js", "import.meta.glob('./*.ts')", 0, 1},
	} {
		c := check("src", "src/orders", shop, with(shop, "src/orders/"+tc.file, tc.data))
		sideways, unknown := 0, 0
		for _, f := range c.Findings {
			if f.Unknown {
				unknown++
			} else if f.To == "src/accounts" && f.Father == "src" && f.Line > 0 && strings.Contains(f.Text, "sideways") {
				sideways++
			}
		}
		if sideways != tc.sideways || unknown != tc.unknown || c.NeedsRepair() != (sideways > 0) || c.Unclear != (sideways == 0 && unknown > 0) {
			t.Errorf("%s: %+v", tc.file, c)
		}
	}
	// What nobody can mend is said and stops nothing.
	c := check("src", "src/orders", shop, with(shop, "src/orders/page.vue", "<template><Price/></template>", "src/orders/old.php", "<?php"))
	clean(t, c)
	if len(c.Limits) != 2 || !strings.Contains(c.Limits[0], ".php") || !strings.Contains(c.Limits[1], "Vue") {
		t.Error(c.Limits)
	}
}

func TestOldBreaksStay(t *testing.T) {
	old := map[string]treeFile{"a/old.js": text("import '../b/x'"), "b/x.js": text(""), "old.php": text("<?php")}
	// A repair in old code: no card, no list of packages, a new file beside the others.
	c := check(".", "a", old, with(old, "a/old.js", "import 'react'\nimport '../b/x'\nimport './new'", "a/new.js", ""))
	clean(t, c)
	if len(c.Findings) != 1 || !c.Findings[0].Existing || c.Findings[0].Line != 2 {
		t.Error(c.Findings)
	}
	finding(t, check(".", "b", old, with(old, "b/x.js", "import '../a/old'")), "b/x.js, line 1: b points sideways to a. Only the root may use a. Write what b needs in b.")
	// The same wrong import once more is a new one.
	if c := check(".", "a", old, with(old, "a/old.js", "import '../b/x'\nimport '../b/x'")); !c.NeedsRepair() || len(c.Findings) != 2 || c.Findings[0].Line != 2 {
		t.Error(c)
	}
	// Two changes that are right alone and wrong together.
	shop := disk(t, "testdata/shop")
	alias := with(shop, "tsconfig.json", `{"compilerOptions":{"paths":{"example.org/client":["src/accounts"]}}}`)
	use := with(shop, "src/orders/index.ts", "import 'example.org/client'")
	clean(t, check("src", ".", shop, alias))
	clean(t, check("src", "src/orders", shop, use))
	if c := check("src", "src/orders", alias, with(alias, "src/orders/index.ts", "import 'example.org/client'")); !c.NeedsRepair() {
		t.Error(c)
	}
}

func TestConnectOldFolder(t *testing.T) {
	for _, tc := range []struct{ address, file, card string }{
		{"screens/refunds", "screens/node.json", `{"address":"screens","does":"Shows the shop.","children":["refunds"]}`},
		{"refunds", "node.json", `{"does":"Is the shop.","children":["refunds"]}`},
	} {
		t.Run(tc.address, func(t *testing.T) {
			ctx := t.Context()
			p := holding(t, map[string]string{"screens/ui.js": "import '../lists/items.js'", "lists/items.js": "import '../screens/ui.js'"})
			finished(t, p.StudyWith(ctx, Worker{}))
			state, _, err := p.ChooseTree(ctx, "Grow new features as new branches")
			if err != nil {
				t.Fatal(err)
			}
			must(p.GrowBranch(ctx, TreeBranch{Address: tc.address, Does: "Returns payments."}))
			base := disk(t, p.folder)
			worker := with(base, tc.address+"/refunds.js", "export function refund() {}")
			joined := with(worker, tc.file, tc.card)
			for _, word := range []string{"node.json", "address", "does", "children", "imports"} {
				if !strings.Contains(state.Rule, word) {
					t.Errorf("missing %s in %s", word, state.Rule)
				}
			}
			firstNew := func(before, worked, after map[string]treeFile) string {
				for _, f := range guard.Check(state.Folder, tc.address, snapshot(before), snapshot(worked), snapshot(after), true) {
					if !f.Existing {
						return f.File + " " + f.Text
					}
				}
				return ""
			}
			if problem := firstNew(base, worker, joined); problem != "" {
				t.Error(problem)
			}
			if problem := firstNew(joined, joined, joined); problem != "" {
				t.Error(problem)
			}
			if firstNew(base, worker, with(joined, tc.file, "{}")) == "" {
				t.Error("accepted an empty card")
			}
			if tc.file == "node.json" && firstNew(base, worker, with(joined, "extra/code.js", "export {}")) == "" {
				t.Error("accepted a new folder without a card")
			}
			if tc.file == "screens/node.json" && !check(".", ".", base, joined).NeedsRepair() {
				t.Error("accepted a nested imports field outside a growing project")
			}
		})
	}
}

func TestNamedFilesOnlyExtendScope(t *testing.T) {
	shop := disk(t, "testdata/shop")
	const file = "src/accounts/index.ts"
	after := with(shop, file, "import '../orders'\n", "src/accounts/index.ts.bak", "copy")
	before, now := snapshot(shop), snapshot(after)
	got := guard.Check("src", "src/orders", before, now, now, false, file)
	if len(got) != 2 || got[0].Kind != guard.Sideways || got[0].File != file || got[1].Kind != guard.Outside || got[1].File != file+".bak" {
		t.Fatal(got)
	}
}

func TestConnectExistingFolderWithoutCards(t *testing.T) {
	base := map[string]treeFile{"main.js": text(""), "screens/ui.js": text("")}
	worker := with(base, "screens/ui.js", "export function show() {}")
	joined := with(worker, "main.js", "import {show} from './screens/ui.js'; show()")
	if got := guard.Check(".", "screens", snapshot(base), snapshot(worker), snapshot(joined), true); len(got) != 0 {
		t.Fatal(got)
	}
}
