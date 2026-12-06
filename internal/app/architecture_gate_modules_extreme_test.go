//go:build !governed

package app

import (
	"sort"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// autoHandIn runs the production hand-in check of an Auto run and returns
// its refusal.
func autoHandIn(t *testing.T, s *MarshalService, task marshal.Task, h marshal.HandIn) error {
	t.Helper()
	_, err := s.architectureHandInForRun(t.Context(), marshal.Run{}, task, h)
	return err
}

const storeUsesAPI = "package store\nimport \"example.com/shop/internal/api\"\nvar X = 1\nvar _ = api.Y\n"

// Fault injection: a repository whose only go.mod is nested resolves Go
// imports by that module in the gates, as the whole-tree check does, so a
// forbidden use is returned instead of passing unchecked.
func TestGatesResolveNestedGoModules(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	gitTest(t, dir, "rm", "-q", "go.mod")
	writeRepoFile(t, dir, "internal/go.mod", "module example.com/shop/internal\n\ngo 1.26\n")
	gitTest(t, dir, "add", "internal/go.mod")
	gitTest(t, dir, "commit", "-m", "nested module only")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "internal/store/s.go", storeUsesAPI)
	gitTest(t, dir, "commit", "-am", "store uses api")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "use", BaseCommit: base, Components: []string{"store"}}
	h := marshal.HandIn{BaseCommit: base, ResultCommit: head, FilesTouched: []string{"internal/store/s.go"}}
	if err := autoHandIn(t, s, task, h); err == nil || !strings.Contains(err.Error(), "part store uses part api") {
		t.Fatalf("nested-module use passed the hand-in: %v", err)
	}
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil || !strings.Contains(strings.Join(gate.Blocking, "\n"), "part store uses part api") {
		t.Fatalf("nested-module use passed the merge gate: %+v %v", gate.Blocking, err)
	}
	if report, err := r.ArchitectureCheck(t.Context(), head); err != nil || report.Status != archconform.Drifted {
		t.Fatalf("tree status = %+v %v", report.Status, err)
	}
}

// Fault injection: Go source that no go.mod resolves is undecided. A changed
// file of that kind returns Auto work; Manual only records it.
func TestGatesBlockGoSourceNoModuleResolves(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	gitTest(t, dir, "rm", "-q", "go.mod")
	gitTest(t, dir, "commit", "-m", "no module")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "internal/store/s.go", storeUsesAPI)
	gitTest(t, dir, "commit", "-am", "store uses api")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "use", BaseCommit: base, Components: []string{"store"}}
	h := marshal.HandIn{BaseCommit: base, ResultCommit: head, FilesTouched: []string{"internal/store/s.go"}}
	if err := autoHandIn(t, s, task, h); err == nil || !strings.Contains(err.Error(), "no go.mod resolves its imports") {
		t.Fatalf("Go source with no module passed the hand-in: %v", err)
	}
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil || !strings.Contains(strings.Join(gate.Blocking, "\n"), "no go.mod resolves its imports") {
		t.Fatalf("Go source with no module passed the merge gate: %+v %v", gate.Blocking, err)
	}
	outcome, err := s.architectureHandInForRun(t.Context(), manualRun(), task, h)
	if err != nil || !outcome.RecordOnly || !strings.Contains(strings.Join(outcome.Findings, "\n"), "no go.mod resolves its imports") {
		t.Fatalf("Manual: %+v %v", outcome, err)
	}
}

// Fault injection: a handed-in file too large to read is undecided, never a
// file with no imports, and it is never loaded whole.
func TestGatesBlockAnOversizedChangedFile(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "internal/store/big.go", storeUsesAPI+"// "+strings.Repeat("x", conformanceByteLimit)+"\n")
	gitTest(t, dir, "add", "internal/store/big.go")
	gitTest(t, dir, "commit", "-m", "big")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "big", BaseCommit: base, Components: []string{"store"}}
	h := marshal.HandIn{BaseCommit: base, ResultCommit: head, FilesTouched: []string{"internal/store/big.go"}}
	if err := autoHandIn(t, s, task, h); err == nil || !strings.Contains(err.Error(), "internal/store/big.go could not be read") {
		t.Fatalf("oversized file passed the hand-in: %v", err)
	}
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil || !strings.Contains(strings.Join(gate.Blocking, "\n"), "big.go could not be read") {
		t.Fatalf("oversized file passed the merge gate: %+v %v", gate.Blocking, err)
	}
	blobs, err := readArchitectureBlobs(t.Context(), dir, head, []string{"internal/store/big.go", "internal/store/s.go", "internal/missing.go"}, conformanceByteLimit)
	if err != nil || blobs.Unread["internal/store/big.go"] == "" || blobs.Texts["internal/store/s.go"] == "" || len(blobs.Texts) != 1 || len(blobs.Unread) != 1 {
		t.Fatalf("blobs = %d texts %v unread, %v", len(blobs.Texts), blobs.Unread, err)
	}
}

