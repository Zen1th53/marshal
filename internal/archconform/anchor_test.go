package archconform

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func symbolNames(file, text string) []string {
	decls, _ := Symbols(file, text)
	var out []string
	for name := range decls {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func TestSymbolsOfEachLanguage(t *testing.T) {
	for _, tc := range []struct {
		file, text string
		want       []string
	}{
		{"store/db.go", "package store\n\n// func Ghost() {} is only a comment\nconst Limit = 4\n\nvar pool, spare int\n\ntype DB struct {\n\tName string\n}\n\ntype Reader interface {\n\tRead() error\n}\n\nfunc Open() *DB { return nil }\n\nfunc (d *DB) Query() {}\n\nfunc (s Set[T]) Has(v T) bool { return false }\n\ntype Set[T comparable] map[T]bool\n",
			[]string{"DB", "DB.Name", "DB.Query", "Limit", "Open", "Reader", "Reader.Read", "Set", "Set.Has", "pool", "spare"}},
		{"web/app.ts", "// function ghost() {}\nexport const limit = 4\nexport async function load(id: string) {\n  function inner() {}\n  return inner\n}\nexport default class Store<T> extends Base {\n  private items: T[] = []\n  static create() { return new Store() }\n  async get(id: string): Promise<T> {\n    if (id) { return this.items[0] }\n    return this.items[1]\n  }\n}\ninterface Page {\n  title: string\n  render(): void\n}\ntype Mode = 'a' | 'b'\nenum Color { Red }\nconst text = \"function fake() {}\"\n",
			[]string{"Color", "Mode", "Page", "Page.render", "Page.title", "Store", "Store.create", "Store.get", "Store.items", "limit", "load", "text"}},
		{"lib/util.js", "exports.sum = function (a, b) { return a + b }\nmodule.exports.mean = (xs) => 0\nfunction* walk() {}\nvar cache = {}\n",
			[]string{"cache", "mean", "sum", "walk"}},
		// A value assigned to a member, a class whose header runs over
		// several lines, and a block that is no class body.
		{"lib/app.js", "var app = module.exports = {}\napp.handle = function handle(req) {\n  inner.thing = 1\n}\nRouter.prototype.route = function (path) {}\napp.ready == true\nclass Empty {}\nif (app) {\n  start(app)\n}\nexport class Server\n  extends Base\n  implements Runner\n{\n  listen(port) {}\n}\n",
			[]string{"Empty", "Router.route", "Server", "Server.listen", "app", "app.handle"}},
		{"tools/report.py", "LIMIT = 4\nname: str = 'x'\n\n# def ghost(): pass\ndef table(rows):\n    def inner():\n        pass\n    return inner\n\nclass Report:\n    title = 'r'\n\n    def render(self):\n        text = \"def fake(): pass\"\n        return text\n\n    async def send(self):\n        pass\n\n    class Meta:\n        pass\n\nasync def main():\n    pass\n\nif LIMIT == 4:\n    def late(): pass\n",
			[]string{"LIMIT", "Report", "Report.Meta", "Report.render", "Report.send", "late", "main", "name", "table"}},
	} {
		if got := symbolNames(tc.file, tc.text); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n got %v\nwant %v", tc.file, got, tc.want)
		}
	}
	if _, known := Symbols("native/lib.rs", "fn main() {}\n"); known {
		t.Fatal("Rust declarations are not read")
	}
	if decls, known := Symbols("store/db.go", "package store\n\ntype DB struct{}\n\nfunc (d *DB) Query() {}\n"); !known || decls["DB.Query"] != 5 {
		t.Fatalf("line = %d", decls["DB.Query"])
	}
}

// anchoredShop is the shop with symbol anchors and a lifecycle.
func anchoredShop() projectcontext.Contract {
	c := shopDraft()
	c.SourceAnchors = []string{"internal/store/store.go#DB.Query the one query path", "internal/api/api.go#Serve", "web/ui/render.ts#render draws the page", "tools/lib/table.py#table", "internal/store the store package"}
	return c
}

func findingKinds(findings []Finding) string {
	var out []string
	for _, f := range findings {
		out = append(out, f.Kind+" "+f.File+f.Part)
	}
	sort.Strings(out)
	return strings.Join(out, "; ")
}

func TestSymbolAnchorsFollowTheSymbolNotTheLine(t *testing.T) {
	files := compileFiles()
	base := compileShop(t, anchoredShop(), files)
	if problems := base.Admission.Problems(); len(problems) != 0 || len(base.Report.Findings) != 0 || base.Report.UnknownCounts[KindUnverifiedAnchor] != 0 {
		t.Fatalf("anchors do not resolve: %v %v %v", problems, base.Report.Findings, base.Report.UnknownCounts)
	}
	accepted := base.Contract
	check := func(files map[string]string) Report {
		t.Helper()
		r, err := CheckTree(accepted, memoryTree(files))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// A pure line shift changes nothing.
	shifted := compileFiles()
	shifted["internal/store/store.go"] = "package store\n\n// A comment.\n\n// Another.\n\ntype DB struct{}\n\nfunc Open() *DB { return nil }\n\n\nfunc (*DB) Query() {}\n"
	if r := check(shifted); len(r.Findings) != 0 || r.Status == Drifted {
		t.Fatalf("a line shift was reported: %s %v", r.Status, r.Findings)
	}
	// A renamed symbol is a failure that names the anchor.
	renamed := compileFiles()
	renamed["internal/store/store.go"] = strings.ReplaceAll(renamed["internal/store/store.go"], "Query", "Fetch")
	renamed["internal/api/api.go"] = strings.ReplaceAll(renamed["internal/api/api.go"], "Query", "Fetch")
	r := check(renamed)
	if r.Status != Drifted || findingKinds(r.Findings) != "missing_anchor internal/store/store.go#DB.Query the one query path" || !strings.Contains(r.Findings[0].Reason, "declares no DB.Query") {
		t.Fatalf("renamed symbol: %s %+v", r.Status, r.Findings)
	}
	// So is a symbol renamed in TypeScript and in Python, and a file that is gone.
	for file, change := range map[string][2]string{"web/ui/render.ts": {"function render", "function draw"}, "tools/lib/table.py": {"def table", "def grid"}} {
		mutated := compileFiles()
		mutated[file] = strings.Replace(mutated[file], change[0], change[1], 1)
		if r := check(mutated); r.Status != Drifted || len(r.Findings) != 1 || r.Findings[0].Kind != KindMissingAnchor || !strings.HasPrefix(r.Findings[0].File, file+"#") {
			t.Fatalf("%s renamed: %s %+v", file, r.Status, r.Findings)
		}
	}
	gone := compileFiles()
	delete(gone, "tools/lib/table.py")
	if r := check(gone); !strings.Contains(findingKinds(r.Findings), "missing_anchor tools/lib/table.py#table") {
		t.Fatalf("deleted file: %+v", r.Findings)
	}
}

func TestSubmitRefusesReferencesThatDoNotResolve(t *testing.T) {
	c := anchoredShop()
	c.SourceAnchors = append(c.SourceAnchors, "internal/store/store.go#DB.Missing", "internal/gone/x.go#Y", "internal/api/api.go:400 past the end", "the store is small", "internal/store/store.go#", "native/lib.rs#main", "internal/api/api.go:Serve")
	c.Logic = []projectcontext.Lifecycle{{ID: "order", Component: "api", Source: "internal/api/api.go#Serve handles one order"}, {ID: "refund", Component: "api", Source: "internal/api/refund.go"},
		{ID: "ship", Component: "api", Source: "main.go"}, {ID: "cancel", Component: "api", Source: "internal/api/api.go#Cancel"}}
	contractPartFor(&c, "api").Responsibility = "Serves `internal/api/api.go#Serve` and `internal/api/handlers/`; reads `internal/store/*` through `go/parser` and `https://example.com/x/y`"
	contractPartFor(&c, "web").Responsibility = "Pages in `web/ui/render.ts:1` and `web/missing.ts`"
	c.Components = append(c.Components, projectcontext.Component{ID: "billing", Responsibility: "Planned in `services/billing/api`", Paths: []string{"services/billing"}})
	files := compileFiles()
	files["native/lib.rs"] = "fn main() {}\n"
	c.Components = append(c.Components, projectcontext.Component{ID: "native", Responsibility: "Native", Paths: []string{"native"}})
	got := compileShop(t, c, files).Admission.References
	want := []string{
		"source anchor \"internal/api/api.go:400 past the end\": the file has 5 lines",
		"source anchor \"internal/api/api.go:Serve\": a symbol is written internal/api/api.go#Serve",
		"source anchor \"internal/gone/x.go#Y\": no such file",
		"source anchor \"internal/store/store.go#\": the symbol reference is malformed (write path#Symbol or path#Type.Method)",
		"source anchor \"internal/store/store.go#DB.Missing\": internal/store/store.go declares no DB.Missing",
		"source anchor \"native/lib.rs#main\": the declarations of this language are not read",
		"source anchor \"the store is small\": it names no path; start it with path#Symbol, path:line or a file path",
		"source of lifecycle cancel \"internal/api/api.go#Cancel\": internal/api/api.go declares no Cancel",
		"source of lifecycle refund \"internal/api/refund.go\": no such file",
		"the responsibility of api names `internal/api/handlers`, which is not in the project",
		"the responsibility of web names `web/missing.ts`, which is not in the project",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("references:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
}

func contractPartFor(c *projectcontext.Contract, id string) *projectcontext.Component {
	for i := range c.Components {
		if c.Components[i].ID == id {
			return &c.Components[i]
		}
	}
	return nil
}

func TestUnusedDependencyIsASyncItemNeverAFailure(t *testing.T) {
	files := compileFiles()
	accepted := compileShop(t, shopDraft(), files).Contract
	before, err := CheckTree(accepted, memoryTree(files))
	if err != nil || len(before.Sync) != 0 {
		t.Fatalf("base: %+v %v", before.Sync, err)
	}
	// The only import behind api -> fixtures goes away.
	files["internal/api/api_test.go"] = "package api\n"
	after, err := CheckTree(accepted, memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Sync) != 1 || after.Sync[0].Kind != KindUnusedDependency || after.Sync[0].Part != "api" || after.Sync[0].Uses != "fixtures" {
		t.Fatalf("sync = %+v", after.Sync)
	}
	if after.Status != before.Status || len(after.Findings) != 0 || len(after.Unknown) != len(before.Unknown) || after.UnknownCounts[KindUnusedDependency] != 0 {
		t.Fatalf("a sync item changed the verdict: %s -> %s, findings %v", before.Status, after.Status, after.Findings)
	}
}

func TestEmptiedPartIsAFailure(t *testing.T) {
	files := compileFiles()
	accepted := compileShop(t, shopDraft(), files).Contract
	// Every source file of the fixtures part is deleted; a note stays.
	delete(files, "internal/fixtures/seed.go")
	files["internal/fixtures/NOTES.md"] = "kept\n"
	files["internal/api/api_test.go"] = "package api\n"
	r, err := CheckTree(accepted, memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != Drifted || findingKinds(r.Findings) != "emptied_part fixtures" || len(r.UnimplementedParts) != 0 {
		t.Fatalf("emptied part: %s %+v %v", r.Status, r.Findings, r.UnimplementedParts)
	}
	// A part that never had a source file is planned, as before.
	planned := shopDraft()
	planned.Components = append(planned.Components, projectcontext.Component{ID: "billing", Responsibility: "Planned", Paths: []string{"services/billing"}})
	r, err = CheckTree(compileShop(t, planned, compileFiles()).Contract, memoryTree(compileFiles()))
	if err != nil || r.Status == Drifted || !reflect.DeepEqual(r.UnimplementedParts, []string{"billing"}) {
		t.Fatalf("planned part: %s %+v %v", r.Status, r.Findings, err)
	}
}

// A lifecycle's source is held at check time like a source anchor, and a
// legacy contract keeps the rules it was accepted under: its "#" text is not
// read as a symbol.
func TestLifecycleSourcesAreCheckedAndLegacyContractsAreNot(t *testing.T) {
	draft := shopDraft()
	draft.Logic = []projectcontext.Lifecycle{{ID: "order", Component: "api", Source: "internal/api/api.go#Serve handles one order"}, {ID: "seed", Component: "fixtures", Source: "internal/fixtures/seed.go"}}
	files := compileFiles()
	accepted := compileShop(t, draft, files).Contract
	files["internal/api/api.go"] = strings.ReplaceAll(files["internal/api/api.go"], "Serve", "Handle")
	delete(files, "internal/fixtures/seed.go")
	files["internal/fixtures/other.go"] = "package fixtures\n"
	files["internal/api/api_test.go"] = "package api\n"
	r, err := CheckTree(accepted, memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	if got := findingKinds(r.Findings); got != "missing_anchor internal/api/api.go#Serve handles one order; missing_anchor internal/fixtures/seed.go" {
		t.Fatalf("lifecycle sources: %s", got)
	}
	legacy := accepted
	legacy.Compiled = nil
	legacy.Logic = nil
	legacy.SourceAnchors = []string{"internal/api/api.go#Serve", "internal/api/api.go#L400"}
	r, err = CheckTree(legacy, memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.Findings {
		if f.Kind == KindMissingAnchor {
			t.Fatalf("a legacy contract was held to symbol anchors: %+v", f)
		}
	}
	if missing, _ := CheckAnchors(legacy.SourceAnchors, func(string) (string, error) { return "package api\n", nil }); len(missing) != 0 {
		t.Fatalf("the legacy submit check reads symbols: %+v", missing)
	}
}

// Every use the compile step writes has its import sites, and nothing else
// has: the list is read through the routine the compile step reads uses
// through.
func TestUseSitesAreTheImportsBehindEveryCompiledDependency(t *testing.T) {
	files := compileFiles()
	compiled := compileShop(t, shopDraft(), files)
	x, err := Extract(memoryTree(files), ExtractOptions{Names: true})
	if err != nil {
		t.Fatal(err)
	}
	var declared, listed []string
	for _, v := range compiled.Contract.Components {
		for _, d := range v.Dependencies {
			declared = append(declared, v.ID+" -> "+d)
		}
	}
	sort.Strings(declared)
	for _, use := range UseSites(compiled.Contract, x) {
		listed = append(listed, use.String())
		if len(use.Sites) == 0 {
			t.Fatalf("%s has no import site", use)
		}
		for _, site := range use.Sites {
			if text, ok := files[site.File]; !ok || site.Line < 1 || site.Line > strings.Count(text, "\n")+1 || site.Import == "" {
				t.Fatalf("%s: site %+v is not a line of the tree", use, site)
			}
		}
	}
	if len(declared) == 0 || !reflect.DeepEqual(declared, listed) {
		t.Fatalf("declared %v, listed %v", declared, listed)
	}
}

func TestOneLineClassMethodAnchor(t *testing.T) {
	const text = "export class Box { open() {} }"
	c := compiled(part("app", "*"))
	c.SourceAnchors = []string{"a.ts#Box.open"}
	r := exactReport(t, c, map[string]string{"a.ts": text})
	decls, known := Symbols("a.ts", text)
	if r.Status != Verified || !known || decls["Box.open"] != 1 {
		t.Fatalf("status %s, findings %+v, unknowns %+v", r.Status, r.Findings, r.Unknown)
	}
	withBody := "export class Box { open() { ghost(); } close() {} }"
	if got := symbolNames("a.ts", withBody); !reflect.DeepEqual(got, []string{"Box", "Box.close", "Box.open"}) {
		t.Fatalf("symbols = %v", got)
	}
}

func TestRootAndDirectoryLifecycleAnchorsAreUnverified(t *testing.T) {
	files := map[string]string{"go.mod": "module example.com/app\n", "pkg/a.go": "package pkg\n"}
	for _, anchor := range []string{"", ". bogus claim", "./ nonexistent", "."} {
		t.Run(anchor, func(t *testing.T) {
			c := compiled(part("pkg", "pkg"))
			c.SourceAnchors = []string{anchor}
			report := exactReport(t, c, files)
			if report.Status != Partial || report.UnknownCounts[KindUnverifiedAnchor] != 1 {
				t.Errorf("source anchor %q: %s %+v", anchor, report.Status, report.Unknown)
			}
			snap, err := NewSnapshot(memoryTree(files))
			if err != nil {
				t.Fatal(err)
			}
			if problems := Admit(c, snap).Problems(); len(problems) == 0 {
				t.Errorf("admission accepted source anchor %q", anchor)
			}
		})
	}
	for _, source := range []string{".", "pkg"} {
		t.Run("lifecycle "+source, func(t *testing.T) {
			c := compiled(part("pkg", "pkg"))
			c.Logic = []projectcontext.Lifecycle{{ID: "L1", Component: "pkg", Source: source}}
			report := exactReport(t, c, files)
			if report.Status != Partial || report.UnknownCounts[KindUnverifiedAnchor] != 1 {
				t.Errorf("lifecycle source %q: %s %+v", source, report.Status, report.Unknown)
			}
			c.Compiled = nil
			out := syncOf(t, c, files)
			if got := out.Contract.Logic[0].Source; !strings.HasPrefix(got, NeedsReview+source+" (") {
				t.Errorf("sync did not mark lifecycle source %q: %q", source, got)
			}
			if problems := out.Admission.Problems(); len(problems) != 0 {
				t.Errorf("admission refused the generated revision: %v", problems)
			}
		})
	}
}
