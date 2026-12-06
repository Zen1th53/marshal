//go:build !governed

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// resolutionFixture is the conformance project accepted as compiled, with a
// job whose import names a folder that is planned and not there yet. The
// tree is DRIFTED at its base: the entry point uses api with no dependency.
func resolutionFixture(t *testing.T) (*Runtime, string, string) {
	t.Helper()
	r, dir := conformanceRuntime(t, true)
	writeRepoFile(t, dir, "main.go", "package main\n\nimport \"example.com/shop/internal/api\"\n\nvar _ = api.Y\n")
	writeRepoFile(t, dir, ".tools/gen.py", "import os\n")
	writeRepoFile(t, dir, "jobs/run.py", "from lib import util\n")
	gitTest(t, dir, "add", "main.go", ".tools/gen.py", "jobs/run.py")
	gitTest(t, dir, "commit", "-qm", "entry point, tools and a job")
	next := compiledRevision(t, r)
	next.Components = append(next.Components,
		projectcontext.Component{ID: "jobs", Responsibility: "Jobs", Paths: []string{"jobs"}},
		projectcontext.Component{ID: "lib", Responsibility: "Shared helpers, planned", Paths: []string{"lib"}})
	acceptWatchContract(t, r, next, "resolution")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	report, err := r.ArchitectureCheck(t.Context(), base)
	if err != nil || report.Status != archconform.Drifted || len(report.Edges) != 1 || report.Edges[0].File != "main.go" {
		t.Fatalf("base = %s %+v %v", report.Status, report.Edges, err)
	}
	return r, dir, base
}

// A source file the change adds can make an import of a file it never
// touched name another part. The gate reads both whole trees then, names
// the new use where it is, and leaves the drift the base already had alone.
func TestChangeGateNamesAUseANewFileCreatesInAnUnchangedFile(t *testing.T) {
	r, dir, base := resolutionFixture(t)
	writeRepoFile(t, dir, "lib/util.py", "VALUE = 1\n")
	gitTest(t, dir, "add", "lib/util.py")
	gitTest(t, dir, "commit", "-qm", "the planned helpers")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	if len(gate.Blocking) != 1 || !strings.Contains(gate.Blocking[0], "jobs/run.py in part jobs uses part lib") {
		t.Fatalf("blocking = %q", gate.Blocking)
	}
	if len(gate.Findings) != 1 || gate.Findings[0].Kind != archconform.KindUndeclaredDependency || gate.Findings[0].File != "jobs/run.py" || gate.Findings[0].Uses != "lib" {
		t.Fatalf("findings = %+v", gate.Findings)
	}
	// The whole-tree check agrees: the old drift and the new one.
	report, err := r.ArchitectureCheck(t.Context(), head)
	if err != nil || len(report.Edges) != 2 {
		t.Fatalf("whole tree = %+v %v", report.Edges, err)
	}
}

// A change that adds no source and touches no manifest still reads only
// what it changed, and a new violation on the already DRIFTED tree is named
// by itself.
func TestChangeGateNamesOnlyTheNewViolationOnADriftedTree(t *testing.T) {
	r, dir, base := resolutionFixture(t)
	writeRepoFile(t, dir, "internal/store/s.go", storeUsesAPI)
	gitTest(t, dir, "commit", "-qam", "store uses api")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	if len(gate.Blocking) != 1 || !strings.Contains(gate.Blocking[0], "part store uses part api") || strings.Contains(strings.Join(gate.Blocking, "\n"), "main.go") {
		t.Fatalf("blocking = %q", gate.Blocking)
	}
	// A manifest edit that changes no name the code imports adds nothing.
	writeRepoFile(t, dir, "go.mod", "module example.com/shop\n\ngo 1.26\n\nrequire example.com/dep v1.0.0\n")
	gitTest(t, dir, "commit", "-qam", "add a dependency")
	next := gitTest(t, dir, "rev-parse", "HEAD")
	gate, err = r.checkArchitectureChange(t.Context(), dir, head, next)
	if err != nil || len(gate.Blocking) != 0 {
		t.Fatalf("a manifest edit that changes nothing blocked: %q %v", gate.Blocking, err)
	}
	// One that renames the module makes every import of the old name
	// foreign: nothing new is used, so nothing is returned.
	writeRepoFile(t, dir, "go.mod", "module example.com/store2\n\ngo 1.26\n")
	gitTest(t, dir, "commit", "-qam", "rename the module")
	renamed := gitTest(t, dir, "rev-parse", "HEAD")
	gate, err = r.checkArchitectureChange(t.Context(), dir, next, renamed)
	if err != nil || len(gate.Blocking) != 0 {
		t.Fatalf("a module rename blocked: %q %v", gate.Blocking, err)
	}
}

