package archconform

import (
	"strings"
	"testing"
)

func TestPythonTOMLSubset(t *testing.T) {
	for name, config := range map[string]string{
		"dotted keys":       "tool . 'setuptools' . packages.find.where = [\n\t\"vendor\\u002elibs\", # first path\n\t'literal#path',\n]\n",
		"inline tables":     "tool = { \"setuptools\" = { packages.find = { where = [\"vendor.libs\", 'literal#path'] } } }",
		"quoted table":      "[\"tool\".'setuptools'.packages.find]\r\nwhere = ['vendor.libs', 'literal#path',]\r\n",
		"multiline strings": "[tool.setuptools.packages.find]\nwhere = [\"\"\"\nvendor.\\  \n    libs\"\"\", '''\nliteral#path''']\n",
	} {
		t.Run(name, func(t *testing.T) {
			assertPythonSites(t, map[string]string{
				"pyproject.toml":      config,
				"vendor.libs/one.py":  "",
				"literal#path/two.py": "",
				"app.py":              "import one; import two",
			}, "app.py", "one=vendor.libs/one.py two=literal#path/two.py")
		})
	}
}

func TestPythonStandaloneHatchBuild(t *testing.T) {
	assertPythonSites(t, map[string]string{
		"hatch.toml":                      "[build.targets.wheel]\npackages = ['layout/custom/hello']",
		"layout/custom/hello/__init__.py": "",
		"app.py":                          "import hello",
	}, "app.py", "hello=layout/custom/hello/__init__.py")
}

func TestPythonUnreadableMetadataCountsUnknowns(t *testing.T) {
	for name, config := range map[string]string{
		"mixed where":       "[tool.setuptools.packages.find]\nwhere = ['layout/custom', 9]",
		"duplicate key":     "[tool.setuptools.packages.find]\nwhere = ['layout/custom']\nwhere = ['other']",
		"pytest pythonpath": "[tool.pytest.ini_options]\npythonpath = { path = 'layout/custom' }",
		"nested beyond limit": "[tool.setuptools.packages.find]\nwhere = " + strings.Repeat("[", 2048) +
			"'layout/custom'" + strings.Repeat("]", 2048),
	} {
		t.Run(name, func(t *testing.T) {
			assertPythonSites(t, map[string]string{
				"pyproject.toml":         config,
				"layout/custom/local.py": "",
				"app.py":                 "import local; import external",
			}, "app.py", "external=ext local=?py_import_path")
		})
	}
	assertPythonSites(t, map[string]string{
		"pyproject.toml":              "[tool.setuptools.package-dir]\nrenamed = 'layout/original'",
		"layout/original/__init__.py": "",
		"app.py":                      "import renamed",
	}, "app.py", "renamed=?py_import_path")
}

func TestPythonOpaqueWorkspaceExclusion(t *testing.T) {
	assertPythonSites(t, map[string]string{
		"pyproject.toml":                "[tool.uv.workspace]\nmembers = ['members/*']\nexclude = [false]",
		"members/lib1/pyproject.toml":   "[tool.pdm.build]\npackage-dir = 'custom'",
		"members/lib1/custom/hello.py":  "",
		"main.py":                       "import hello",
		"services/other/pyproject.toml": "",
	}, "main.py", "hello=?py_import_path")
}

func TestPythonTokenizerIndentation(t *testing.T) {
	for _, code := range []string{
		"  pass", "if True:\npass", "if True:\n    pass\n  pass",
		"if True:\n\tpass\n        pass", "if True:\n    # missing suite\n",
	} {
		assertPythonUnparsed(t, "import pkg\n"+code)
	}
	assertPythonSites(t, map[string]string{
		"pkg.py": "",
		"app.py": "match: int = 1\ncase = match\nif lambda: True:\n    \\\nimport pkg\n",
	}, "app.py", "pkg=pkg.py")
}

func TestPythonFStringFormatUnicodeEscape(t *testing.T) {
	assertPythonSites(t, map[string]string{
		"pkg.py": "",
		"app.py": "import pkg\ntext = f\"{x:\\N{CJK UNIFIED IDEOGRAPH-3A00}}\"",
	}, "app.py", "pkg=pkg.py")
}

func TestPythonSourceCodingDeclaration(t *testing.T) {
	assertPythonSites(t, map[string]string{
		"café.py": "",
		"app.py":  "#!/usr/bin/env python\r\n# coding: iso-8859-1\r\nimport caf\xe9",
	}, "app.py", "café=café.py")
	assertPythonSites(t, map[string]string{
		"pkg.py": "",
		"app.py": "# coding: windows-1252\ntext = '\x80'\nimport pkg",
	}, "app.py", "pkg=pkg.py")
	assertPythonUnparsed(t, "import pkg\n# coding: latin-1\ntext = '\xe9'")
	facts, err := Extract(memoryTree(map[string]string{
		"app.py": "# coding: shift_jis\ntext = '\x82\xa0'\nimport other",
	}), ExtractOptions{})
	if err != nil {
		t.Fatal(err)
	}
	file := facts.Files["app.py"]
	if file.Problem == nil || file.Problem.Kind != KindUnread || len(file.Imports) != 0 {
		t.Fatalf("unsupported encoding: problem=%v imports=%+v", file.Problem, file.Imports)
	}
}

func TestPythonOpaqueScriptPaths(t *testing.T) {
	assertPythonSites(t, map[string]string{
		"setup.py":               "from setuptools import setup\nsetup(**options())",
		"layout/custom/local.py": "",
		"app.py":                 "import local; import external",
	}, "app.py", "external=ext local=?py_import_path")
	assertPythonSites(t, map[string]string{
		"layout/custom/local.py": "",
		"app.py":                 "import sys\nimport local\nsys.path.insert(0, choose_path())\nimport local\nimport external",
	}, "app.py", "external=ext local=?py_import_path local=ext sys=ext")
}

func TestPythonGroupedStarExports(t *testing.T) {
	files := map[string]string{
		"pkg/__init__.py": "from .exports import *",
		"pkg/exports.py":  "from .other import __all__ as other_exports\n__all__ = (['value']) + other_exports",
		"pkg/other.py":    "__all__ = ['other']",
		"pkg/sub.py":      "",
		"app.py":          "from pkg import sub",
	}
	assertPythonSites(t, files, "app.py", "pkg.sub=pkg/sub.py")
	files["pkg/other.py"] = "__all__ = ['sub']"
	assertPythonSites(t, files, "app.py", "pkg.sub=?py_package_attribute")
}
