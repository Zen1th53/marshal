//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/archtree"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// compileFixture is the conformance project with an entry point in the
// repository root and a script folder, and a draft of its next revision as a
// model would type it.
func compileFixture(t *testing.T) (*Runtime, string, projectcontext.Contract) {
	t.Helper()
	r, dir := conformanceRuntime(t, true)
	writeRepoFile(t, dir, "main.go", "package main\n\nimport \"example.com/shop/internal/api\"\n\nvar _ = api.Y\n")
	writeRepoFile(t, dir, ".tools/gen.py", "import os\n")
	gitTest(t, dir, "add", "main.go", ".tools/gen.py")
	gitTest(t, dir, "commit", "-m", "entry point and tools")
	return r, dir, compiledRevision(t, r)
}

func contractPart(c *projectcontext.Contract, id string) *projectcontext.Component {
	for i := range c.Components {
		if c.Components[i].ID == id {
			return &c.Components[i]
		}
	}
	return nil
}

func contractUses(c projectcontext.Contract) string {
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

func compileDraft(t *testing.T, r *Runtime, draft projectcontext.Contract) (projectcontext.Contract, *archconform.Compilation) {
	t.Helper()
	compiled, compilation, err := r.CompileProjectContractDraft(t.Context(), r.ExplicitDependencyDraft(t.Context(), draft))
	if err != nil {
		t.Fatal(err)
	}
	return compiled, compilation
}

// Marshal writes the structural facts of a submitted draft from the code on
// disk. What the model typed for them is replaced, its own connections stay
// as runtime connections, and the result passes every submit rule and is
// stable when it is checked again at registration and at acceptance.
func TestSubmitCompilesTheDraftFromTheCode(t *testing.T) {
	r, _, draft := compileFixture(t)
	ctx := t.Context()
	// The model typed a dependency the code does not have, left out the ones
	// it has, typed the facts only Marshal writes, and stated two connections.
	contractPart(&draft, "api").Dependencies = nil
	contractPart(&draft, "store").Dependencies = []string{"api"}
	contractPart(&draft, "store").SourceFiles = 40
	draft.Compiled = &projectcontext.Compiled{Engine: 7, Snapshot: "typed"}
	draft.Connections = []projectcontext.Connection{
		{From: "web", To: "api", Carries: "orders as JSON", Protocol: "HTTP", Access: "RW"},
		{From: "api", To: "store", Carries: "rows", Protocol: "SQL", Access: "RW"},
		{From: "store", To: "api", Carries: "typed as an import", Kind: projectcontext.ConnectionImport},
	}
	compiled, compilation := compileDraft(t, r, draft)
	if compilation == nil {
		t.Fatal("a new draft was not compiled")
	}
	if got, want := contractUses(compiled), "api -> store; root -> api"; got != want {
		t.Fatalf("dependencies = %q, want %q", got, want)
	}
	var added, dropped []string
	for _, p := range compilation.Added {
		added = append(added, p.String())
	}
	for _, p := range compilation.Dropped {
		dropped = append(dropped, p.String())
	}
	if strings.Join(added, "; ") != "api -> store; root -> api" || strings.Join(dropped, "; ") != "store -> api" {
		t.Fatalf("added = %v dropped = %v", added, dropped)
	}
	if compiled.Compiled == nil || compiled.Compiled.Engine != archconform.EngineVersion || !strings.HasPrefix(compiled.Compiled.Snapshot, "sha256:") {
		t.Fatalf("mark = %+v", compiled.Compiled)
	}
	for id, want := range map[string]int{"api": 1, "store": 1, "root": 1, "tools": 1, "web": 0} {
		if got := contractPart(&compiled, id).SourceFiles; got != want {
			t.Errorf("%s has %d source files, want %d", id, got, want)
		}
	}
	var connections []string
	for _, conn := range compiled.Connections {
		connections = append(connections, fmt.Sprintf("%s->%s %s %q", conn.From, conn.To, conn.Kind, conn.Carries))
	}
	want := []string{`api->store import "X"`, `api->store runtime "rows"`, `root->api import "Y"`, `web->api runtime "orders as JSON"`}
	if strings.Join(connections, "\n") != strings.Join(want, "\n") {
		t.Fatalf("connections:\n%s\nwant\n%s", strings.Join(connections, "\n"), strings.Join(want, "\n"))
	}
	if compilation.Report.Status == archconform.Drifted || len(compilation.Report.Findings) != 0 {
		t.Fatalf("a compiled draft fails its own check: %v", compilation.Report.Findings)
	}
	// Every later rule of submit holds on the compiled draft.
	if err := ValidateContractQuality(compiled, nil); err != nil {
		t.Fatalf("quality: %v", err)
	}
	if err := ValidateContractDrawable(compiled); err != nil {
		t.Fatalf("drawable: %v", err)
	}
	if _, err := compiled.Canonical(); err != nil {
		t.Fatalf("canonical: %v", err)
	}
	if err := r.ValidateCompiledProjectContract(ctx, compiled, compilation); err != nil {
		t.Fatalf("submit rules: %v", err)
	}
	// Registration and acceptance read the tree themselves.
	if err := r.ValidateProjectContractSubmission(ctx, compiled); err != nil {
		t.Fatalf("registration: %v", err)
	}
	// Compiling the compiled draft again changes nothing.
	again, second := compileDraft(t, r, compiled)
	a, _ := json.Marshal(compiled)
	b, _ := json.Marshal(again)
	if string(a) != string(b) || len(second.Added)+len(second.Dropped) != 0 {
		t.Fatalf("compiling again changed the draft:\n%s\n%s", a, b)
	}
	// Once accepted, a retry of exactly that contract is returned as it is.
	accepted := acceptWatchContract(t, r, compiled, "compiled")
	retry, none, err := r.CompileProjectContractDraft(ctx, r.ExplicitDependencyDraft(ctx, accepted))
	if err != nil || none != nil {
		t.Fatalf("a retry of the accepted contract was compiled again: %v %v", none, err)
	}
	if da, _ := accepted.CanonicalDigest(); func() string { d, _ := retry.CanonicalDigest(); return d }() != da {
		t.Fatal("the retry is not the accepted contract")
	}
	// The whole-tree check of the fresh architecture is not DRIFTED.
	gitTest(t, r.ProjectRoot(), "status", "--short")
	report, err := r.ArchitectureCheck(ctx, "HEAD")
	if err != nil || report.Status == archconform.Drifted || len(report.Findings) != 0 {
		t.Fatalf("a freshly compiled architecture reads %s: %v %v", report.Status, report.Findings, err)
	}
}

// At registration and at acceptance a compiled draft is held to the facts
// Marshal wrote into it. An edit that changes no fact passes; a new use, a
// use that is gone, a source file more or a file nobody owns refuses the
// activation and says what differs.
func TestAcceptanceHoldsACompiledArchitectureToItsFacts(t *testing.T) {
	r, dir, draft := compileFixture(t)
	ctx := t.Context()
	compiled, _ := compileDraft(t, r, draft)
	check := func(name, want string) {
		t.Helper()
		err := r.validateContractAtActivation(ctx, compiled)
		switch {
		case want == "" && err != nil:
			t.Fatalf("%s refused the activation: %v", name, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "changed since this architecture was submitted")):
			t.Fatalf("%s: err = %v, want %q", name, err, want)
		}
	}
	check("the unchanged tree", "")
	writeRepoFile(t, dir, "README.md", "# shop\n")
	writeRepoFile(t, dir, "internal/store/s.go", "package store\n\n// X is the only row.\nvar X = 2\n")
	check("an edit that changes no fact", "")
	writeRepoFile(t, dir, "internal/store/s.go", storeUsesAPI)
	check("a new use", "the code now uses store -> api")
	writeRepoFile(t, dir, "internal/store/s.go", "package store\nvar X = 1\n")
	writeRepoFile(t, dir, "internal/api/h.go", "package api\n\nvar Y = 1\n")
	check("a use that is gone", "the code no longer uses api -> store")
	writeRepoFile(t, dir, "internal/api/h.go", "package api\nimport \"example.com/shop/internal/store\"\nvar _ = store.X\n")
	writeRepoFile(t, dir, "internal/api/more.go", "package api\n")
	check("one more source file", "part api has 2 source file(s), not 1")
	gitTest(t, dir, "clean", "-q", "-f", "internal/api/more.go")
	writeRepoFile(t, dir, "jobs/run.py", "import os\n")
	check("source nobody owns", "jobs/run.py")
	gitTest(t, dir, "clean", "-q", "-fd", "jobs")
	check("the restored tree", "")
}

