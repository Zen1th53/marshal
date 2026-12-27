package main

import (
	"slices"
	"testing"
)

func TestCheck(t *testing.T) {
	const onlyChildren = "; only a father imports, and only its own children"
	const bud = "internal/oak/bud/bud.go:3: "
	tests := map[string][]string{
		"clean":               nil,
		"testdata-is-no-node": nil,
		"another-module":      nil,

		"a-branch-imports-branch": {bud + "branch oak references branch elm (elm)"},

		"b-imports-father":       {bud + "oak/bud imports oak, its father" + onlyChildren},
		"b-imports-sibling":      {bud + "oak/bud imports oak/twig, its sibling" + onlyChildren},
		"b-imports-nephew":       {bud + "oak/bud imports oak/twig/leaf, not its direct child" + onlyChildren},
		"b-imports-grandchild":   {"internal/oak/oak.go:3: oak imports oak/twig/leaf, not its direct child" + onlyChildren},
		"b-imports-root":         {"internal/elm/elm.go:3: elm imports the root" + onlyChildren},
		"b-root-imports-leaf":    {"internal/marshal/root.go:3: the root may import only branch heads, not oak/bud"},
		"b-cmd-imports-head":     {"cmd/marshal/main.go:3: cmd/marshal may import only the root, not internal/oak"},
		"b-imports-outside-tree": {bud + "a node may not import extra, which is outside the tree"},
		"b-imports-testdata":     {bud + "import of example.com/tree/internal/oak/bud/testdata/seed: testdata is not checked, so nothing may import it"},

		"c-outside-tree":   {"internal/loose.go:1: this package is outside the tree: internal is not a node"},
		"c-helper-folder":  {"internal/elm/util/node.json:1: folder internal/elm/util is named as a shared helper"},
		"c-helper-package": {"internal/oak/bud/bud.go:1: package common is named as a shared helper"},

		"d-no-node": {
			"internal/oak/bud/bud.go:1: this package is outside the tree: internal/oak/bud is not a node",
			"internal/oak/bud/node.json:1: folder internal/oak/bud has no node.json",
		},
		"d-wrong-address":         {`internal/oak/bud/node.json:2: address "oak/blossom" differs from its folder, which is "oak/bud"`},
		"d-unlisted-folder":       {`internal/oak/node.json:4: folder "bud" exists but is not listed in "children"`},
		"d-listed-without-folder": {`internal/oak/node.json:4: child "root" is listed but has no folder`},

		"e-unlisted-import": {bud + `third-party import example.org/listed is not listed under "imports" in internal/oak/node.json`},
	}
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			problems, err := check("testdata/" + name)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, p := range problems {
				got = append(got, p.String())
			}
			if !slices.Equal(got, want) {
				t.Errorf("got  %q\nwant %q", got, want)
			}
		})
	}
}
