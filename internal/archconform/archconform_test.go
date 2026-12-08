package archconform

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func shop() *Map {
	return NewMap(projectcontext.Contract{Components: []projectcontext.Component{
		{ID: "web", Paths: []string{"web"}, Dependencies: []string{"api"}},
		{ID: "login", Paths: []string{"web/login"}, Parent: "web"},
		{ID: "signup", Paths: []string{"web/signup.ts"}, Parent: "web"},
		{ID: "api", Paths: []string{"internal/api"}, Dependencies: []string{"store"}},
		{ID: "store", Paths: []string{"internal/store"}},
		{ID: "billing", Paths: []string{"billing"}},
	}})
}

func source(files map[string]string) Source {
	return func(p string) (string, bool) { t, ok := files[p]; return t, ok }
}

func kinds(fs []Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Kind+":"+f.File+":"+f.Uses)
	}
	return strings.Join(out, " ")
}

func TestOwnerIsTheMostSpecificPart(t *testing.T) {
	m := shop()
	for p, want := range map[string]string{"web/index.ts": "web", "web/login/form.ts": "login", "./web/login": "login", "web/signup.ts": "signup", "internal/api/x.go": "api", "docs/a.md": "", "webby/x": ""} {
		if got := m.Owner(p); got != want {
			t.Errorf("Owner(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestDependenciesFollowTheHierarchy(t *testing.T) {
	m := shop()
	cases := map[[2]string]bool{
		{"login", "api"}:    true, // web, which contains login, depends on api
		{"login", "web"}:    true, // inside its own container
		{"web", "login"}:    true,
		{"login", "signup"}: false, // siblings with no declared dependency
		{"api", "store"}:    true,
		{"store", "api"}:    false,
		{"web", "store"}:    false, // dependencies are not transitive
	}
	for pair, want := range cases {
		if got := m.Allowed(pair[0], pair[1]); got != want {
			t.Errorf("Allowed(%s, %s) = %v, want %v", pair[0], pair[1], got, want)
		}
	}
}

func TestCheckFindsUndeclaredUseByLanguage(t *testing.T) {
	m := shop()
	files := map[string]string{
		"internal/store/db.go": "package store\nimport (\n\t\"fmt\"\n\tapi \"example.com/shop/internal/api\"\n)\n",
		"internal/api/h.go":    "package api\nimport \"example.com/shop/internal/store\"\n",
		"web/login/form.ts":    "import { save } from '../signup'\nimport x from 'react'\nconst y = require('../../internal/api/client')\n",
		"billing/pay.py":       "from internal.store import db\nimport os, internal.api.client\n",
	}
	var changed []string
	for f := range files {
		changed = append(changed, f)
	}
	got := kinds(checkTestFiles(m, changed, nil, "example.com/shop", source(files)))
	for _, want := range []string{
		"undeclared_dependency:billing/pay.py:store", "undeclared_dependency:billing/pay.py:api",
		"undeclared_dependency:internal/store/db.go:api", "undeclared_dependency:web/login/form.ts:signup",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	for _, unwanted := range []string{"internal/api/h.go", "form.ts:api", "react"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %s in %s", unwanted, got)
		}
	}
}

func TestCheckFindsUnownedAndOutsideTask(t *testing.T) {
	m := shop()
	files := map[string]string{"web/login/a.ts": "", "billing/b.py": "", "README.md": ""}
	got := checkTestFiles(m, []string{"web/login/a.ts", "billing/b.py", "README.md", "web/gone.ts"}, []string{"web"}, "", source(files))
	text := kinds(got)
	if !strings.Contains(text, "unowned:README.md") || !strings.Contains(text, "outside_task:billing/b.py") || strings.Contains(text, "web/login") {
		t.Fatalf("findings = %s", text)
	}
	for _, f := range got {
		if f.String() == "" {
			t.Fatal("every finding explains itself")
		}
	}
}

func TestGoModule(t *testing.T) {
	if GoModule("// c\nmodule example.com/shop\n\ngo 1.26\n") != "example.com/shop" {
		t.Fatal("module path not read")
	}
}

// The path index answers exactly what a scan of every declared path did:
// the most specific declared path wins and the first part to declare a
// path keeps it.
func TestOwnerIndexMatchesAScanOfEveryPath(t *testing.T) {
	c := projectcontext.Contract{Components: []projectcontext.Component{
		{ID: "root", Paths: []string{"."}},
		{ID: "web", Paths: []string{"web", "./shared/ui/"}},
		{ID: "login", Paths: []string{"web/login"}, Parent: "web"},
		{ID: "dup", Paths: []string{"web/login"}},
		{ID: "gone", Paths: []string{"web/login/old"}, Removed: true},
		{ID: "store", Paths: []string{"internal/store", "internal/store/s.go"}},
	}}
	scan := func(p string) string {
		p = clean(p)
		best, length := "", -1
		for _, v := range c.Components {
			if v.Removed {
				continue
			}
			for _, q := range v.Paths {
				q = clean(q)
				if (q == "." || p == q || strings.HasPrefix(p, q+"/")) && len(q) > length {
					best, length = v.ID, len(q)
				}
			}
		}
		return best
	}
	m := NewMap(c)
	for _, p := range []string{"web/a.ts", "web/login/f.ts", "web/login/old/x.ts", "shared/ui/b.tsx", "shared/c.ts", "internal/store/s.go", "internal/store/t.go", "README.md", ".", "./web/login", "web"} {
		if got, want := m.Owner(p), scan(p); got != want {
			t.Errorf("Owner(%q) = %q, a scan says %q", p, got, want)
		}
	}
	if got := strings.Join(m.Ancestors("login"), ","); got != "login,web" {
		t.Errorf("Ancestors(login) = %s", got)
	}
}

// A line reference of the right shape that is not a valid line is a
// failure, not text to skip.
func TestMalformedCitesAndAnchors(t *testing.T) {
	for ref, want := range map[string]bool{"calc.py:0": true, "calc.py:8-2": true, "pkg/x.go:3-": true, "calc.py:2": false, "calc.py": false, "diff": false, "task:T1:architecture:conforms": false, "Store:1": false, "sha256:12": false} {
		if got := MalformedCite(ref); got != want {
			t.Errorf("MalformedCite(%q) = %v, want %v", ref, got, want)
		}
	}
	read := func(p string) (string, error) {
		if p != "calc.py" {
			return "", fs.ErrNotExist
		}
		return "a\nb\n", nil
	}
	missing, unverified := CheckAnchors([]string{"calc.py:0 the sum", "calc.py:2-1 add", "calc.py:1 ok", "the store keeps orders"}, read)
	if len(missing) != 2 || len(unverified) != 1 {
		t.Fatalf("missing = %+v unverified = %+v, want both malformed anchors missing", missing, unverified)
	}
	report, err := CheckTree(projectcontext.Contract{SourceAnchors: []string{"calc.py:0 sum"}, Components: []projectcontext.Component{{ID: "calc", Paths: []string{"calc.py"}}}}, Tree{Commit: "c", Files: []string{"calc.py"}, Read: func(paths []string) (map[string]string, error) {
		out := map[string]string{}
		for _, p := range paths {
			out[p] = "x = 1\n"
		}
		return out, nil
	}})
	if err != nil || report.Status != Drifted {
		t.Fatalf("report = %+v, %v; a malformed anchor must fail the tree", report, err)
	}
}

func checkTestFiles(m *Map, files []string, taskParts []string, module string, read Source) []Finding {
	modules := GoModules{}
	if module != "" {
		modules[module] = "."
	}
	findings, _ := CheckFilesIn(m, files, taskParts, Resolution{Modules: modules}, read)
	return findings
}