// The owner accepts a plan before the work exists: a planned dependency lets
// an Auto task build the use, hand it in and merge it, and the whole-tree
// check after the merge is not DRIFTED. The next compile turns the plan into
// a dependency. Without the plan the same change is returned.
func TestPlannedDependencyLetsAutoBuildTheUse(t *testing.T) {
	change := func(t *testing.T, plan bool) (*Runtime, string, error, architectureGate, projectcontext.Contract) {
		t.Helper()
		r, dir, draft := compileFixture(t)
		s := &MarshalService{runtime: r, Repository: dir}
		if plan {
			contractPart(&draft, "store").PlannedDependencies = []string{"api"}
		}
		compiled, compilation := compileDraft(t, r, draft)
		if plan && (len(compilation.Planned) != 1 || compilation.Planned[0].String() != "store -> api") {
			t.Fatalf("planned = %v", compilation.Planned)
		}
		accepted := acceptWatchContract(t, r, compiled, "plan")
		base := gitTest(t, dir, "rev-parse", "HEAD")
		writeRepoFile(t, dir, "internal/store/s.go", storeUsesAPI)
		gitTest(t, dir, "commit", "-am", "store uses api")
		head := gitTest(t, dir, "rev-parse", "HEAD")
		handIn := autoHandIn(t, s, marshal.Task{BaseCommit: base, Components: []string{"store"}}, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"internal/store/s.go"}})
		gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
		if err != nil {
			t.Fatal(err)
		}
		return r, dir, handIn, gate, accepted
	}
	r, _, handIn, gate, accepted := change(t, true)
	if handIn != nil || len(gate.Blocking) != 0 {
		t.Fatalf("a planned use was returned: %v %v", handIn, gate.Blocking)
	}
	report, err := r.ArchitectureCheck(t.Context(), "HEAD")
	if err != nil || report.Status == archconform.Drifted {
		t.Fatalf("after the merge the architecture reads %s: %v %v", report.Status, report.Findings, err)
	}
	// The task that builds it is told it may use the part.
	brief, err := archconform.TaskSlice(accepted, []string{"store"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(strings.Fields(brief), ""), `"may_use":["api"]`) {
		t.Fatalf("task slice does not allow the planned use:\n%s", brief)
	}
	next := accepted
	next.Revision++
	_, compilation := compileDraft(t, r, next)
	if len(compilation.Built) != 1 || compilation.Built[0].String() != "store -> api" || len(compilation.Planned) != 0 {
		t.Fatalf("built = %v planned = %v", compilation.Built, compilation.Planned)
	}
	if !strings.Contains(contractUses(compilation.Contract), "store -> api") {
		t.Fatalf("dependencies = %s", contractUses(compilation.Contract))
	}
	_, _, handIn, gate, _ = change(t, false)
	if handIn == nil || !strings.Contains(handIn.Error(), "part store uses part api") || len(gate.Blocking) != 1 {
		t.Fatalf("an unplanned use passed: %v %v", handIn, gate.Blocking)
	}
}

