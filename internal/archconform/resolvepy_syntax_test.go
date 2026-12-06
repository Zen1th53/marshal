package archconform

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPythonContinuedDottedImport(t *testing.T) {
	assertPythonSites(t, map[string]string{"pkg/__init__.py": "", "pkg/sub.py": "", "main.py": "import pkg.\\\n    sub"}, "main.py", "pkg.sub=pkg/sub.py")
}

func TestPythonFStringQuoteReuse(t *testing.T) {
	files := map[string]string{"pkg.py": "", "app.py": "import pkg\nmsg = f\"rank: {d[\"1st\"]}\""}
	assertPythonSites(t, files, "app.py", "pkg=pkg.py")
	files["app.py"] = "import importlib\nmsg = f\"{importlib.import_module('pkg')}\""
	assertPythonSites(t, files, "app.py", "importlib=ext pkg=pkg.py")
}

func TestPythonContinuedDottedFrom(t *testing.T) {
	assertPythonSites(t, map[string]string{"pkg/__init__.py": "", "pkg/sub.py": "", "main.py": "from pkg.\\\n    sub import x"}, "main.py", "pkg.sub=pkg/sub.py")
}

func TestPythonFromScannerSpacing(t *testing.T) {
	assertPythonSites(t, map[string]string{"pkg/__init__.py": "", "pkg/a.py": "", "pkg/main.py": "from .import a"}, "pkg/main.py", ".a=pkg/a.py")
	assertPythonSites(t, map[string]string{"pkg/__init__.py": "", "pkg/pkg/a.py": "", "pkg/main.py": "from.pkg import a"}, "pkg/main.py", ".pkg.a=pkg/pkg/a.py")
	assertPythonSites(t, map[string]string{"pkg/__init__.py": "", "pkg/a.py": "", "main.py": "from pkg import (\r\n a\r\n as x)"}, "main.py", "pkg.a=pkg/a.py")
}

func TestPythonCRLFEscapedString(t *testing.T) {
	files := map[string]string{"pkg.py": "", "app.py": "s = 'start\\\r\nimport ghost\\\r\n'\r\nimport pkg\r\n"}
	assertPythonSites(t, files, "app.py", "pkg=pkg.py")
}

func TestPythonNestedImportCallsBounded(t *testing.T) {
	for _, size := range []int{128 << 10, 512 << 10} {
		for _, closed := range []bool{false, true} {
			n := size / len("import_module()")
			source := "from importlib import import_module\n" + strings.Repeat("import_module(", n)
			if closed {
				source += "x" + strings.Repeat(")", n)
			}
			tree := memoryTree(map[string]string{"app.py": source})
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			x, err := Extract(tree, ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			runtime.ReadMemStats(&after)
			used, elapsed := after.TotalAlloc-before.TotalAlloc, time.Since(start)
			if used > uint64(size*96) || elapsed > time.Second {
				t.Fatalf("size %d closed=%v: allocated %d bytes in %s", size, closed, used, elapsed)
			}
			t.Logf("size %d closed=%v: allocated %d bytes in %s", size, closed, used, elapsed)
			f := x.Files["app.py"]
			if f.Problem == nil || len(f.Imports) != 0 {
				t.Fatalf("size %d closed=%v: problem=%v, imports=%d", size, closed, f.Problem, len(f.Imports))
			}
		}
	}
}

func TestPythonValidNestedImportCallsBounded(t *testing.T) {
	const depth = 120
	for _, size := range []int{128 << 10, 512 << 10} {
		source := "from importlib import import_module\n" + strings.Repeat("import_module(", depth) +
			"'" + strings.Repeat("x", size) + "' + suffix" + strings.Repeat(")", depth)
		tree := memoryTree(map[string]string{"app.py": source})
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		start := time.Now()
		x, err := Extract(tree, ExtractOptions{})
		if err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		used, elapsed := after.TotalAlloc-before.TotalAlloc, time.Since(start)
		if used > uint64(size*96) || elapsed > time.Second {
			t.Fatalf("size %d: allocated %d bytes in %s", size, used, elapsed)
		}
		f := x.Files["app.py"]
		if f.Problem != nil || len(f.Imports) != depth+1 {
			t.Fatalf("size %d: problem=%v, imports=%d", size, f.Problem, len(f.Imports))
		}
		for _, site := range f.Imports[1:] {
			if site.Line != 2 || site.Unknown != ReasonDynamicImport {
				t.Fatalf("size %d: site=%+v", size, site)
			}
		}
		t.Logf("size %d: allocated %d bytes in %s", size, used, elapsed)
	}
}

func TestPythonNumberKeywordBoundary(t *testing.T) {
	for _, code := range []string{"1invalid = 2", "1order", "1.is_integer()", "1format", "match x:\n    case 1as y:\n        pass"} {
		assertPythonUnparsed(t, "import pkg\n"+code)
	}
	assertPythonSites(t, map[string]string{"pkg.py": "", "a.py": "import pkg\nmatch x:\n    case 1 as y:\n        pass\nx = 1 if y else 2\nx = 1 if y else 2 if 0else 3"}, "a.py", "pkg=pkg.py")
}

func assertPythonUnparsed(t *testing.T, source string) {
	t.Helper()
	x, err := Extract(memoryTree(map[string]string{"pkg.py": "", "bad.py": source}), ExtractOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f := x.Files["bad.py"]
	if f.Problem == nil || f.Problem.Kind != KindUnparsed || len(f.Imports) != 0 {
		t.Errorf("%q: problem=%v imports=%+v", source, f.Problem, f.Imports)
	}
}

func TestPythonUnbalancedSource(t *testing.T) {
	for _, code := range []string{"x = (1 + 2", "x = [1)", "s = 'unterminated", "s = '''unterminated", "x = 01", "x = 1_", "x = 0x", "x = 1__2", "import", "x = if False"} {
		assertPythonUnparsed(t, "import pkg\n"+code)
	}
}

func TestPythonTypeParameterDefault(t *testing.T) {
	files := map[string]string{"pkg.py": "", "app.py": "import pkg\nclass Example[T = int]:\n    pass\n"}
	assertPythonSites(t, files, "app.py", "pkg=pkg.py")
}
