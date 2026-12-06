package archconform

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// syncShop is the shop accepted as compiled, with anchors, a lifecycle and
// a quoted path, and the files it was compiled from.
func syncShop(t *testing.T) (projectcontext.Contract, map[string]string) {
	t.Helper()
	draft := anchoredShop()
	draft.Logic = []projectcontext.Lifecycle{{ID: "seed", Component: "fixtures", Source: "internal/fixtures/seed.go#Seed fills the store"}}
	contractPartFor(&draft, "api").Responsibility = "Serves orders from `internal/api/api.go`"
	files := compileFiles()
	out := compileShop(t, draft, files)
	if problems := out.Admission.Problems(); len(problems) != 0 {
		t.Fatalf("fixture refused: %v", problems)
	}
	return out.Contract, files
}

func syncOf(t *testing.T, accepted projectcontext.Contract, files map[string]string, allow ...Pair) Sync {
	t.Helper()
	out, err := SyncRevision(accepted, memoryTree(files), SyncOptions{Allow: allow})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func pairs(list []Pair) string {
	var out []string
	for _, p := range list {
		out = append(out, p.String())
	}
	return strings.Join(out, "; ")
}

func declares(c projectcontext.Contract, from, to string) bool {
	v := contractPartFor(&c, from)
	for _, d := range v.Dependencies {
		if d == to {
			return true
		}
	}
	return false
}

func TestSyncOfAnUnchangedTreeChangesNothing(t *testing.T) {
	accepted, files := syncShop(t)
	out := syncOf(t, accepted, files)
	if out.Changed || out.Adopted || len(out.NewUses) != 0 || out.Contract.Revision != accepted.Revision+1 {
		t.Fatalf("unchanged tree: %+v", out)
	}
	if same, differences := SameFacts(accepted, out.Contract); !same {
		t.Fatalf("facts differ: %v", differences)
	}
	if problems := out.Admission.Problems(); len(problems) != 0 || out.Report.Status == Drifted {
		t.Fatalf("revision of an unchanged tree: %v %s", problems, out.Report.Status)
	}
	if digest, _ := accepted.CanonicalDigest(); out.Contract.SupersedesDigest != digest {
		t.Fatalf("supersedes %q, accepted %q", out.Contract.SupersedesDigest, digest)
	}
}

// Marshal writes what the code decides and nothing else: a dependency no
// import uses is dropped, counts follow the files, and the grouping, the
// names and every text stay the accepted ones.
func TestSyncDropsWhatTheCodeNoLongerUses(t *testing.T) {
	accepted, files := syncShop(t)
	base, err := CheckTree(accepted, memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	files["internal/api/api_test.go"] = "package api\n"
	files["internal/store/rows.go"] = "package store\n"
	out := syncOf(t, accepted, files)
	if got := pairs(out.Dropped); got != "api -> fixtures" || !out.Changed {
		t.Fatalf("dropped = %q", got)
	}
	if !reflect.DeepEqual(out.Counts, []CountChange{{Part: "store", Was: 1, Now: 2}}) {
		t.Fatalf("counts = %+v", out.Counts)
	}
	if declares(out.Contract, "api", "fixtures") || !declares(out.Contract, "api", "store") {
		t.Fatalf("dependencies of api = %v", contractPartFor(&out.Contract, "api").Dependencies)
	}
	if len(out.Report.Sync) != 0 || len(out.Report.Findings) != 0 || out.Report.Status != base.Status {
		t.Fatalf("after the revision: %s, sync %v, failures %v (before %s)", out.Report.Status, out.Report.Sync, out.Report.Findings, base.Status)
	}
	for i, v := range accepted.Components {
		got := out.Contract.Components[i]
		if got.ID != v.ID || got.Responsibility != v.Responsibility || !reflect.DeepEqual(got.Paths, v.Paths) {
			t.Fatalf("part %s was rewritten: %+v", v.ID, got)
		}
	}
	if !strings.Contains(out.Contract.RevisionReason, "1 dependency no import uses any more is dropped") || !strings.Contains(out.Contract.RevisionReason, "1 part has a new source-file count") {
		t.Fatalf("reason = %q", out.Contract.RevisionReason)
	}
	// The revision is a fixed point: syncing it again changes nothing.
	again := syncOf(t, out.Contract, files)
	if again.Changed {
		t.Fatalf("a second revision still changes: %+v", again)
	}
}

// A use the accepted architecture does not allow is never written by
// Marshal: it is listed with its import sites, and it becomes a dependency
// only when the owner allows it.
func TestSyncLeavesANewUseToTheOwner(t *testing.T) {
	accepted, files := syncShop(t)
	files["internal/store/store.go"] = "package store\n\nimport \"example.com/shop/internal/api\"\n\ntype DB struct{}\n\nfunc Open() *DB { return nil }\nfunc (*DB) Query() {}\n\nvar _ = api.Serve\n"
	out := syncOf(t, accepted, files)
	if len(out.NewUses) != 1 || out.NewUses[0].String() != "store -> api" || len(out.NewUses[0].Sites) != 1 || out.NewUses[0].Sites[0].File != "internal/store/store.go" || out.NewUses[0].Sites[0].Import != "example.com/shop/internal/api" {
		t.Fatalf("new uses = %+v", out.NewUses)
	}
	if declares(out.Contract, "store", "api") || out.Changed {
		t.Fatalf("Marshal allowed a new use by itself: %v", contractPartFor(&out.Contract, "store").Dependencies)
	}
	if out.Report.Status != Drifted || findingKinds(out.Report.Findings) != "undeclared_dependency internal/store/store.gostore" {
		t.Fatalf("the check stopped naming the use: %s %s", out.Report.Status, findingKinds(out.Report.Findings))
	}
	allowed := syncOf(t, accepted, files, Pair{From: "store", To: "api"}, Pair{From: "docs", To: "api"})
	if !declares(allowed.Contract, "store", "api") || pairs(allowed.Allowed) != "store -> api" || len(allowed.NewUses) != 0 || !allowed.Changed {
		t.Fatalf("the owner's allow was not written: %+v", allowed)
	}
	if len(allowed.Report.Findings) != 0 || !strings.Contains(allowed.Contract.RevisionReason, "1 new dependency is allowed by the owner") {
		t.Fatalf("after the allow: %v %q", allowed.Report.Findings, allowed.Contract.RevisionReason)
	}
}

func TestSyncRemovesAnEmptiedPartAndAddsOneForUnownedSource(t *testing.T) {
	accepted, files := syncShop(t)
	// The fixtures are gone, with a note left behind; a new folder has code.
	delete(files, "internal/fixtures/seed.go")
	files["internal/fixtures/NOTES.md"] = "kept\n"
	files["internal/api/api_test.go"] = "package api\n"
	files["jobs/nightly/run.py"] = "import os\n"
	files["jobs/nightly/lib/util.py"] = "import os\n"
	out := syncOf(t, accepted, files)
	if !reflect.DeepEqual(out.Removed, []string{"fixtures"}) || !contractPartFor(&out.Contract, "fixtures").Removed {
		t.Fatalf("removed = %v", out.Removed)
	}
	if !reflect.DeepEqual(out.Proposed, []ProposedPart{{ID: "jobs", Path: "jobs", Files: 2}}) {
		t.Fatalf("proposed = %+v", out.Proposed)
	}
	added := contractPartFor(&out.Contract, "jobs")
	if added == nil || !reflect.DeepEqual(added.Paths, []string{"jobs"}) || added.Responsibility != "Not described: 2 Python files in jobs" || added.SourceFiles != 2 {
		t.Fatalf("added part = %+v", added)
	}
	if len(out.Contract.Logic) != 0 || !strings.Contains(strings.Join(out.NeedsReview, "\n"), "lifecycle seed belonged to the removed part fixtures") {
		t.Fatalf("lifecycle of a removed part: %v %v", out.Contract.Logic, out.NeedsReview)
	}
	if problems := out.Admission.Problems(); len(problems) != 0 || len(out.Report.Findings) != 0 {
		t.Fatalf("the revision does not hold: %v %v", problems, out.Report.Findings)
	}
	if err := projectcontext.ValidateContractRevision(accepted, out.Contract); err != nil {
		t.Fatal(err)
	}
	// Source directly in a directory whose folders are owned gets the
	// files directly in it; a file at the top is owned already by "*".
	files["internal/doc.go"] = "package internal\n"
	out = syncOf(t, accepted, files)
	var places []string
	for _, p := range out.Proposed {
		places = append(places, p.ID+"="+p.Path)
	}
	if strings.Join(places, " ") != "internal=internal/* jobs=jobs" {
		t.Fatalf("proposed = %v", places)
	}
}

func TestSyncMarksSentencesWhoseCodeIsGone(t *testing.T) {
	accepted, files := syncShop(t)
	files["internal/store/store.go"] = strings.ReplaceAll(files["internal/store/store.go"], "Query", "Fetch")
	files["internal/api/api.go"] = strings.ReplaceAll(files["internal/api/api.go"], "Query", "Fetch")
	files["internal/api/handlers.go"] = files["internal/api/api.go"]
	delete(files, "internal/api/api.go")
	out := syncOf(t, accepted, files)
	var anchors []string
	for _, a := range out.Contract.SourceAnchors {
		if strings.HasPrefix(a, NeedsReview) {
			anchors = append(anchors, a)
		}
	}
	sort.Strings(anchors)
	want := []string{
		"needs review: internal/api/api.go#Serve (no such file)",
		"needs review: internal/store/store.go#DB.Query the one query path (internal/store/store.go declares no DB.Query)",
	}
	if !reflect.DeepEqual(anchors, want) {
		t.Fatalf("marked anchors:\n got %q\nwant %q", anchors, want)
	}
	if got := contractPartFor(&out.Contract, "api").Responsibility; got != "Serves orders from internal/api/api.go" {
		t.Fatalf("responsibility = %q", got)
	}
	if len(out.NeedsReview) != 3 || !out.Changed {
		t.Fatalf("needs review = %q", out.NeedsReview)
	}
	// Submit admits the marks, and the check counts them as undecided.
	if problems := out.Admission.Problems(); len(problems) != 0 {
		t.Fatalf("the marked revision is refused: %v", problems)
	}
	if len(out.Report.Findings) != 0 || out.Report.UnknownCounts[KindUnverifiedAnchor] != 2 || out.Report.Status != Partial {
		t.Fatalf("check of the marked revision: %s %v %v", out.Report.Status, out.Report.Findings, out.Report.UnknownCounts)
	}
	if again := syncOf(t, out.Contract, files); again.Changed || len(again.NeedsReview) != 0 {
		t.Fatalf("a marked sentence was marked again: %+v", again.NeedsReview)
	}
}

func TestSyncDropsAListedFileThatMoved(t *testing.T) {
	draft := shopDraft()
	contractPartFor(&draft, "store").Paths = []string{"internal/store/store.go", "internal/store/rows.go"}
	files := compileFiles()
	files["internal/store/rows.go"] = "package store\n"
	accepted := compileShop(t, draft, files).Contract
	files["internal/api/rows.go"] = "package api\n"
	delete(files, "internal/store/rows.go")
	out := syncOf(t, accepted, files)
	if !reflect.DeepEqual(out.DroppedPaths, []string{"store: internal/store/rows.go"}) || !reflect.DeepEqual(contractPartFor(&out.Contract, "store").Paths, []string{"internal/store/store.go"}) {
		t.Fatalf("dropped paths = %v, paths = %v", out.DroppedPaths, contractPartFor(&out.Contract, "store").Paths)
	}
	if !reflect.DeepEqual(out.Counts, []CountChange{{Part: "api", Was: 2, Now: 3}, {Part: "store", Was: 2, Now: 1}}) {
		t.Fatalf("counts = %+v", out.Counts)
	}
	if len(out.Report.Findings) != 0 || out.Report.UnknownCounts[KindMissingPath] != 0 {
		t.Fatalf("after the revision: %v %v", out.Report.Findings, out.Report.UnknownCounts)
	}
	// A place that was planned and is still not built stays declared.
	planned := shopDraft()
	planned.Components = append(planned.Components, projectcontext.Component{ID: "billing", Responsibility: "Planned", Paths: []string{"services/billing"}})
	accepted = compileShop(t, planned, compileFiles()).Contract
	if out := syncOf(t, accepted, compileFiles()); out.Changed || len(out.DroppedPaths) != 0 || len(out.Removed) != 0 {
		t.Fatalf("a planned part was touched: %+v", out)
	}
}

// A legacy architecture is adopted by the same function: the revision is
// compiled, keeps what the legacy rules allowed and the code has, and leaves
// a use they did not allow to the owner.
func TestSyncAdoptsALegacyArchitecture(t *testing.T) {
	legacy := shopDraft()
	contractPartFor(&legacy, "cli").Dependencies = []string{"api", "store"}
	contractPartFor(&legacy, "api").Dependencies = []string{"store"}
	contractPartFor(&legacy, "web").Dependencies = []string{"ui"}
	legacy.SourceAnchors = []string{"internal/store/store.go:3 the DB type", "the store is small"}
	out := syncOf(t, legacy, compileFiles())
	if !out.Adopted || !out.Changed || out.Contract.Compiled == nil || out.Contract.Compiled.Engine != EngineVersion {
		t.Fatalf("adoption: %+v", out.Contract.Compiled)
	}
	if !declares(out.Contract, "api", "store") || declares(out.Contract, "api", "fixtures") || declares(out.Contract, "tools", "tablelib") {
		t.Fatalf("adopted dependencies: api %v tools %v", contractPartFor(&out.Contract, "api").Dependencies, contractPartFor(&out.Contract, "tools").Dependencies)
	}
	var left []string
	for _, use := range out.NewUses {
		left = append(left, use.String())
	}
	if strings.Join(left, "; ") != "api -> fixtures; tools -> tablelib" {
		t.Fatalf("left to the owner: %v", left)
	}
	if !reflect.DeepEqual(out.Contract.SourceAnchors, []string{"internal/store/store.go:3 the DB type", "needs review: the store is small (it names no path)"}) {
		t.Fatalf("anchors = %q", out.Contract.SourceAnchors)
	}
	if problems := out.Admission.Problems(); len(problems) != 0 {
		t.Fatalf("the adoption revision is refused: %v", problems)
	}
	// A legacy architecture that declares nothing enforced nothing: every
	// use the code has is adopted.
	bare := shopDraft()
	out = syncOf(t, bare, compileFiles())
	if len(out.NewUses) != 0 || !declares(out.Contract, "api", "fixtures") || out.Report.Status == Drifted {
		t.Fatalf("bare legacy: new uses %v, status %s", out.NewUses, out.Report.Status)
	}
}

func TestSyncIsTheSameEveryTime(t *testing.T) {
	accepted, files := syncShop(t)
	files["internal/api/api_test.go"] = "package api\n"
	files["jobs/run.py"] = "import os\n"
	delete(files, "tools/lib/table.py")
	first, err := json.Marshal(syncOf(t, accepted, files).Contract)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		again, _ := json.Marshal(syncOf(t, accepted, files).Contract)
		if string(again) != string(first) {
			t.Fatalf("run %d wrote another revision", i)
		}
	}
}

func TestSyncKeepsDependencyWhenItsSourceBecomesUnread(t *testing.T) {
	const file = "a/a.go"
	files := map[string]string{
		"go.mod": "module example.org/app\n",
		file:     "package a\nimport _ \"example.org/app/b\"\n",
		"b/b.go": "package b\n",
	}
	draft := compiled(part("a", "a"), part("b", "b"))
	accepted, err := Compile(draft, memoryTree(files))
	if err != nil || !declares(accepted.Contract, "a", "b") {
		t.Fatalf("fixture did not compile its dependency: %v", err)
	}
	// The filesystem reader reports the same reason after padding a/a.go
	// beyond 16 MiB without changing the import.
	tree := memoryTree(files)
	tree.ReadImports = func(paths []string, visit func(path, text, unread string)) error {
		for _, p := range paths {
			if p == file {
				visit(p, "", "larger than 16 MiB")
			} else {
				visit(p, files[p], "")
			}
		}
		return nil
	}
	out, err := SyncRevision(accepted.Contract, tree, SyncOptions{})
	if err != nil || !declares(out.Contract, "a", "b") || len(out.Dropped) != 0 || len(out.Report.Sync) != 0 ||
		out.Report.Status != Partial || len(out.Report.Unknown) != 1 || out.Report.Unknown[0].Kind != KindUnread ||
		out.Report.Unknown[0].File != file || out.Report.Unknown[0].Reason != "larger than 16 MiB" {
		t.Fatalf("unread import evidence: dropped=%v dependencies=%v status=%s unknown=%v err=%v", out.Dropped, declares(out.Contract, "a", "b"), out.Report.Status, out.Report.Unknown, err)
	}
	if !reflect.DeepEqual(out.Contract.Connections, accepted.Contract.Connections) {
		t.Fatalf("import connection changed: %+v", out.Contract.Connections)
	}
}

func TestSyncLegacySharedPathPreservesChildContainment(t *testing.T) {
	child := part("child", "shared/child")
	child.Parent = "parent"
	accepted := projectcontext.Contract{ID: "fixture", Revision: 1, Components: []projectcontext.Component{
		part("first", "shared"), part("parent", "shared", "fallback"), child,
	}}
	out := syncOf(t, accepted, map[string]string{
		"shared/s.go":       "package shared\n",
		"fallback/f.go":     "package fallback\n",
		"shared/child/c.go": "package child\n",
	})
	if why := projectcontext.HierarchyProblem(out.Contract.Components); why != "" {
		t.Errorf("adoption broke containment: %s", why)
	}
	if len(NewMap(out.Contract).Ties()) != 0 && (out.Report.Status == Verified || len(out.Admission.Problems()) == 0) {
		t.Fatalf("adoption hides shared path: status=%s problems=%v", out.Report.Status, out.Admission.Problems())
	}
}

func TestSyncKeepsPathsRequiredByPlannedChildren(t *testing.T) {
	parent := part("parent", "pkg", "extra")
	parent.SourceFiles = 1
	child := part("child", "extra/sub")
	child.Parent = "parent"
	c := compiled(parent, child)
	out := syncOf(t, c, map[string]string{"go.mod": "module example.com/app\n", "pkg/a.go": "package pkg\n"})
	if len(out.DroppedPaths) != 0 || projectcontext.HierarchyProblem(out.Contract.Components) != "" {
		t.Fatalf("sync broke the planned hierarchy: dropped %v, parts %+v", out.DroppedPaths, out.Contract.Components)
	}
}

func TestSyncAdoptionKeepsAnActivePartWithOnlyDuplicatedTiedPaths(t *testing.T) {
	c := compiled(part("first", "pkg"), part("second", "pkg", "pkg"))
	c.Compiled = nil
	out := syncOf(t, c, map[string]string{"go.mod": "module example.com/app\n", "pkg/a.go": "package pkg\n"})
	if got := contractPartFor(&out.Contract, "second").Paths; len(got) == 0 {
		t.Fatalf("adoption emptied the second part: %+v", out.Contract.Components)
	}
	if len(out.Admission.Problems()) == 0 {
		t.Fatal("adoption resolved a tie without another path to keep")
	}
}

func TestSyncAdoptionRetainsDirectoryPathAboveDottedChild(t *testing.T) {
	child := part("child", "pkg/sub.v2")
	child.Parent = "second"
	c := compiled(part("first", "pkg"), part("second", "pkg", "pkg/*"), child)
	c.Compiled = nil
	out := syncOf(t, c, map[string]string{
		"go.mod": "module example.com/app\n", "pkg/a.go": "package pkg\n", "pkg/sub.v2/b.go": "package sub\n",
	})
	if len(out.DroppedPaths) > 0 || out.Admission.Hierarchy != "" {
		t.Fatalf("sync broke the hierarchy: dropped %v, hierarchy %q", out.DroppedPaths, out.Admission.Hierarchy)
	}
}