// Changed files that do not fit one read are read in further rounds: each
// file is still checked exactly once, whatever the budget.
func TestGateReadsLargeChangesInRounds(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	pad := "// " + strings.Repeat("x", 4000) + "\n"
	files := []string{"internal/store/a.go", "internal/store/b.go", "internal/store/c.go", "internal/store/notes.txt", "outside/d.go"}
	for _, f := range files[:3] {
		writeRepoFile(t, dir, f, storeUsesAPI+pad)
	}
	writeRepoFile(t, dir, files[3], "notes\n")
	writeRepoFile(t, dir, files[4], "package outside\n"+pad)
	gitTest(t, dir, "add", "-A", "internal", "outside")
	gitTest(t, dir, "commit", "-m", "three files use api")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	accepted, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	m := archconform.NewMap(accepted.Contract)
	_, modules, err := architectureCommitModules(t.Context(), dir, head)
	if err != nil {
		t.Fatal(err)
	}
	list := func() string {
		findings, unknowns, err := architectureCheckFiles(t.Context(), dir, m, head, files, nil, modules)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range append(findings, unknowns...) {
			out = append(out, f.String())
		}
		sort.Strings(out)
		return strings.Join(out, "\n")
	}
	whole := list()
	if strings.Count(whole, "uses part api") != 3 || strings.Count(whole, "outside/d.go belongs to no part") != 1 {
		t.Fatalf("one read:\n%s", whole)
	}
	saved := architectureReadBudget
	t.Cleanup(func() { architectureReadBudget = saved })
	// Each file is larger than half the budget, so every read holds one.
	architectureReadBudget = 6000
	if rounds := list(); rounds != whole {
		t.Fatalf("in rounds:\n%s\nin one read:\n%s", rounds, whole)
	}
	blobs, rest, err := readArchitectureBlobsWithin(t.Context(), dir, head, files[:3], conformanceByteLimit, 6000)
	if err != nil || len(blobs.Texts) != 1 || len(rest) != 2 {
		t.Fatalf("one round read %d files and left %v, %v", len(blobs.Texts), rest, err)
	}
}

// A change to go.mod that keeps the module path reads only the changed
// files; one that moves it rereads every Go file on both sides.
func TestGoModEditWithTheSameModuleStaysNarrow(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	writeRepoFile(t, dir, "internal/store/s.go", storeUsesAPI)
	gitTest(t, dir, "commit", "-am", "old drift at base")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "go.mod", "module example.com/shop\n\ngo 1.26\n\nrequire example.com/dep v1.0.0\n")
	gitTest(t, dir, "commit", "-am", "add a dependency")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil || len(gate.Blocking) != 0 {
		t.Fatalf("a dependency edit blocked: %+v %v", gate.Blocking, err)
	}
}

// Emptied parts are judged by ownership, not by paths alone: a file left
// under a part's path that a more specific, unrelated part owns does not
// keep it, and a root part (".") is emptied only when no file it owns is
// left.
func TestEmptiedPartsFollowOwnership(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	c := projectcontext.Contract{Components: []projectcontext.Component{
		{ID: "root", Paths: []string{"."}},
		{ID: "outer", Paths: []string{"internal"}},
		{ID: "inner", Paths: []string{"internal/api"}},
	}}
	m := archconform.NewMap(c)
	writeRepoFile(t, dir, "internal/own.go", "package internal\n")
	writeRepoFile(t, dir, "top.go", "package top\n")
	gitTest(t, dir, "add", "internal/own.go", "top.go")
	gitTest(t, dir, "commit", "-m", "outer and root files")
	gitTest(t, dir, "rm", "-q", "internal/own.go", "internal/store/s.go")
	gitTest(t, dir, "commit", "-m", "outer loses its own files")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	emptied, err := architectureEmptiedParts(t.Context(), dir, c, m, head, []string{"internal/own.go", "internal/store/s.go"})
	if err != nil || strings.Join(emptied, ",") != "outer" {
		t.Fatalf("emptied = %v %v; internal/api/h.go belongs to inner, not outer", emptied, err)
	}
	gitTest(t, dir, "rm", "-q", "top.go", "go.mod")
	gitTest(t, dir, "commit", "-m", "root loses its own files")
	head = gitTest(t, dir, "rev-parse", "HEAD")
	if emptied, err = architectureEmptiedParts(t.Context(), dir, c, m, head, []string{"top.go"}); err != nil || strings.Join(emptied, ",") != "root" {
		t.Fatalf("root emptied = %v %v", emptied, err)
	}
	gitTest(t, dir, "revert", "--no-edit", "HEAD")
	head = gitTest(t, dir, "rev-parse", "HEAD")
	if emptied, err = architectureEmptiedParts(t.Context(), dir, c, m, head, []string{"internal/own.go"}); err != nil || strings.Join(emptied, ",") != "outer" {
		t.Fatalf("a root part with files left was emptied: %v %v", emptied, err)
	}
	_ = r
}
