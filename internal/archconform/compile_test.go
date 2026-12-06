package archconform

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"path"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// shopFiles is a small project in three languages whose parts use each
// other through imports.
func compileFiles() map[string]string {
	return map[string]string{
		"go.mod":                    "module example.com/shop\n\ngo 1.22\n",
		"main.go":                   "package main\n\nimport (\n\t\"example.com/shop/internal/api\"\n\t\"example.com/shop/internal/store\"\n)\n\nfunc main() { api.Serve(store.Open()) }\n",
		"internal/api/api.go":       "package api\n\nimport \"example.com/shop/internal/store\"\n\nfunc Serve(s *store.DB) { s.Query(); s.Query(); store.Open() }\n",
		"internal/api/api_test.go":  "package api\n\nimport \"example.com/shop/internal/fixtures\"\n\nvar _ = fixtures.Seed\n",
		"internal/store/store.go":   "package store\n\ntype DB struct{}\n\nfunc Open() *DB { return nil }\nfunc (*DB) Query() {}\n",
		"internal/fixtures/seed.go": "package fixtures\n\nfunc Seed() {}\n",
		"web/app.ts":                "import { render, mount } from './ui/render'\nimport './theme.css'\nrender(); mount()\n",
		"web/ui/render.ts":          "export function render() {}\nexport function mount() {}\n",
		"web/theme.css":             "body {}\n",
		"tools/report.py":           "from tools.lib import table\nimport os\n",
		"tools/lib/__init__.py":     "",
		"tools/lib/table.py":        "def table(): pass\n",
		"docs/README.md":            "# shop\n",
	}
}

func shopDraft() projectcontext.Contract {
	c := compiled(
		part("cli", "*"),
		part("api", "internal/api"),
		part("store", "internal/store"),
		part("fixtures", "internal/fixtures"),
		part("web", "web"),
		part("ui", "web/ui"),
		part("tools", "tools"),
		part("tablelib", "tools/lib"),
		part("docs", "docs"),
	)
	c.Compiled = nil
	c.ExplicitDependencies = false
	return c
}

