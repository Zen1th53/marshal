package archconform

import (
	"sort"
	"strings"
	"testing"
)

// pySites lists a file's import sites as "spec=target", "spec=pkg:dir",
// "spec=?reason" or "spec=ext".
func pySites(t *testing.T, files map[string]string, file string) string {
	t.Helper()
	x, err := Extract(memoryTree(files), ExtractOptions{})
	if err != nil {
		t.Fatal(err)
	}
	facts := x.Files[file]
	if facts == nil {
		t.Fatalf("%s not extracted", file)
	}
	var out []string
	for _, i := range facts.Imports {
		v := i.Spec + "="
		switch {
		case i.Target != "":
			v += i.Target
		case i.Package != "":
			v += "pkg:" + i.Package
		case i.Unknown != "":
			v += "?" + i.Unknown
		case i.External:
			v += "ext"
		}
		out = append(out, v)
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// Absolute imports resolve along the file's search path: its base
// directory, the repository root, src/, and every distribution root; the
// first root that holds the top-level name decides.
func TestPythonSearchPath(t *testing.T) {
	files := map[string]string{
		"src/pkg/__init__.py":                   "",
		"src/pkg/a.py":                          "",
		"packages/dist-one/pyproject.toml":      "[project]\nname = 'one'\n",
		"packages/dist-one/distpkg/__init__.py": "",
		"packages/dist-one/distpkg/x.py":        "",
		"packages/dist-two/pyproject.toml":      "",
		"packages/dist-two/src/two/__init__.py": "",
		"scripts/helper.py":                     "",
		"scripts/tool.py":                       "import helper\nimport pkg.a\nfrom distpkg import x\nimport two\nimport pkg.missing\nimport os\n",
		"tests/__init__.py":                     "",
		"tests/test_a.py":                       "import helper\nfrom pkg import a, name\n",
	}
	if got, want := pySites(t, files, "scripts/tool.py"), "distpkg.x=packages/dist-one/distpkg/x.py helper=scripts/helper.py os=ext pkg.a=src/pkg/a.py pkg.missing=?missing_target two=packages/dist-two/src/two/__init__.py"; got != want {
		t.Fatalf("scripts/tool.py:\n got %s\nwant %s", got, want)
	}
	// tests/ is a package: its base directory is the root, where helper
	// is not.
	if got, want := pySites(t, files, "tests/test_a.py"), "helper=ext pkg.a=src/pkg/a.py pkg=src/pkg/__init__.py"; got != want {
		t.Fatalf("tests/test_a.py:\n got %s\nwant %s", got, want)
	}
}

// The first root holding the top-level name wins even when the full name
// is only under a later root.
func TestPythonFirstRootDecides(t *testing.T) {
	files := map[string]string{
		"tools/run.py":       "import shared.util\n",
		"tools/shared.py":    "",
		"shared/__init__.py": "",
		"shared/util.py":     "",
	}
	if got, want := pySites(t, files, "tools/run.py"), "shared.util=?missing_target"; got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}
