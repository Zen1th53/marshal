//go:build !governed

package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// compiledRevision is the next revision of the accepted fixture contract,
// held to the exact rules, with parts for the repository root's own files
// and for a tools folder.
func compiledRevision(t *testing.T, r *Runtime) projectcontext.Contract {
	t.Helper()
	accepted, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	next := accepted.Contract
	next.Components = append([]projectcontext.Component(nil), accepted.Contract.Components...)
	next.Components = append(next.Components,
		projectcontext.Component{ID: "root", Responsibility: "Entry point", Paths: []string{"*"}},
		projectcontext.Component{ID: "tools", Responsibility: "Scripts", Paths: []string{".tools"}})
	next.Revision++
	next.SupersedesDigest = accepted.Digest
	next.RevisionReason = "exact rules"
	next.ExplicitDependencies = true
	next.Compiled = &projectcontext.Compiled{Engine: archconform.EngineVersion}
	return next
}

// A new draft is marked compiled, so it is held to the exact rules; a retry
// of an architecture accepted under the earlier rules keeps them.
func TestNewDraftsAreCompiledAndLegacyRetriesStayLegacy(t *testing.T) {
	r, _ := conformanceRuntime(t, true)
	accepted, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	if retry := r.ExplicitDependencyDraft(t.Context(), accepted.Contract); retry.Compiled != nil {
		t.Fatal("a retry of the accepted legacy architecture was marked compiled")
	}
	next := accepted.Contract
	next.Revision++
	next.SupersedesDigest = accepted.Digest
	next.RevisionReason = "new draft"
	// A value a model types is replaced by Marshal's own.
	next.Compiled = &projectcontext.Compiled{Engine: 99, Snapshot: "typed"}
	draft := r.ExplicitDependencyDraft(t.Context(), next)
	if draft.Compiled == nil || draft.Compiled.Engine != archconform.EngineVersion || draft.Compiled.Snapshot != "" || !draft.ExplicitDependencies {
		t.Fatalf("draft mark = %+v", draft.Compiled)
	}
}

// Submit refuses a compiled draft that names a path in two parts (both are
// named) or leaves source without an owner. Scope is decided by evidence:
// fixture and dot-directories hold source, a Go vendor tree and installed
// packages do not.
func TestCompiledDraftIsHeldToExactOwnershipAtSubmit(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	next := compiledRevision(t, r)
	writeRepoFile(t, dir, "main.go", "package main\n")
	writeRepoFile(t, dir, ".tools/gen.py", "import os\n")
	writeRepoFile(t, dir, "vendor/modules.txt", "# example.com/dep v1.0.0\n")
	writeRepoFile(t, dir, "vendor/example.com/dep/d.go", "package dep\n")
	writeRepoFile(t, dir, "web/node_modules/lib/index.js", "module.exports = 1\n")
	if err := r.ValidateProjectContractSubmission(t.Context(), next); err != nil {
		t.Fatalf("a covering compiled draft was refused: %v", err)
	}
	// The same tree under the legacy rules needs no owner for the dot
	// directory, and the root file is named by its path there.
	writeRepoFile(t, dir, "internal/store/testdata/fixture.go", "package fixture\n")
	if err := r.ValidateProjectContractSubmission(t.Context(), next); err != nil {
		t.Fatalf("a fixture below an owned directory is owned: %v", err)
	}
	writeRepoFile(t, dir, "testdata/loose.go", "package loose\n")
	err := r.ValidateProjectContractSubmission(t.Context(), next)
	if err == nil || !strings.Contains(err.Error(), "testdata/loose.go") || !strings.Contains(err.Error(), "add component paths covering testdata") {
		t.Fatalf("uncovered fixture source passed: %v", err)
	}
	next.Components = append(next.Components, projectcontext.Component{ID: "fixtures", Responsibility: "Fixtures", Paths: []string{"testdata"}})
	if err := r.ValidateProjectContractSubmission(t.Context(), next); err != nil {
		t.Fatalf("covering the fixture was refused: %v", err)
	}
	next.Components = append(next.Components, projectcontext.Component{ID: "copy", Responsibility: "Copy", Paths: []string{"internal/api"}})
	err = r.ValidateProjectContractSubmission(t.Context(), next)
	if err == nil || !strings.Contains(err.Error(), `path "internal/api" is listed by two parts, "api" and "copy"`) {
		t.Fatalf("a path listed twice passed: %v", err)
	}
}

