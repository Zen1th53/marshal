package archconform

import (
	"testing"
)

func TestGoReviewModuleSelection(t *testing.T) {
	const root = "module example.org/app\n\ngo 1.26\n"
	const dep = "module example.org/dep\n\ngo 1.26\n"
	const require = "\nrequire example.org/dep v1.0.0\n"
	for _, tc := range []struct {
		name, directives, work, aMod, edge string
		unknown                            bool
	}{
		{name: "unselected nested module", aMod: dep, unknown: true},
		{name: "version-specific replace", directives: require + "\nreplace (\nexample.org/dep v1.0.0 => ./a\nexample.org/dep v1.1.0 => ./b\n)\n", aMod: dep, edge: "main.go: app -> a"},
		{name: "workspace override", directives: require + "\nreplace example.org/dep => ./a\n", work: "go 1.26\n\nuse .\n\nreplace example.org/dep => ./b\n", aMod: dep, edge: "main.go: app -> b"},
		{name: "local replacement declares another path", directives: require + "\nreplace example.org/dep => ./a\n", aMod: "module example.org/other\n\ngo 1.26\n", edge: "main.go: app -> a"},
		{name: "workspace wildcard overrides exact replacement", directives: require + "\nreplace example.org/dep v1.0.0 => ./a\n", work: "go 1.26\n\nuse .\n\nreplace example.org/dep => ./b\n", aMod: dep, edge: "main.go: app -> b"},
		{name: "workspace replacement for another version", directives: require + "\nreplace example.org/dep v1.0.0 => ./a\n", work: "go 1.26\n\nuse .\n\nreplace example.org/dep v1.1.0 => ./b\n", aMod: dep, edge: "main.go: app -> a"},
		{name: "only replacement is for another version", directives: require + "\nreplace example.org/dep v1.1.0 => ./b\n", aMod: dep, unknown: true},
		{name: "version-specific replacement beats wildcard", directives: require + "\nreplace example.org/dep v1.0.0 => ./a\nreplace example.org/dep => ./b\n", aMod: dep, edge: "main.go: app -> a"},
		{name: "conflicting duplicate replacements", directives: require + "\nreplace example.org/dep v1.0.0 => ./a\nreplace example.org/dep v1.0.0 => ./b\n", aMod: dep, unknown: true},
		{name: "identical duplicate replacements", directives: require + "\nreplace example.org/dep => ./a\nreplace example.org/dep => ./a\n", aMod: dep, edge: "main.go: app -> a"},
		{name: "module mode can add a requirement", directives: "\nreplace example.org/dep => ./a\nreplace example.org/dep v1.1.0 => ./b\n", aMod: dep, edge: "main.go: app -> b"},
		{name: "workspace mode cannot add a requirement", work: "go 1.26\n\nuse .\n\nreplace example.org/dep => ./b\n", aMod: dep, unknown: true},
		{name: "outside replacement", directives: require + "\nreplace example.org/dep => ../outside\n", aMod: dep, unknown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"go.mod":   root + tc.directives,
				"main.go":  "package main\nimport _ \"example.org/dep\"\nfunc main() {}\n",
				"a/go.mod": tc.aMod,
				"a/a.go":   "package dep\n",
				"b/go.mod": dep,
				"b/b.go":   "package dep\n",
			}
			if tc.work != "" {
				files["go.work"] = tc.work
			}
			r := exactReport(t, compiled(part("app", "*"), part("a", "a"), part("b", "b")), files)
			wantUnknown := 0
			if tc.unknown {
				wantUnknown = 1
			}
			if edgeList(r) != tc.edge || len(r.Unknown) != wantUnknown || tc.unknown && r.Status != Partial {
				t.Fatalf("status %s, edges %q, unknowns %q", r.Status, edgeList(r), unknownList(r))
			}
		})
	}
}
