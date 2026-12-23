package archconform

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/testutil/racedetector"
)

func assertPythonSites(t *testing.T, files map[string]string, file, want string) {
	t.Helper()
	if got := pySites(t, files, file); got != want {
		t.Errorf("%s: got %q, want %q", file, got, want)
	}
}

func TestPythonNamespaceSearch(t *testing.T) {
	t.Run("data", func(t *testing.T) {
		assertPythonSites(t, map[string]string{"json/schema.json": "", "app.py": "import json"}, "app.py", "json=ext")
		assertPythonSites(t, map[string]string{"config/prod.yaml": "", "src/config/__init__.py": "", "src/config/settings.py": "", "app.py": "import config.settings"}, "app.py", "config.settings=src/config/settings.py")
	})
	t.Run("other distributions", func(t *testing.T) {
		files := map[string]string{"packages/a/pyproject.toml": "", "packages/a/ns/foo.py": "", "packages/b/pyproject.toml": "", "packages/b/ns/bar.py": "", "app.py": "from ns import bar\nimport ns.bar"}
		assertPythonSites(t, files, "app.py", "ns.bar=?py_import_path ns=?py_import_path")
	})
	t.Run("declared portions", func(t *testing.T) {
		files := map[string]string{"pyproject.toml": "[tool.setuptools.packages.find]\nwhere = ['a', 'b']", "a/ns/foo.py": "", "b/ns/bar.py": "", "app.py": "from ns import bar\nimport ns.bar"}
		assertPythonSites(t, files, "app.py", "ns.bar=b/ns/bar.py ns.bar=b/ns/bar.py")
	})
	t.Run("regular overrides namespace", func(t *testing.T) {
		files := map[string]string{"shared/a.py": "", "src/shared/__init__.py": "", "src/shared/b.py": "", "app.py": "import shared.b\nimport shared.a"}
		assertPythonSites(t, files, "app.py", "shared.a=?missing_target shared.b=src/shared/b.py")
	})
}

func TestPythonNamespaceSibling(t *testing.T) {
	assertPythonSites(t, map[string]string{"src/myns/sub/a.py": "import logging", "src/myns/sub/logging.py": ""}, "src/myns/sub/a.py", "logging=ext")
}

func TestPythonProjectIsolation(t *testing.T) {
	assertPythonSites(t, map[string]string{"tests/fixtures/sample/pyproject.toml": "", "tests/fixtures/sample/requests.py": "", "app.py": "import requests"}, "app.py", "requests=?py_import_path")
	files := map[string]string{"services/svc-a/pyproject.toml": "", "services/svc-a/src/core/__init__.py": "", "services/svc-a/src/core/db.py": "", "services/svc-b/pyproject.toml": "", "services/svc-b/src/core/__init__.py": "", "services/svc-b/src/core/db.py": "", "services/svc-b/tests/__init__.py": "", "services/svc-b/tests/test_db.py": "import core.db"}
	assertPythonSites(t, files, "services/svc-b/tests/test_db.py", "core.db=services/svc-b/src/core/db.py")
}

func TestPythonRuntimeIgnoresStubs(t *testing.T) {
	assertPythonSites(t, map[string]string{"foo.pyi": "", "src/foo.py": "", "app.py": "import foo"}, "app.py", "foo=src/foo.py")
	assertPythonSites(t, map[string]string{"foo.pyi": "", "app.py": "import foo"}, "app.py", "foo=?py_import_path")
}

func TestPythonMetadataIgnoresUnrelatedKeys(t *testing.T) {
	assertPythonSites(t, map[string]string{"pyproject.toml": "# where = [\"old\"]", "old/requests.py": "", "app.py": "import requests"}, "app.py", "requests=?py_import_path")
	assertPythonSites(t, map[string]string{"setup.cfg": "[unrelated]\n= old", "old/requests.py": "", "app.py": "import requests"}, "app.py", "requests=?py_import_path")
	assertPythonSites(t, map[string]string{"setup.py": "s = '''package_dir = {'': 'old'}'''", "old/requests.py": "", "app.py": "import requests"}, "app.py", "requests=?py_import_path")
}