// An accepted compiled architecture is checked under the exact rules by the
// whole-tree check and by the gates: an import is charged to the owner of a
// file that exists, never to the part above a missing one; the repository
// root's own files are a part; and a part that loses every file is emptied.
func TestCompiledArchitectureGatesUseTheExactRules(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	legacy, err := r.ArchitectureCheck(t.Context(), "HEAD")
	if err != nil || !legacy.Legacy {
		t.Fatalf("the fixture's architecture is legacy: %+v %v", legacy.Legacy, err)
	}
	writeRepoFile(t, dir, "main.go", "package main\n\nimport \"example.com/shop/internal/api\"\n\nvar _ = api.Y\n")
	writeRepoFile(t, dir, ".tools/gen.py", "import os\n")
	gitTest(t, dir, "add", "main.go", ".tools/gen.py")
	gitTest(t, dir, "commit", "-m", "entry point and tools")
	acceptWatchContract(t, r, compiledRevision(t, r), "exact")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	report, err := r.ArchitectureCheck(t.Context(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if report.Legacy || report.Status != archconform.Drifted || len(report.Edges) != 1 || report.Edges[0].Part != "root" || report.Edges[0].Uses != "api" {
		t.Fatalf("exact report = %+v", report)
	}
	// A use of a package that is not there is undecided, not a use of the
	// part above it; under the legacy rules it was charged to "api".
	writeRepoFile(t, dir, "internal/store/s.go", "package store\n\nimport \"example.com/shop/internal/api/generated\"\n\nvar X = generated.Z\n")
	gitTest(t, dir, "commit", "-am", "store uses generated code that is not in the tree")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	if err := autoHandIn(t, s, marshal.Task{Components: []string{"store"}}, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"internal/store/s.go"}}); err != nil {
		t.Fatalf("a missing target was charged to a part: %v", err)
	}
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil || len(gate.Blocking) != 0 {
		t.Fatalf("a missing target blocked the change: %v %v", gate.Blocking, err)
	}
	// A use of a file that exists is charged to its owner.
	writeRepoFile(t, dir, "internal/store/s.go", storeUsesAPI)
	gitTest(t, dir, "commit", "-am", "store uses api")
	head = gitTest(t, dir, "rev-parse", "HEAD")
	err = autoHandIn(t, s, marshal.Task{Components: []string{"store"}}, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"internal/store/s.go"}})
	if err == nil || !strings.Contains(err.Error(), "part store uses part api") {
		t.Fatalf("hand-in err = %v", err)
	}
	gate, err = r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil || len(gate.Blocking) != 1 || !strings.Contains(gate.Blocking[0], "part store uses part api") {
		t.Fatalf("change gate = %v %v", gate.Blocking, err)
	}
	// The root part's use was there at the base: it is not this change's.
	for _, text := range gate.Blocking {
		if strings.Contains(text, "part root") {
			t.Fatalf("drift present at the base was charged to the change: %s", text)
		}
	}
	// New source in a dot-directory nobody owns is held to the ownership
	// rule, and a part that loses its only file is emptied. The root part
	// ("*") keeps go.mod, so losing main.go does not empty it.
	writeRepoFile(t, dir, ".ci/check.py", "import os\n")
	gitTest(t, dir, "add", ".ci/check.py")
	gitTest(t, dir, "rm", "-q", "main.go", ".tools/gen.py")
	gitTest(t, dir, "commit", "-m", "ci script, no entry point, no tools")
	head = gitTest(t, dir, "rev-parse", "HEAD")
	gate, err = r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(gate.Blocking, "\n")
	if !strings.Contains(text, ".ci/check.py belongs to no part") || !strings.Contains(text, "part tools has no file left") || strings.Contains(text, "part root has no file left") {
		t.Fatalf("change gate = %s", text)
	}
	err = autoHandIn(t, s, marshal.Task{BaseCommit: base, Components: []string{"root", "tools"}}, marshal.HandIn{ResultCommit: head, FilesTouched: []string{".ci/check.py", "main.go", ".tools/gen.py"}})
	if err == nil || !strings.Contains(err.Error(), ".ci/check.py") || !strings.Contains(err.Error(), "part tools has no file left") {
		t.Fatalf("hand-in err = %v", err)
	}
}
