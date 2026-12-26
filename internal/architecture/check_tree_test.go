package architecture

import (
	"io/fs"
	"maps"
	"os"
	"strings"
	"testing"
)

func shopSnapshot(t *testing.T) map[string]TreeFile {
	t.Helper()
	shop := map[string]TreeFile{}
	dir := os.DirFS("testdata/shop")
	err := fs.WalkDir(dir, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(dir, p)
		shop[p] = TreeFile{Data: string(data)}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return shop
}

func TestCheckTree(t *testing.T) {
	h := New()
	shop := shopSnapshot(t)
	shop["go.mod"] = TreeFile{Data: "module shop\nreplace (\n example.org/client => ./src/accounts\n)\n"}
	shop["src/accounts/a.go"] = TreeFile{Data: "package accounts"}
	shop["src/accounts/a.py"] = TreeFile{}
	shop["src/orders/o.go"] = TreeFile{Data: "package orders"}
	shop["src/orders/o.py"] = TreeFile{}
	shop["src/orders/otp/code.go"] = TreeFile{Data: "package otp"}
	shop["src/orders/ok_test.go"] = TreeFile{Data: "package orders_test\nimport (\n _ \"shop/src/orders\"\n . \"shop/src/orders/otp\"\n)"}
	shop["tsconfig.json"] = TreeFile{Data: `{"compilerOptions":{"paths":{"@shop/*":["src/*"]}}}`}
	shop["package.json"] = TreeFile{Data: `{"imports":{"#two":{"default":"./src/orders/index.ts","other":"./src/accounts/index.ts"}}}`}
	shop["src/orders/x.ts"] = TreeFile{Data: "import 'example.org/client/api'"}
	if got := h.CheckTree("src", ".", nil, shop); len(got) != 0 {
		t.Fatal(got)
	}
	const head = "src/orders"
	check := func(file, data string, want ...string) {
		t.Helper()
		after := maps.Clone(shop)
		after[head+"/"+file] = TreeFile{Data: data}
		got := h.CheckTree("src", head, shop, after)
		if len(got) != len(want) {
			t.Errorf("%s got %+v, want %v", file, got, want)
			return
		}
		for i, f := range got {
			wrongPlace := want[i] == "Sideways" && (f.Father != "src" || f.Line < 1)
			if f.Existing || wrongPlace || f.File != head+"/"+file ||
				f.Unknown != (want[i] == "Could not check") || !strings.HasPrefix(f.Problem, want[i]) {
				t.Errorf("%s got %+v, want %v", file, got, want)
			}
		}
	}
	check("tag_test.go", "//go:build special\n\npackage orders_test\nimport (\n _ \"example.org/client\"\n . \"shop/src/accounts\"\n _ \"shop/src/missing\"\n)", "Sideways", "Sideways", "Could not check")
	check("o.py", "from ..accounts import a\nimport accounts.a\n__import__(name)\nsys.path.append(folder)", "Sideways", "Sideways", "Could not check", "Could not check")
	check("x.ts", "import '@shop/accounts'\nexport * from '../accounts'\nrequire('../accounts')\nimport('../accounts')\nimport('#two')\nimport(name)\nimport 'example.org/client2'", "Sideways", "Sideways", "Sideways", "Sideways", "Sideways", "Could not check", "External")
	check("x.vue", "<script src = '../accounts/index.ts'></script>", "Could not check", "Sideways")
	check("x.svelte", "<script>import '../accounts'</script>", "Could not check", "Sideways")
	check("otp/x.js", "require('../index')", "Upward")
	check("x.js", "import.meta.glob('./*.ts')", "Could not check")
	broken := maps.Clone(shop)
	broken["src/orders/node.json"] = TreeFile{Data: `{"address":"orders","address":"orders","does":"Takes orders.","children":["otp"]}`}
	got := h.CheckTree("src", head, shop, broken)
	if len(got) < 2 || got[0].File != "src/orders/index.ts" || !strings.HasPrefix(got[0].Problem, "Source") ||
		got[1].File != "src/orders/node.json" || !strings.HasPrefix(got[1].Problem, "Invalid") {
		t.Fatal(got)
	}
}

func TestCombinedTree(t *testing.T) {
	h := New()
	legacy := map[string]TreeFile{"a/old.js": {Data: "import '../b/x'"}, "b/x.js": {}}
	fixed := maps.Clone(legacy)
	fixed["a/old.js"] = TreeFile{Data: "import '../b/x'\nexport const ok = true"}
	seen := false
	for _, f := range h.CheckTree(".", "a", legacy, fixed) {
		if !f.Existing {
			t.Fatal(f)
		}
		if strings.HasPrefix(f.Problem, "Sideways") {
			seen = true
		}
	}
	if !seen {
		t.Fatal("old import disappeared")
	}
	before := shopSnapshot(t)
	for _, head := range []string{"src/accounts", "src/orders"} {
		edited := maps.Clone(before)
		edited[head+"/otp/code.ts"] = TreeFile{Data: "export const valid = (code: string) => code.length === 8"}
		if got := h.CheckTree("src", head+"/otp", before, edited); len(got) != 0 {
			t.Fatal(got)
		}
	}

	const file = "src/orders/index.ts"
	before[file] = TreeFile{Data: "import '../accounts'"}
	after := maps.Clone(before)
	after[file] = TreeFile{Data: "\nimport '../accounts'\nimport '../accounts'"}
	got := h.CheckTree("src", "src/orders", before, after)
	if len(got) != 2 || got[0].Existing || got[0].Line != 3 || !got[1].Existing || got[1].Line != 2 {
		t.Fatal(got)
	}
	after = maps.Clone(before)
	after["src/orders/moved.ts"] = after["src/accounts/index.ts"]
	delete(after, "src/accounts/index.ts")
	after["src/orders2.txt"] = TreeFile{}
	after["src/accounts/otp/code.ts"] = TreeFile{Data: before["src/accounts/otp/code.ts"].Data, Mode: 0755}
	after["src/orders/link"] = TreeFile{Mode: fs.ModeSymlink, Data: "../accounts"}
	after["src/orders/page.vue"] = TreeFile{Generated: []string{"src/orders/moved.ts", "src/accounts/otp/code.ts"}}
	after["src/start.js"] = TreeFile{Data: "import './orders/otp/code'"}
	got = h.CheckTree("src", "src/orders", before, after)
	for file, want := range map[string]string{
		"src/accounts/index.ts":    "Deleted outside",
		"src/accounts/otp/code.ts": "Changed outside",
		"src/orders2.txt":          "Changed outside",
		"src/orders/link":          "A link",
		"src/orders/page.vue":      "Sideways",
		"src/start.js":             "Import skips",
		"src/orders/index.ts":      "Could not check",
	} {
		found := false
		for _, f := range got {
			if f.File == file && !f.Existing && strings.HasPrefix(f.Problem, want) {
				found = true
			}
		}
		if !found {
			t.Errorf("missing %s in %+v", want, got)
		}
	}
	// Both branches pass alone. Together the alias now points sideways.
	base := shopSnapshot(t)
	orders := maps.Clone(base)
	orders[file] = TreeFile{Data: "import 'example.org/client'"}
	target := maps.Clone(base)
	target["tsconfig.json"] = TreeFile{Data: `{"compilerOptions":{"paths":{"example.org/client":["src/accounts"]}}}`}
	if got := h.CheckTree("src", "src/orders", base, orders); len(got) > 0 {
		t.Fatal(got)
	}
	if got := h.CheckTree("src", ".", base, target); len(got) > 0 {
		t.Fatal(got)
	}
	combined := maps.Clone(target)
	combined[file] = orders[file]
	if got := h.CheckTree("src", "src/orders", target, combined); len(got) != 1 || got[0].Existing || !strings.HasPrefix(got[0].Problem, "Sideways") {
		t.Fatal(got)
	}
}