func TestPythonRelativeBoundary(t *testing.T) {
	files := map[string]string{"other.py": "", "pkg/__init__.py": "", "pkg/a.py": "from .. import other", "main.py": "from . import other"}
	assertPythonSites(t, files, "pkg/a.py", "..=?missing_target")
	assertPythonSites(t, files, "main.py", ".=?missing_target")
	assertPythonSites(t, map[string]string{"src/pkg/__init__.py": "", "src/other.py": "", "src/pkg/a.py": "from .. import other"}, "src/pkg/a.py", "..=?missing_target")
}

func TestPythonPackageBeforeModule(t *testing.T) {
	assertPythonSites(t, map[string]string{"foo.py": "", "foo/__init__.py": "", "app.py": "import foo"}, "app.py", "foo=foo/__init__.py")
}

func TestPythonFromlistPackageAttribute(t *testing.T) {
	files := map[string]string{
		"pkg/__init__.py": "sub = 42\n",
		"pkg/sub.py":      "",
		"app.py":          "from pkg import sub\n__import__('pkg', fromlist=['sub'])\nimport pkg.sub",
	}
	assertPythonSites(t, files, "app.py", "pkg.sub=?py_package_attribute pkg.sub=?py_package_attribute pkg.sub=pkg/sub.py")

	files["pkg/__init__.py"] = "class Config:\n    def __getattr__(self, name): pass\nfrom . import sub\n"
	assertPythonSites(t, files, "app.py", "pkg.sub=pkg/sub.py pkg.sub=pkg/sub.py pkg.sub=pkg/sub.py")
	assertPythonSites(t, files, "pkg/__init__.py", ".sub=pkg/sub.py")
}

func TestPythonPackagePathEvidence(t *testing.T) {
	files := map[string]string{
		"pkg/__init__.py": "def discover(other):\n    walk(other.__path__, prefix='other.')\n",
		"pkg/sub.py":      "",
		"app.py":          "import pkg.sub",
	}
	assertPythonSites(t, files, "app.py", "pkg.sub=pkg/sub.py")
	files["pkg/__init__.py"] = "__path__ = []"
	assertPythonSites(t, files, "app.py", "pkg.sub=?py_import_path")
}

func TestPythonSetuptoolsSearchRoots(t *testing.T) {
	for _, c := range []struct{ name, file, config string }{
		{"inline", "pyproject.toml", "[tool.setuptools]\npackage-dir = {\"\" = \"python\"}"},
		{"table", "pyproject.toml", "[tool.setuptools.package-dir]\n\"\" = \"python\""},
		{"cfg", "setup.cfg", "[options]\npackage_dir =\n    = python"},
		{"cfg table", "setup.cfg", "[options.package_dir]\n= python"},
	} {
		t.Run(c.name, func(t *testing.T) {
			assertPythonSites(t, map[string]string{c.file: c.config, "python/mypkg/__init__.py": "", "app.py": "import mypkg"}, "app.py", "mypkg=python/mypkg/__init__.py")
		})
	}
	t.Run("all where entries", func(t *testing.T) {
		assertPythonSites(t, map[string]string{"pyproject.toml": "[tool.setuptools.packages.find]\nwhere = [\"pkg_a\", \"pkg_b\"]", "pkg_a/a.py": "", "pkg_b/b.py": "", "app.py": "import a\nimport b"}, "app.py", "a=pkg_a/a.py b=pkg_b/b.py")
		assertPythonSites(t, map[string]string{"setup.cfg": "[options.packages.find]\nwhere =\n    pkg_a,\n    pkg_b", "pkg_a/a.py": "", "pkg_b/b.py": "", "app.py": "import a\nimport b"}, "app.py", "a=pkg_a/a.py b=pkg_b/b.py")
	})
}

