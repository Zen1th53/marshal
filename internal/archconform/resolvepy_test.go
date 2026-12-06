package archconform

import (
	"fmt"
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

// importlib.import_module and __import__ with a literal name are import
// sites; a computed name is a counted unknown, never dropped.
func TestPythonImportCalls(t *testing.T) {
	files := map[string]string{
		"app/__init__.py":         "",
		"app/plugins/__init__.py": "",
		"app/plugins/one.py":      "",
		"app/plugins/two.py":      "",
		"app/run.py": "import importlib\n" +
			"def import_module(name):\n    pass\n" +
			"m = importlib.import_module('app.plugins.one')\n" +
			"n = __import__(\"app.plugins\")\n" +
			"o = importlib.import_module(\n    'app.plugins.two',\n)\n" +
			"p = importlib.import_module('.one', 'app.plugins')\n" +
			"q = importlib.import_module(name)\n" +
			"r = importlib.import_module('app.' + name)\n" +
			"s = importlib.import_module('.two', __package__)\n" +
			"t = importlib.import_module('json')\n" +
			"# importlib.import_module('app.nothing')\n" +
			"u = 'import_module(\"app.nothing\")'\n",
	}
	want := ".two=?dynamic_import app.plugins.one=app/plugins/one.py app.plugins.one=app/plugins/one.py app.plugins.two=app/plugins/two.py app.plugins=app/plugins/__init__.py import_module('app.' + name)=?dynamic_import import_module(name)=?dynamic_import importlib=ext json=ext"
	if got := pySites(t, files, "app/run.py"); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// A file Python cannot tokenize gives no edge and is reported unparsed.
func TestPythonInvalidNumberLiteral(t *testing.T) {
	for text, bad := range map[string]bool{
		"import os\n1syntax_error\n":    true,
		"import os\nx = 1.real\n":       true,
		"import os\nx = 0x1fz\n":        true,
		"import os\nx = 1if y else 2\n": false,
		"import os\nx = [1e5, 0x1F, 1_000j, .5, 1.e-3, 0b10, 0o7, x1, a.b2]\n": false,
		"import os\nx = '1abc'  # 2def\n":                                      false,
	} {
		x, err := Extract(memoryTree(map[string]string{"a.py": text}), ExtractOptions{})
		if err != nil {
			t.Fatal(err)
		}
		f := x.Files["a.py"]
		if got := f.Problem != nil; got != bad {
			t.Errorf("%q: unparsed = %v, want %v", text, got, bad)
		}
		if bad && len(f.Imports) != 0 {
			t.Errorf("%q: an unparsed file gave imports %v", text, f.Imports)
		}
	}
}

// A backslash continues an import statement on the next line; the line
// numbers of later statements do not move.
func TestPythonBackslashContinuation(t *testing.T) {
	files := map[string]string{
		"pkg/__init__.py": "",
		"pkg/a.py":        "",
		"pkg/b.py":        "",
		"pkg/c.py":        "",
		"main.py":         "from pkg import a, \\\n    b\nimport pkg.a, \\\r\n  pkg.c\nimport importlib\nx = importlib.import_module('pkg.b')\n",
	}
	x, err := Extract(memoryTree(files), ExtractOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, i := range x.Files["main.py"].Imports {
		got = append(got, fmt.Sprintf("%d:%s=%s", i.Line, i.Spec, i.Target+i.Unknown))
	}
	want := "1:pkg.a=pkg/a.py 1:pkg.b=pkg/b.py 3:pkg.a=pkg/a.py 3:pkg.c=pkg/c.py 5:importlib= 6:pkg.b=pkg/b.py"
	if g := strings.Join(got, " "); g != want {
		t.Fatalf("got  %s\nwant %s", g, want)
	}
}

// Directories the root packaging metadata names, and lib/, are roots too.
func TestPythonDeclaredRoots(t *testing.T) {
	files := map[string]string{
		"pyproject.toml":         "[tool.setuptools.packages.find]\nwhere = [\"python\"]\n",
		"python/pkg2/m.py":       "",
		"lib/libpkg/__init__.py": "",
		"app.py":                 "import pkg2.m\nimport libpkg\n",
	}
	if got, want := pySites(t, files, "app.py"), "libpkg=lib/libpkg/__init__.py pkg2.m=python/pkg2/m.py"; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
