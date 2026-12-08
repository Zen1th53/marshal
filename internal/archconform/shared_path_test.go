package archconform

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// wordCount is an architecture where one file holds several parts: the
// library and both of its functions name index.js, and each test part
// depends on the function it tests.
func wordCount() *Map {
	return NewMap(projectcontext.Contract{Components: []projectcontext.Component{
		{ID: "count-words", Parent: "library", Paths: []string{"index.js"}},
		{ID: "docs", Paths: []string{"README.md"}},
		{ID: "library", Paths: []string{"index.js"}},
		{ID: "package-manifest", Paths: []string{"package.json"}, Dependencies: []string{"library", "tests"}},
		{ID: "test-count-words", Parent: "tests", Paths: []string{"test/countWords.test.js"}, Dependencies: []string{"count-words"}},
		{ID: "test-top-words", Parent: "tests", Paths: []string{"test/topWords.test.js"}, Dependencies: []string{"top-words"}},
		{ID: "tests", Paths: []string{"test"}},
		{ID: "top-words", Parent: "library", Paths: []string{"index.js"}},
		{ID: "cli", Paths: []string{"bin"}},
	}})
}

func TestTestFileMayUseThePartItTestsInASharedFile(t *testing.T) {
	m := wordCount()
	files := map[string]string{
		"test/topWords.test.js": "'use strict';\nconst test = require('node:test');\nconst { topWords } = require('../index.js');\n",
		"index.js":              "module.exports = { countWords, topWords };\n",
	}
	if got := checkTestFiles(m, []string{"test/topWords.test.js"}, []string{"test-top-words"}, "", source(files)); len(got) != 0 {
		t.Fatalf("a test that requires the module it tests was reported: %v", got)
	}
	// The task that writes the shared file is inside its part whichever of
	// the parts naming that file it was given.
	for _, part := range []string{"top-words", "count-words", "library"} {
		if got := checkTestFiles(m, []string{"index.js"}, []string{part}, "", source(files)); len(got) != 0 {
			t.Fatalf("index.js written by a task on %s was reported: %v", part, got)
		}
	}
	if got := m.Owners("index.js"); strings.Join(got, ",") != "count-words,library,top-words" {
		t.Fatalf("Owners(index.js) = %v", got)
	}
	if got := m.Owner("index.js"); got != "count-words" {
		t.Fatalf("Owner(index.js) = %q, want the first declared part", got)
	}
}

func TestSharedFileStillNeedsADeclaredLink(t *testing.T) {
	m := wordCount()
	files := map[string]string{
		"bin/run.js":   "const { countWords } = require('../index.js');\n",
		"test/cli.js":  "const run = require('../bin/run');\n",
		"package.json": "{}",
	}
	got := checkTestFiles(m, []string{"bin/run.js", "test/cli.js", "package.json"}, []string{"cli"}, "", source(files))
	text := kinds(got)
	for _, want := range []string{"undeclared_dependency:bin/run.js:count-words", "undeclared_dependency:test/cli.js:cli", "outside_task:test/cli.js:", "outside_task:package.json:"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s in %s", want, text)
		}
	}
	for _, f := range got {
		if f.Kind == "undeclared_dependency" && f.File == "bin/run.js" && !strings.Contains(f.String(), "index.js is shared by parts count-words, library, top-words") {
			t.Errorf("the finding does not say the file is shared: %s", f)
		}
	}
}

// goShop keeps tests in the package they test, and one external test
// package beside it.
func goShop() *Map {
	return NewMap(projectcontext.Contract{Components: []projectcontext.Component{
		{ID: "slug", Paths: []string{"slug"}},
		{ID: "slug-tests", Paths: []string{"slug/slug_test.go", "slug/export_test.go"}, Dependencies: []string{"slug"}},
		{ID: "store", Paths: []string{"store"}},
		{ID: "cmd", Paths: []string{"cmd"}, Dependencies: []string{"slug"}},
	}})
}

func TestGoTestsMayUseThePackageTheyTest(t *testing.T) {
	const module = "example.com/shop"
	files := map[string]string{
		// Same package: no import of the package under test at all.
		"slug/export_test.go": "package slug\n\nimport \"testing\"\n\nfunc TestMake(t *testing.T) { _ = Make(\"a b\") }\n",
		// External test package beside it: imports the package under test.
		"slug/slug_test.go": "package slug_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/shop/slug\"\n)\n\nfunc TestMake(t *testing.T) { _ = slug.Make(\"a b\") }\n",
		// A test file with no part of its own belongs to its package.
		"store/store_test.go": "package store_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/shop/store\"\n)\n\nfunc TestOpen(t *testing.T) { _ = store.Open }\n",
	}
	m := goShop()
	if got := checkTestFiles(m, []string{"slug/export_test.go", "slug/slug_test.go"}, []string{"slug-tests"}, module, source(files)); len(got) != 0 {
		t.Fatalf("Go tests of their own package were reported: %v", got)
	}
	if got := checkTestFiles(m, []string{"store/store_test.go"}, []string{"store"}, module, source(files)); len(got) != 0 {
		t.Fatalf("an external test package inside its part was reported: %v", got)
	}
	// A test that reaches into a part nothing links it to is still reported.
	files["slug/slug_test.go"] = "package slug_test\n\nimport \"example.com/shop/store\"\n\nvar _ = store.Open\n"
	if got := kinds(checkTestFiles(m, []string{"slug/slug_test.go"}, []string{"slug-tests"}, module, source(files))); got != "undeclared_dependency:slug/slug_test.go:store" {
		t.Fatalf("findings = %q, want the undeclared use of store", got)
	}
}

func TestPythonTestsMayUseThePackageTheyTest(t *testing.T) {
	m := NewMap(projectcontext.Contract{Components: []projectcontext.Component{
		{ID: "expenses", Paths: []string{"expenses"}},
		{ID: "reports", Paths: []string{"reports"}, Dependencies: []string{"expenses"}},
		{ID: "tests", Paths: []string{"tests"}, Dependencies: []string{"expenses"}},
	}})
	files := map[string]string{
		"tests/test_total.py":   "import unittest\nfrom expenses import total\nfrom expenses.store import add_expense\n",
		"tests/test_reports.py": "import unittest\nimport reports.monthly\n",
	}
	if got := checkTestFiles(m, []string{"tests/test_total.py"}, []string{"tests"}, "", source(files)); len(got) != 0 {
		t.Fatalf("a test importing the package it tests was reported: %v", got)
	}
	if got := kinds(checkTestFiles(m, []string{"tests/test_reports.py"}, []string{"tests"}, "", source(files))); got != "undeclared_dependency:tests/test_reports.py:reports" {
		t.Fatalf("findings = %q, want the undeclared use of reports", got)
	}
}