// A first architecture describes code that exists: a dependency a model
// types for it is replaced by what the code has, and nothing becomes planned
// by itself. A path listed twice is refused with both parts named.
func TestBaselineDraftKeepsNoTypedDependency(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, "go.mod", "module example.com/shop\n")
	writeRepoFile(t, root, "internal/api/h.go", "package api\nimport \"example.com/shop/internal/store\"\nvar _ = store.X\n")
	writeRepoFile(t, root, "internal/store/s.go", "package store\nvar X = 1\n")
	writeRepoFile(t, root, "docs/guide.md", "# guide\n")
	draft := projectcontext.Contract{ID: "shop", Revision: 1, ExplicitDependencies: true, Compiled: &projectcontext.Compiled{Engine: archconform.EngineVersion}, Components: []projectcontext.Component{
		{ID: "api", Responsibility: "HTTP", Paths: []string{"internal/api"}, Dependencies: []string{"docs"}},
		{ID: "store", Responsibility: "Data", Paths: []string{"internal/store"}, Dependencies: []string{"api", "docs"}},
		{ID: "docs", Responsibility: "Guides", Paths: []string{"docs"}},
	}}
	compile := func(c projectcontext.Contract) archconform.Compilation {
		t.Helper()
		tree, err := archtree.WorkingTree(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		out, err := archconform.Compile(c, tree)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := compile(draft)
	if got := contractUses(out.Contract); got != "api -> store" || len(out.Planned) != 0 || len(out.Dropped) != 3 {
		t.Fatalf("dependencies = %q planned = %v dropped = %v", got, out.Planned, out.Dropped)
	}
	if err := validateProjectBaseline(t.Context(), root, out.Contract, &out); err != nil {
		t.Fatalf("a covering baseline was refused: %v", err)
	}
	draft.Components = append(draft.Components, projectcontext.Component{ID: "copy", Responsibility: "Copy", Paths: []string{"internal/api"}})
	twice := compile(draft)
	err := validateProjectBaseline(t.Context(), root, twice.Contract, &twice)
	if err == nil || !strings.Contains(err.Error(), `path "internal/api" is listed by two parts, "api" and "copy"`) {
		t.Fatalf("a path listed twice passed: %v", err)
	}
}

// The submit answer says what Marshal wrote: counts and the first entries of
// each list, always inside the answer's page bound.
func TestSubmitAnswerSaysWhatMarshalWrote(t *testing.T) {
	receipt, _ := json.Marshal(MCPProjectContractReceipt{OccurrenceID: "mcp:1", State: "pending_permission", Contract: projectcontext.ContractRef{ID: "shop", Revision: 2, Digest: "sha256:" + strings.Repeat("a", 64)}})
	var c archconform.Compilation
	c.Dependencies = 400
	for i := 0; i < 200; i++ {
		c.Added = append(c.Added, archconform.Pair{From: fmt.Sprintf("part-with-a-long-name-%03d", i), To: "another-part-with-a-long-name"})
		c.Dropped = append(c.Dropped, archconform.Pair{From: fmt.Sprintf("typed-%03d", i), To: "nothing-behind-it"})
	}
	c.Planned = []archconform.Pair{{From: "store", To: "api"}}
	c.Report.Status = archconform.Partial
	c.Report.UnknownCounts = map[string]int{"unresolved_import": 12}
	raw, err := receiptWithCompilation(receipt, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > projectContractPageBytes {
		t.Fatalf("the answer is %d bytes, over the %d-byte page", len(raw), projectContractPageBytes)
	}
	var got MCPProjectContractReceipt
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	m := got.Compiled
	if m == nil || m.Added != 200 || m.Dropped != 200 || m.Planned != 1 || m.Dependencies != 400 || m.Status != "PARTIAL" || len(m.AddedFirst) == 0 || len(m.AddedFirst) > 6 || m.PlannedFirst[0] != "store -> api" || m.Unknown["unresolved_import"] != 12 {
		t.Fatalf("compilation = %+v", m)
	}
	if !strings.Contains(m.Note, "planned_dependencies") || got.OccurrenceID != "mcp:1" || got.State != "pending_permission" {
		t.Fatalf("receipt = %s", raw)
	}
}

func TestArchitectureAcceptanceChecksHiddenIndexEdits(t *testing.T) {
	for _, flag := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(flag, func(t *testing.T) {
			r, dir, draft := compileFixture(t)
			gitTest(t, dir, "update-index", flag, "internal/store/s.go")
			compiled, _ := compileDraft(t, r, draft)
			if strings.Contains(contractUses(compiled), "store -> api") {
				t.Fatal("fixture already uses api")
			}
			writeRepoFile(t, dir, "internal/store/s.go", storeUsesAPI)
			again, _ := compileDraft(t, r, draft)
			if !strings.Contains(contractUses(again), "store -> api") {
				t.Fatal("working-tree code was not read")
			}
			if compiled.Compiled.Snapshot == again.Compiled.Snapshot {
				t.Error("different import facts have the same digest")
			}
			if err := r.validateContractAtActivation(t.Context(), compiled); err == nil || !strings.Contains(err.Error(), "store -> api") {
				t.Errorf("stale draft was not refused for the new edge: %v", err)
			}
		})
	}
}