func compileShop(t *testing.T, c projectcontext.Contract, files map[string]string) Compilation {
	t.Helper()
	out, err := Compile(c, memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func depList(c projectcontext.Contract) string {
	var out []string
	for _, v := range c.Components {
		for _, d := range v.Dependencies {
			out = append(out, v.ID+" -> "+d)
		}
		for _, d := range v.PlannedDependencies {
			out = append(out, v.ID+" ~> "+d)
		}
	}
	sort.Strings(out)
	return strings.Join(out, "; ")
}

func pairList(pairs []Pair) string {
	var out []string
	for _, p := range pairs {
		out = append(out, p.String())
	}
	return strings.Join(out, "; ")
}

// Marshal writes the dependencies, the import connections, the source-file
// counts and the mark. What the draft typed is replaced, and the answer says
// what was added and what was dropped.
func TestCompileWritesTheFactsFromTheCode(t *testing.T) {
	draft := shopDraft()
	// The model typed one true dependency, one with no import behind it and
	// left the others out.
	draft.Components[1].Dependencies = []string{"store", "docs"}
	draft.Connections = []projectcontext.Connection{
		{From: "api", To: "store", Carries: "queries", Protocol: "in-process call", Access: "R"},
		{From: "web", To: "api", Carries: "orders as JSON", Protocol: "HTTP"},
		{From: "api", To: "docs", Carries: "made up", Kind: projectcontext.ConnectionImport},
	}
	out := compileShop(t, draft, compileFiles())
	c := out.Contract
	if got, want := depList(c), "api -> fixtures; api -> store; cli -> api; cli -> store; tools -> tablelib; web -> ui"; got != want {
		t.Fatalf("dependencies:\n got %s\nwant %s", got, want)
	}
	if got, want := pairList(out.Added), "api -> fixtures; cli -> api; cli -> store; tools -> tablelib; web -> ui"; got != want {
		t.Errorf("added = %s, want %s", got, want)
	}
	if got := pairList(out.Dropped); got != "api -> docs" {
		t.Errorf("dropped = %s", got)
	}
	if c.Compiled == nil || c.Compiled.Engine != EngineVersion || !strings.HasPrefix(c.Compiled.Snapshot, "sha256:") || !c.ExplicitDependencies {
		t.Fatalf("mark = %+v", c.Compiled)
	}
	counts := map[string]int{}
	for _, v := range c.Components {
		counts[v.ID] = v.SourceFiles
	}
	if want := map[string]int{"cli": 1, "api": 2, "store": 1, "fixtures": 1, "web": 1, "ui": 1, "tools": 1, "tablelib": 2, "docs": 0}; !reflect.DeepEqual(counts, want) {
		t.Errorf("source files = %v, want %v", counts, want)
	}
	// One import connection per dependency, with the names the code uses
	// most first; the model's statements stay as runtime connections, also
	// on a pair the code imports, and its typed import connection is gone.
	var imports, runtime []string
	for _, conn := range c.Connections {
		line := fmt.Sprintf("%s -> %s [%s] %s", conn.From, conn.To, conn.Protocol, conn.Carries)
		if conn.Kind == projectcontext.ConnectionImport {
			imports = append(imports, line)
		} else if conn.Kind == projectcontext.ConnectionRuntime {
			runtime = append(runtime, line)
		} else {
			t.Errorf("connection without a kind: %+v", conn)
		}
	}
	wantImports := []string{
		"api -> fixtures [import] Seed",
		"api -> store [import] DB, Open",
		"cli -> api [import] Serve",
		"cli -> store [import] Open",
		"tools -> tablelib [import] tools/lib/table.py",
		"web -> ui [import] mount, render",
	}
	if !reflect.DeepEqual(imports, wantImports) {
		t.Errorf("import connections:\n got %q\nwant %q", imports, wantImports)
	}
	if want := []string{"api -> store [in-process call] queries", "web -> api [HTTP] orders as JSON"}; !reflect.DeepEqual(runtime, want) {
		t.Errorf("runtime connections = %q", runtime)
	}
	if out.Report.Status == Drifted || len(out.Report.Findings) != 0 {
		t.Fatalf("a compiled draft fails its own check: %+v", out.Report.Findings)
	}
	if _, err := c.Canonical(); err == nil {
		// The fixture leaves out the fields a stored contract needs; only
		// the structure is under test here.
		t.Log("canonical")
	}
}

// Compiling what Compile wrote changes nothing and reports no difference, so
// a retry and the check at acceptance are stable.
func TestCompileIsAFixedPoint(t *testing.T) {
	draft := shopDraft()
	draft.Connections = []projectcontext.Connection{{From: "web", To: "api", Carries: "orders as JSON", Protocol: "HTTP"}}
	draft.Components[4].PlannedDependencies = []string{"docs"}
	first := compileShop(t, draft, compileFiles())
	second := compileShop(t, first.Contract, compileFiles())
	a, _ := json.Marshal(first.Contract)
	b, _ := json.Marshal(second.Contract)
	if string(a) != string(b) {
		t.Fatalf("compiling again changed the contract:\n%s\n%s", a, b)
	}
	if len(second.Added)+len(second.Dropped)+len(second.Built) != 0 {
		t.Fatalf("difference on recompile: %+v %+v %+v", second.Added, second.Dropped, second.Built)
	}
	if same, diff := SameFacts(first.Contract, second.Contract); !same {
		t.Fatalf("facts differ: %v", diff)
	}
}

// A planned dependency is kept while the code does not have the import, lets
// the use pass exactly as a dependency does, and becomes a dependency when
// the code has it. A typed dependency never becomes planned by itself.
func TestPlannedDependencyUntilTheCodeHasIt(t *testing.T) {
	files := compileFiles()
	draft := shopDraft()
	draft.Components[2].PlannedDependencies = []string{"fixtures"} // store will use fixtures
	draft.Components[2].Dependencies = []string{"docs"}            // typed, nothing behind it
	out := compileShop(t, draft, files)
	if got := pairList(out.Planned); got != "store -> fixtures" {
		t.Fatalf("planned = %q", got)
	}
	if got := pairList(out.Dropped); got != "store -> docs" {
		t.Fatalf("dropped = %q", got)
	}
	if !strings.Contains(depList(out.Contract), "store ~> fixtures") || strings.Contains(depList(out.Contract), "docs") {
		t.Fatalf("dependencies = %s", depList(out.Contract))
	}
	m := NewMap(out.Contract)
	if !m.Allowed("store", "fixtures") || m.Allowed("fixtures", "store") || m.Allowed("store", "docs") {
		t.Fatal("a planned dependency allows exactly its own pair")
	}
	// The work is built: the import appears, the check stays clean, and the
	// next compile turns the plan into a dependency.
	files["internal/store/store.go"] = "package store\n\nimport \"example.com/shop/internal/fixtures\"\n\ntype DB struct{}\n\nfunc Open() *DB { fixtures.Seed(); return nil }\nfunc (*DB) Query() {}\n"
	if r := exactReport(t, out.Contract, files); len(r.Findings) != 0 {
		t.Fatalf("the planned use is reported: %v", r.Findings)
	}
	next := compileShop(t, out.Contract, files)
	if got := pairList(next.Built); got != "store -> fixtures" || len(next.Planned) != 0 || len(next.Added) != 0 {
		t.Fatalf("built = %q planned = %v added = %v", got, next.Planned, next.Added)
	}
	if !strings.Contains(depList(next.Contract), "store -> fixtures") {
		t.Fatalf("dependencies = %s", depList(next.Contract))
	}
	// Without the plan the same change is an undeclared use.
	bare := compileShop(t, shopDraft(), compileFiles())
	if r := exactReport(t, bare.Contract, files); edgeList(r) != "internal/store/store.go: store -> fixtures" {
		t.Fatalf("edges = %q", edgeList(r))
	}
}

// A planned dependency stated on a part does not cover the parts inside it,
// and one between a part and a part inside it is dropped: they are one area.
func TestPlannedDependencyIsALeafPair(t *testing.T) {
	draft := shopDraft()
	for i := range draft.Components {
		if draft.Components[i].ID == "ui" {
			draft.Components[i].Parent = "web"
		}
	}
	draft.Components[4].PlannedDependencies = []string{"store", "ui"} // web: store is separate, ui is inside web
	out := compileShop(t, draft, compileFiles())
	if got := pairList(out.Planned); got != "web -> store" {
		t.Fatalf("planned = %q", got)
	}
	m := NewMap(out.Contract)
	if !m.Allowed("web", "store") || m.Allowed("ui", "store") {
		t.Fatal("a planned dependency of a part must not cover the parts inside it")
	}
}

// Dependencies allow exactly the pair they name in a compiled contract: a
// dependency of a containing part no longer stands for the parts inside it.
func TestCompiledContractDoesNotWidenThroughAncestors(t *testing.T) {
	files := map[string]string{
		"go.mod":            "module example.com/m\n",
		"app/a.go":          "package app\n",
		"app/sub/s.go":      "package sub\n\nimport \"example.com/m/lib\"\n\nvar _ = lib.X\n",
		"lib/lib.go":        "package lib\n\nvar X int\n",
		"lib/deep/deep.go":  "package deep\n",
		"other/o.go":        "package other\n\nimport \"example.com/m/lib/deep\"\n\nvar _ = deep.Y\n",
		"lib/deep/deep2.go": "package deep\n\nvar Y int\n",
	}
	sub := part("sub", "app/sub")
	sub.Parent = "app"
	deep := part("deep", "lib/deep")
	deep.Parent = "lib"
	legacy := projectcontext.Contract{ID: "m", Revision: 1, ExplicitDependencies: true, Components: []projectcontext.Component{
		uses("app", []string{"lib"}, "app"), sub, part("lib", "lib"), deep, uses("other", []string{"lib"}, "other")}}
	if r := exactReport(t, legacy, files); len(r.Edges) != 0 {
		t.Fatalf("legacy contract lost its ancestor grants: %v", r.Edges)
	}
	exact := legacy
	exact.Compiled = &projectcontext.Compiled{Engine: EngineVersion}
	if got, want := edgeList(exactReport(t, exact, files)), "app/sub/s.go: sub -> lib; other/o.go: other -> deep"; got != want {
		t.Fatalf("edges = %q, want %q", got, want)
	}
	out := compileShop(t, legacy, files)
	if got, want := depList(out.Contract), "other -> deep; sub -> lib"; got != want {
		t.Fatalf("compiled dependencies = %q, want %q", got, want)
	}
}

// A grouping with a path listed twice or a source file nobody owns is still
// compiled, so every refusal can be shown together, and says so.
func TestCompileReportsAdmissionProblems(t *testing.T) {
	draft := shopDraft()
	draft.Components = append(draft.Components[:3], draft.Components[4:]...) // nobody owns internal/fixtures
	draft.Components = append(draft.Components, part("again", "web"))
	out := compileShop(t, draft, compileFiles())
	problems := strings.Join(out.Admission.Problems(), "\n")
	for _, want := range []string{`"web" and "again"`, "internal/fixtures/seed.go"} {
		if !strings.Contains(problems, want) {
			t.Errorf("admission lacks %q:\n%s", want, problems)
		}
	}
	// The unowned file is a failure of the draft's own check; no undeclared
	// use ever is.
	if len(out.Report.Edges) != 0 || out.Report.Status != Drifted {
		t.Fatalf("report = %s %v", out.Report.Status, out.Report.Findings)
	}
}

// A removed part keeps no fact, and its connections leave with it.
func TestCompileClearsARemovedPart(t *testing.T) {
	draft := shopDraft()
	gone := uses("legacyui", []string{"api"}, "web/old")
	gone.Removed = true
	gone.SourceFiles = 9
	draft.Components = append(draft.Components, gone)
	draft.Connections = []projectcontext.Connection{{From: "legacyui", To: "api", Carries: "old calls"}}
	out := compileShop(t, draft, compileFiles())
	for _, v := range out.Contract.Components {
		if v.ID == "legacyui" && (len(v.Dependencies) != 0 || v.SourceFiles != 0) {
			t.Fatalf("removed part keeps facts: %+v", v)
		}
	}
	for _, conn := range out.Contract.Connections {
		if conn.From == "legacyui" {
			t.Fatalf("connection of a removed part kept: %+v", conn)
		}
	}
	if len(out.Dropped) != 0 {
		t.Fatalf("a removed part's history is not a dropped dependency: %v", out.Dropped)
	}
}

// What a part takes from another is described by the names it imports most;
// where the statements name nothing, by the files it imports.
func TestImportConnectionCarries(t *testing.T) {
	names := map[string]int{}
	for i, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		names[n] = 10 - i
	}
	if got := carries(&use{names: names}); got != "a, b, c, d, e, f and 2 more" {
		t.Errorf("names = %q", got)
	}
	if got := carries(&use{names: map[string]int{}, targets: map[string]int{"web/ui/render.ts": 3, "web/ui/a.ts": 1}}); got != "web/ui/render.ts, web/ui/a.ts" {
		t.Errorf("targets = %q", got)
	}
	if got := carries(&use{}); got != "imports" {
		t.Errorf("empty = %q", got)
	}
}

// Whatever the grouping, the dependencies Compile writes are exactly the
// uses the check reports for the same grouping with no dependency declared,
// and the compiled contract never fails its own check on a use.
func TestCompileAgreesWithTheCheckOnRandomGroupings(t *testing.T) {
	files := compileFiles()
	dirs := map[string]bool{}
	var sources []string
	for f := range files {
		if language, _ := Language(f); language != "" {
			sources = append(sources, f)
		}
		for d := path.Dir(f); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	sort.Strings(sources)
	var dirList []string
	for d := range dirs {
		dirList = append(dirList, d)
	}
	sort.Strings(dirList)
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 300; round++ {
		// A random grouping: some directories and some single files become
		// parts, the root selector takes the root files, and what is left
		// is owned by a catch-all per top directory.
		taken := map[string]bool{}
		var parts []projectcontext.Component
		add := func(p string) {
			if !taken[p] {
				taken[p] = true
				parts = append(parts, part(fmt.Sprintf("p%d", len(parts)), p))
			}
		}
		for _, d := range dirList {
			if rng.Intn(3) == 0 {
				add(d)
			}
		}
		for _, f := range sources {
			if rng.Intn(5) == 0 {
				add(f)
			}
		}
		add("*")
		for _, d := range []string{"internal", "web", "tools", "docs"} {
			add(d)
		}
		c := compiled(parts...)
		tree := memoryTree(files)
		x, err := Extract(tree, ExtractOptions{Names: true})
		if err != nil {
			t.Fatal(err)
		}
		out, err := CompileExtraction(c, x)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if problems := out.Admission.Problems(); len(problems) != 0 {
			t.Fatalf("round %d: grouping not admitted: %v", round, problems)
		}
		// The check's own view: every use it reports with nothing declared.
		bare := c
		bare.Components = append([]projectcontext.Component(nil), c.Components...)
		report, err := CheckExtraction(bare, x)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, f := range report.Edges {
			seen[f.Part+" -> "+f.Uses] = true
		}
		var fromCheck []string
		for p := range seen {
			fromCheck = append(fromCheck, p)
		}
		sort.Strings(fromCheck)
		var fromCompile []string
		for _, v := range out.Contract.Components {
			for _, d := range v.Dependencies {
				fromCompile = append(fromCompile, v.ID+" -> "+d)
			}
		}
		sort.Strings(fromCompile)
		if !reflect.DeepEqual(fromCheck, fromCompile) {
			t.Fatalf("round %d: the check sees %v, Compile wrote %v", round, fromCheck, fromCompile)
		}
		if got := pairList(Uses(c, x)); got != strings.Join(fromCompile, "; ") {
			t.Fatalf("round %d: Uses = %s", round, got)
		}
		if len(out.Report.Findings) != 0 {
			t.Fatalf("round %d: the compiled contract fails its own check: %v", round, out.Report.Findings)
		}
		// Every source file has exactly one owner.
		m := NewMap(out.Contract)
		total := 0
		for _, v := range out.Contract.Components {
			total += v.SourceFiles
		}
		if total != len(sources) || len(m.Ties()) != 0 {
			t.Fatalf("round %d: %d source files counted, %d exist", round, total, len(sources))
		}
	}
}