func TestPythonDeepSourceRoot(t *testing.T) {
	for _, root := range []string{"src", "lib"} {
		assertPythonSites(t, map[string]string{root + "/acme/billing/__init__.py": "", root + "/acme/billing/invoice.py": "", "app.py": "import acme.billing.invoice"}, "app.py", "acme.billing.invoice="+root+"/acme/billing/invoice.py")
	}
}

func TestPythonFlatProjectWithNativeSource(t *testing.T) {
	files := map[string]string{"packages/foo/pyproject.toml": "", "packages/foo/src/lib.rs": "", "packages/foo/mypkg/__init__.py": "", "app.py": "import mypkg", "packages/foo/app.py": "import mypkg"}
	assertPythonSites(t, files, "app.py", "mypkg=?py_import_path")
	assertPythonSites(t, files, "packages/foo/app.py", "mypkg=packages/foo/mypkg/__init__.py")
}

func TestPythonSymlinkedMetadata(t *testing.T) {
	for _, entry := range []struct{ file, text string }{
		{"pyproject.toml", "[tool.setuptools.packages.find]\nwhere = [\"python\"]"},
		{"setup.cfg", "[options]\npackage_dir =\n    = python"},
		{"setup.py", "from setuptools import setup as configure\nconfigure(name='sample', package_dir={'': 'python'})"},
	} {
		t.Run(entry.file, func(t *testing.T) {
			target := "packaging/" + entry.file
			files := map[string]string{entry.file: target, target: entry.text, "python/mypkg/__init__.py": "", "app.py": "import mypkg"}
			tree := memoryTree(files)
			for f := range files {
				e := TreeEntry{Path: f}
				if f == entry.file {
					e.Mode = modeSymlink
				}
				tree.Entries = append(tree.Entries, e)
			}
			x, err := Extract(tree, ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := x.Files["app.py"].Imports; len(got) != 1 || got[0].Target != "python/mypkg/__init__.py" {
				t.Fatalf("imports = %+v", got)
			}
		})
	}
}

func TestPythonDeepPackageIndex(t *testing.T) {
	for _, depth := range []int{500, 2000} {
		files := make(map[string]string, depth)
		for i := 1; i <= depth; i++ {
			files[strings.Repeat("a/", i)+"__init__.py"] = ""
		}
		tree := memoryTree(files)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		start := time.Now()
		if _, err := NewSnapshot(tree); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		used, elapsed := after.TotalAlloc-before.TotalAlloc, time.Since(start)
		if used > uint64(depth*depth*12) || elapsed > time.Second*racedetector.Slowdown {
			t.Fatalf("depth %d: allocated %d bytes in %s", depth, used, elapsed)
		}
		t.Logf("depth %d: allocated %d bytes in %s", depth, used, elapsed)
	}
}

func TestPythonBackendRoots(t *testing.T) {
	for name, config := range map[string]string{
		"poetry table": "[[tool.poetry.packages]]\ninclude = \"mypkg\"\nfrom = \"python\"",
		"poetry array": "[tool.poetry]\npackages = [{include = 'mypkg', from = 'python'}]",
		"hatch":        "[tool.hatch.build.targets.wheel]\npackages = ['python/mypkg']",
		"pdm":          "[tool.pdm.build]\npackage-dir = 'python'",
	} {
		t.Run(name, func(t *testing.T) {
			assertPythonSites(t, map[string]string{"pyproject.toml": config, "python/mypkg/__init__.py": "", "app.py": "import mypkg"}, "app.py", "mypkg=python/mypkg/__init__.py")
		})
	}
	t.Run("unordered roots", func(t *testing.T) {
		assertPythonSites(t, map[string]string{"same.py": "", "src/same.py": "", "app.py": "import same"}, "app.py", "same=?py_import_path")
	})
}

func TestPythonExternalWithoutRepositoryCandidate(t *testing.T) {
	assertPythonSites(t, map[string]string{
		"src/requests/__init__.py":       "",
		"src/requests/sessions.py":       "from urllib3.util import Retry\nimport certifi",
		"src/requests/vendor/certifi.py": "",
		"pyproject.toml":                 "",
	}, "src/requests/sessions.py", "certifi=ext urllib3.util=ext")
}
