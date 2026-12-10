//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/archtree"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// checkRuntime is conformanceRuntime with every part implemented and the
// accepted contract shaped by mutate.
func checkRuntime(t *testing.T, mutate func(*projectcontext.Contract)) (*Runtime, string) {
	t.Helper()
	ctx := context.Background()
	repo := runtimeRepo(t)
	if _, err := Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	r, err := OpenWithOptions(ctx, repo.Path(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	first, _ := requiredAcceptedContextFixture(t, r)
	next := first
	next.Components = []projectcontext.Component{
		{ID: "api", Responsibility: "HTTP", Paths: []string{"internal/api"}},
		{ID: "store", Responsibility: "Data", Paths: []string{"internal/store"}},
		{ID: "web", Responsibility: "Pages", Paths: []string{"web"}},
	}
	removed := first.Components[0]
	removed.Removed = true
	next.Components = append(next.Components, removed)
	mutate(&next)
	acceptWatchContract(t, r, next, "check")
	dir := r.ProjectRoot()
	writeRepoFile(t, dir, "go.mod", "module example.com/shop\n\ngo 1.26\n")
	writeRepoFile(t, dir, "internal/api/h.go", "package api\n\nimport \"example.com/shop/internal/store\"\n\nvar _ = store.X\n")
	writeRepoFile(t, dir, "internal/store/s.go", "package store\n\n// import \"example.com/shop/internal/api\" is only a comment\nvar X = 1\n")
	writeRepoFile(t, dir, "web/index.ts", "// import x from '../internal/store/s'\nexport const page = \"import y from '../internal/api/h'\"\n")
	gitTest(t, dir, "rm", "--cached", "--ignore-unmatch", "-r", ".")
	gitTest(t, dir, "add", "go.mod", "internal/api/h.go", "internal/store/s.go", "web/index.ts")
	gitTest(t, dir, "commit", "-m", "base")
	return r, dir
}

func explicitWith(deps bool) func(*projectcontext.Contract) {
	return func(c *projectcontext.Contract) {
		c.ExplicitDependencies = true
		if deps {
			c.Components[0].Dependencies = []string{"store"}
		}
	}
}

// Fault injection: an explicit contract whose parts declare no dependency
// and code that imports across parts. The empty allow-list means no edge,
// so the hand-in is returned and the tree is DRIFTED.
func TestExplicitEmptyDependencyListBlocksACrossPartImport(t *testing.T) {
	r, dir := checkRuntime(t, explicitWith(false))
	s := &MarshalService{runtime: r, Repository: dir}
	head := gitTest(t, dir, "rev-parse", "HEAD")
	err := autoHandIn(t, s, marshal.Task{Components: []string{"api"}}, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"internal/api/h.go"}})
	if err == nil || !strings.Contains(err.Error(), "part api uses part store") {
		t.Fatalf("an import across an empty allow-list was not returned: %v", err)
	}
	report, err := r.ArchitectureCheck(t.Context(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != archconform.Drifted || len(report.Findings) != 1 || report.Findings[0].Uses != "store" {
		t.Fatalf("report = %+v", report)
	}
}

func TestArchitectureCheckStatuses(t *testing.T) {
	r, dir := checkRuntime(t, explicitWith(true))
	report, err := r.ArchitectureCheck(t.Context(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	// Imports named only in comments and strings are not uses.
	if report.Status != archconform.Verified || report.InScope != 3 || report.Checked != 3 {
		t.Fatalf("report = %+v", report)
	}
	conformance, err := r.ArchitectureConformance(t.Context(), "HEAD")
	if err != nil || conformance.Status != archconform.Verified || !conformance.EnforcesDependencies || conformance.Truncated {
		t.Fatalf("conformance = %+v %v", conformance, err)
	}
	// A file too large to read leaves its rules undecided: PARTIAL, not a pass.
	writeRepoFile(t, dir, "internal/store/big.go", "package store\n\n"+strings.Repeat("// padding\n", archtree.ImportByteLimit/11+1))
	gitTest(t, dir, "add", "internal/store/big.go")
	gitTest(t, dir, "commit", "-m", "big")
	if report, err = r.ArchitectureCheck(t.Context(), "HEAD"); err != nil || report.Status != archconform.Partial || report.UnknownCounts[archconform.KindUnread] != 1 {
		t.Fatalf("report = %+v %v", report, err)
	}
	// Code that uses a part it does not depend on drifts.
	writeRepoFile(t, dir, "internal/store/s.go", "package store\n\nimport \"example.com/shop/internal/api\"\n\nvar X = 1\nvar _ = api.Y\n")
	gitTest(t, dir, "commit", "-am", "store uses api")
	if report, err = r.ArchitectureCheck(t.Context(), "HEAD"); err != nil || report.Status != archconform.Drifted {
		t.Fatalf("report = %+v %v", report, err)
	}
	if report, err = r.ArchitectureCheck(t.Context(), "HEAD~2"); err != nil || report.Status != archconform.Verified {
		t.Fatalf("an older commit: %+v %v", report, err)
	}
	if _, err = r.ArchitectureCheck(t.Context(), "--output=x"); err == nil {
		t.Fatal("an option was taken for a commit")
	}
}

func TestArchitectureCheckWithoutAcceptedArchitectureIsUnchecked(t *testing.T) {
	ctx := context.Background()
	repo := runtimeRepo(t)
	if _, err := Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	r, err := OpenWithOptions(ctx, repo.Path(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	report, err := r.ArchitectureCheck(ctx, "HEAD")
	if err != nil || report.Status != archconform.Unchecked || !strings.Contains(report.Reason, "no accepted architecture") {
		t.Fatalf("report = %+v %v", report, err)
	}
}

// Coverage holds for every revision, not only the first one, and a source
// anchor must name a file and lines that exist.
func TestEveryRevisionMustCoverTheProjectAndResolveAnchors(t *testing.T) {
	r, dir := checkRuntime(t, explicitWith(true))
	accepted, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	next := accepted.Contract
	next.Revision++
	next.SupersedesDigest = accepted.Digest
	if err := r.ValidateProjectContractSubmission(t.Context(), next); err != nil {
		t.Fatalf("a covering revision was refused: %v", err)
	}
	writeRepoFile(t, dir, "cmd/tool/main.go", "package main\n")
	err = r.ValidateProjectContractSubmission(t.Context(), next)
	if err == nil || !strings.Contains(err.Error(), "every architecture revision must cover the whole project") || !strings.Contains(err.Error(), "cmd/tool") {
		t.Fatalf("an uncovered revision was accepted: %v", err)
	}
	next.Components = append(next.Components, projectcontext.Component{ID: "tool", Responsibility: "Tool", Paths: []string{"cmd/tool"}})
	if err := r.ValidateProjectContractSubmission(t.Context(), next); err != nil {
		t.Fatalf("a revision covering the new source was refused: %v", err)
	}
	// The receipt retry of the accepted revision stays idempotent.
	if err := r.ValidateProjectContractSubmission(t.Context(), accepted.Contract); err != nil {
		t.Fatalf("retry refused: %v", err)
	}
	next.SourceAnchors = []string{"internal/store/s.go:1-4 package store", "Store keeps orders"}
	if err := r.ValidateProjectContractSubmission(t.Context(), next); err != nil {
		t.Fatalf("existing anchors refused: %v", err)
	}
	for _, fake := range []string{"internal/store/s.go:40 past the end", "internal/store/gone.go:1 no such file", "internal/store/s.go:0 line zero", "internal/store/s.go:3-1 a backwards range"} {
		next.SourceAnchors = []string{fake}
		if err := r.ValidateProjectContractSubmission(t.Context(), next); err == nil || !strings.Contains(err.Error(), "does not resolve") {
			t.Fatalf("anchor %q accepted: %v", fake, err)
		}
	}
}

func TestNewDraftsGetExplicitDependencies(t *testing.T) {
	r, _ := checkRuntime(t, func(*projectcontext.Contract) {})
	accepted, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	if retry := r.ExplicitDependencyDraft(t.Context(), accepted.Contract); retry.ExplicitDependencies {
		t.Fatal("a retry of the accepted legacy contract changed its digest")
	}
	next := accepted.Contract
	next.Revision++
	if draft := r.ExplicitDependencyDraft(t.Context(), next); !draft.ExplicitDependencies {
		t.Fatal("a new revision kept the legacy dependency rule")
	}
}

func TestManualWorkerBriefUsesEntireApprovedFileScope(t *testing.T) {
	r, dir := checkRuntime(t, func(c *projectcontext.Contract) {
		c.Components[0].Paths = []string{"internal/api/*"}
		c.Components = append(c.Components, projectcontext.Component{
			ID: "control", Responsibility: "API control", Paths: []string{"internal/api/control"},
		})
	})
	s := &MarshalService{runtime: r, Repository: dir, Store: r.store}
	task := marshal.Task{PlanTaskID: "T1", Mode: marshal.Native, Files: []string{
		"internal/api", "internal/store", "web", "unmapped",
	}}
	for _, mode := range []marshal.WorkMode{marshal.WorkModeManual, marshal.WorkModeAuto} {
		t.Run(string(mode), func(t *testing.T) {
			run := marshal.Run{Settings: marshal.Settings{WorkMode: mode}}
			bc, err := s.briefContextFromTask(t.Context(), "run", run, task, false)
			if err != nil {
				t.Fatal(err)
			}
			brief := MarshalTaskBrief(task, bc)
			if mode == marshal.WorkModeManual {
				want := "Authorized write scope (the task's complete files list): internal/api, internal/store, web, unmapped."
				if !strings.Contains(brief, want) {
					t.Fatalf("brief omits the approved scope: %s", brief)
				}
				for _, marker := range []string{"ARCHITECTURE FOR THIS TASK", "Write only inside these parts", `"task_parts"`} {
					if strings.Contains(brief, marker) {
						t.Fatalf("brief has a competing architecture restriction %q: %s", marker, brief)
					}
				}
			} else if !strings.Contains(brief, "Write only inside these parts") || !strings.Contains(brief, `"task_parts"`) {
				t.Fatalf("Auto brief lost its architecture slice: %s", brief)
			}
		})
	}
}

// Oversized architecture rules still refuse Auto and Process 05 dispatch.
func TestTooBroadTaskSliceRefusesAutoDispatchOnly(t *testing.T) {
	var paths []string
	for i := 0; i < 1400; i++ {
		paths = append(paths, "internal/generated/package-"+strings.Repeat("x", 4)+"-"+string(rune('a'+i%26))+strings.Repeat("y", i%7)+"/"+itoa(i))
	}
	r, dir := checkRuntime(t, func(c *projectcontext.Contract) {
		c.ExplicitDependencies = true
		c.Components = append(c.Components, projectcontext.Component{ID: "generated", Responsibility: "Generated code", Paths: paths})
	})
	s := &MarshalService{runtime: r, Repository: dir, Store: r.store}
	task := marshal.Task{PlanTaskID: "T1", Components: []string{"generated"}}
	if _, _, err := s.taskArchitectureSlice(t.Context(), task); !errors.Is(err, archconform.ErrTaskScopeTooBroad) {
		t.Fatalf("slice err = %v", err)
	}
	auto := marshal.Run{Settings: marshal.Settings{WorkMode: marshal.WorkModeAuto}}
	if _, err := s.briefContextFromTask(t.Context(), "run", auto, task, false); !errors.Is(err, archconform.ErrTaskScopeTooBroad) {
		t.Fatalf("auto dispatch err = %v", err)
	}
	manual := marshal.Run{Settings: marshal.Settings{WorkMode: marshal.WorkModeManual}}
	bc, err := s.briefContextFromTask(t.Context(), "run", manual, task, false)
	if err != nil || bc.ArchitectureContext != "" {
		t.Fatalf("manual dispatch: %v %q", err, bc.ArchitectureContext)
	}
	// The Process 05 brief refuses the same way.
	if _, err := r.process05Brief(t.Context(), s, "run", auto, task); !errors.Is(err, archconform.ErrTaskScopeTooBroad) {
		t.Fatalf("process 05 auto brief err = %v", err)
	}
	if text, err := r.process05Brief(t.Context(), s, "run", manual, task); err != nil || !strings.Contains(text, "TASK_SCOPE_TOO_BROAD") {
		t.Fatalf("process 05 manual brief: %v %q", err, text)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

// The conformance tool answer lists fewer items until it fits its cap; the
// status and the counts stay whole.
func TestConformanceToolAnswerFitsByListingFewer(t *testing.T) {
	report := ArchitectureConformance{Status: archconform.Drifted, Failures: 40, UnknownCounts: map[string]int{archconform.KindUnread: 30}}
	for i := 0; i < conformanceFindingLimit; i++ {
		long := strings.Repeat("deep/", 20) + strconv.Itoa(i) + ".go"
		report.Findings = append(report.Findings, archconform.Finding{Kind: archconform.KindUndeclaredDependency, File: long, Part: "api", Uses: "store", Import: "example.com/shop/" + long})
		report.Unknown = append(report.Unknown, archconform.Finding{Kind: archconform.KindUnread, File: long, Part: "api", Reason: "too large or not a regular file"})
	}
	raw, err := boundedConformanceJSON(report)
	if err != nil || len(raw) > 10<<10 {
		t.Fatalf("answer of %d bytes: %v", len(raw), err)
	}
	var got ArchitectureConformance
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != archconform.Drifted || got.Failures != 40 || len(got.Findings)+got.MoreFindings != conformanceFindingLimit || len(got.Unknown)+got.MoreUnknown != conformanceFindingLimit {
		t.Fatalf("answer = %+v", got)
	}
}

// Fault injection: an accepted architecture that cannot be read is not an
// absent one. An Auto brief is not built without it; native Manual uses
// the files approved for the task.
func TestUnreadableArchitectureFailsTheAutoBrief(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir, Store: r.store}
	task := marshal.Task{PlanTaskID: "T1", Components: []string{"api"}}
	auto := marshal.Run{Settings: marshal.Settings{WorkMode: marshal.WorkModeAuto}}
	if _, err := s.briefContextFromTask(t.Context(), "run", auto, task, false); err != nil {
		t.Fatalf("readable architecture: %v", err)
	}
	corruptAcceptedArchitecture(t, r)
	if _, err := s.briefContextFromTask(t.Context(), "run", auto, task, false); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("Auto brief built without the architecture: %v", err)
	}
	manual := marshal.Run{Settings: marshal.Settings{WorkMode: marshal.WorkModeManual}}
	if bc, err := s.briefContextFromTask(t.Context(), "run", manual, task, false); err != nil || bc.ArchitectureContext != "" {
		t.Fatalf("Manual brief: %v %q", err, bc.ArchitectureContext)
	}
}

// A cut answer says how much it left out, so the Marshal knows the lists
// are not the whole report.
func TestConformanceToolAnswerStatesWhatItLeftOut(t *testing.T) {
	report := ArchitectureConformance{Status: archconform.Partial, UnownedFiles: 400}
	for i := 0; i < 200; i++ {
		long := strings.Repeat("deep/", 20) + strconv.Itoa(i) + ".py"
		report.Unknown = append(report.Unknown, archconform.Finding{Kind: archconform.KindUnread, File: long, Part: "core", Reason: "not parsed"})
		report.UnownedSample = append(report.UnownedSample, long)
	}
	raw, err := boundedConformanceJSON(report)
	if err != nil || len(raw) > 10<<10 {
		t.Fatalf("answer of %d bytes: %v", len(raw), err)
	}
	var got ArchitectureConformance
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.UnownedFiles != 400 || len(got.Unknown)+got.MoreUnknown != 200 || !strings.Contains(got.Omitted, "unchecked files") {
		t.Fatalf("answer = unowned %d, unknown %d+%d, omitted %q", got.UnownedFiles, len(got.Unknown), got.MoreUnknown, got.Omitted)
	}
}