// A change that touches only a manifest can make an import of a file it
// never touched name another part: the module takes the name a job already
// imported. The gate names that use, in the file where it is.
func TestChangeGateNamesAUseAManifestOnlyChangeCreates(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	writeRepoFile(t, dir, "jobs/run.go", "package jobs\n\nimport \"example.com/depot/internal/store\"\n\nvar _ = store.X\n")
	gitTest(t, dir, "add", "jobs/run.go")
	gitTest(t, dir, "commit", "-qm", "a job that imports another module")
	next := compiledRevision(t, r)
	next.Components = append(next.Components, projectcontext.Component{ID: "jobs", Responsibility: "Jobs", Paths: []string{"jobs"}})
	acceptWatchContract(t, r, next, "manifest")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	report, err := r.ArchitectureCheck(t.Context(), base)
	if err != nil || len(report.Edges) != 0 {
		t.Fatalf("base = %s %+v %v", report.Status, report.Edges, err)
	}
	writeRepoFile(t, dir, "go.mod", "module example.com/depot\n\ngo 1.26\n")
	gitTest(t, dir, "commit", "-qam", "rename the module")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	if len(gate.Blocking) != 1 || !strings.Contains(gate.Blocking[0], "jobs/run.go in part jobs uses part store") {
		t.Fatalf("blocking = %q", gate.Blocking)
	}
}

func TestChangeGateNamesAUseEnabledByATargetBuildHeader(t *testing.T) {
	for _, tc := range []struct {
		name, headerFile string
	}{
		{name: "source", headerFile: "internal/api/h.go"},
		{name: "symlink target", headerFile: "internal/api/body.inc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, dir := conformanceRuntime(t, true)
			writeRepoFile(t, dir, "main_linux.go", "package main\nimport _ \"example.com/shop/internal/api\"\n")
			writeRepoFile(t, dir, tc.headerFile, "//go:build windows\n\npackage api\n")
			const source = "internal/api/h.go"
			if tc.headerFile != source {
				link := filepath.Join(dir, source)
				if err := os.Remove(link); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Base(tc.headerFile), link); err != nil {
					t.Fatal(err)
				}
				gitTest(t, dir, "add", tc.headerFile)
			}
			gitTest(t, dir, "add", "main_linux.go", source)
			gitTest(t, dir, "commit", "-qm", "add a Linux importer and a Windows target")
			acceptWatchContract(t, r, compiledRevision(t, r), "target build header")
			base := gitTest(t, dir, "rev-parse", "HEAD")
			report, err := r.ArchitectureCheck(t.Context(), base)
			if err != nil || len(report.Edges) != 0 {
				t.Fatalf("base = %+v, error %v", report.Edges, err)
			}

			writeRepoFile(t, dir, tc.headerFile, "//go:build linux\n\npackage api\n")
			gitTest(t, dir, "commit", "-qam", "enable the target on Linux")
			head := gitTest(t, dir, "rev-parse", "HEAD")
			gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
			if err != nil || len(gate.Blocking) != 1 || !strings.Contains(gate.Blocking[0], "main_linux.go in part root uses part api") {
				t.Fatalf("blocking = %q, error %v", gate.Blocking, err)
			}
		})
	}
}
