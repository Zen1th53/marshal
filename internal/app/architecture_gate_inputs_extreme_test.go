//go:build !governed

package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func gateChangesFixture(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	gitTest(t, dir, "init", "-q")
	for file, body := range files {
		writeRepoFile(t, dir, file, body)
	}
	gitTest(t, dir, "add", "-A")
	gitTest(t, dir, "commit", "-qm", "base")
	return dir, gitTest(t, dir, "rev-parse", "HEAD")
}

func exactGateFor(t *testing.T, dir, base string, parts ...projectcontext.Component) architectureGate {
	t.Helper()
	candidate := gitTest(t, dir, "rev-parse", "HEAD")
	changes, err := architectureChangedFiles(t.Context(), dir, base, candidate)
	if err != nil {
		t.Fatal(err)
	}
	var changed []string
	for f, status := range changes.status {
		if status != "D" {
			changed = append(changed, f)
		}
	}
	m := archconform.NewMap(projectcontext.Contract{
		Compiled:             &projectcontext.Compiled{Engine: archconform.EngineVersion},
		ExplicitDependencies: true,
		Components:           parts,
	})
	var gate architectureGate
	if err := checkArchitectureChangeExact(t.Context(), dir, m, base, candidate, changes, changed, &gate); err != nil {
		t.Fatal(err)
	}
	return gate
}

func TestArchitectureGateRechecksResolutionInputs(t *testing.T) {
	t.Run("pytest", func(t *testing.T) {
		dir, base := gateChangesFixture(t, map[string]string{
			"pytest.ini": "[pytest]\npythonpath = other\n", "tests/test_a.py": "import helper\n", "lib/helper.py": "x = 1\n",
		})
		writeRepoFile(t, dir, "pytest.ini", "[pytest]\npythonpath = lib\n")
		gitTest(t, dir, "commit", "-qam", "change the pytest path")
		changes, err := architectureChangedFiles(t.Context(), dir, base, "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		before, err := architectureSnapshot(t.Context(), dir, base)
		if err != nil {
			t.Fatal(err)
		}
		after, err := architectureSnapshot(t.Context(), dir, "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		if !changes.altersResolution(before, after) {
			t.Fatal("pytest.ini did not trigger a whole-tree check")
		}
	})
	t.Run("pnpm", func(t *testing.T) {
		dir, base := gateChangesFixture(t, map[string]string{
			"pnpm-workspace.yaml":     "packages:\n  - app\n  - packages/*\n",
			"app/package.json":        `{"dependencies":{"p":"^1.0.0"}}`,
			"packages/p/package.json": `{"name":"p","version":"1.1.0","main":"index.js"}`,
			"packages/p/index.js":     "", "app/main.ts": "import 'p'\n",
		})
		writeRepoFile(t, dir, "pnpm-workspace.yaml", "packages:\n  - app\n  - packages/*\nlinkWorkspacePackages: true\n")
		gitTest(t, dir, "commit", "-qam", "link workspace packages")
		gate := exactGateFor(t, dir, base,
			projectcontext.Component{ID: "app", Paths: []string{"app"}},
			projectcontext.Component{ID: "p", Paths: []string{"packages/p"}},
		)
		if len(gate.Findings) != 1 || gate.Findings[0].File != "app/main.ts" || gate.Findings[0].Uses != "p" {
			t.Fatalf("pnpm-only change: %+v", gate)
		}
	})
	t.Run("vendor", func(t *testing.T) {
		dir, base := gateChangesFixture(t, map[string]string{
			"go.mod": "module example.com/app\n", "vendor/dep.go": "package dep\n", "vendor/modules.txt": "",
		})
		gitTest(t, dir, "rm", "vendor/modules.txt")
		gitTest(t, dir, "commit", "-qm", "drop the vendor marker")
		gate := exactGateFor(t, dir, base)
		if len(gate.Findings) != 1 || gate.Findings[0].Kind != archconform.KindUnowned || gate.Findings[0].File != "vendor/dep.go" {
			t.Fatalf("vendor marker removal: %+v", gate)
		}
	})
	t.Run("transitive tsconfig extends", func(t *testing.T) {
		dir, base := gateChangesFixture(t, map[string]string{
			"app/tsconfig.json": `{"extends":"../config/base"}`,
			"config/base":       `{"extends":"./settings"}`,
			"config/settings":   `{"compilerOptions":{"paths":{"shared":["../other/shared.ts"]}}}`,
			"app/main.ts":       "import 'shared'\n", "lib/shared.ts": "export const x = 1\n",
		})
		writeRepoFile(t, dir, "config/settings", `{"compilerOptions":{"paths":{"shared":["../lib/shared.ts"]}}}`)
		gitTest(t, dir, "commit", "-qam", "point the shared alias at lib")
		gate := exactGateFor(t, dir, base,
			projectcontext.Component{ID: "app", Paths: []string{"app"}},
			projectcontext.Component{ID: "lib", Paths: []string{"lib"}},
		)
		if len(gate.Findings) != 1 || gate.Findings[0].File != "app/main.ts" || gate.Findings[0].Uses != "lib" {
			t.Fatalf("edit to a transitive config: %+v", gate)
		}
	})
}

func TestArchitectureGateBlocksIntroducedUnknownsInUnchangedFiles(t *testing.T) {
	dir, base := gateChangesFixture(t, map[string]string{
		"go.mod": "module example.com/app\n", "a/a.go": "package a\n", "b/b.go": "package b\n",
	})
	parts := []projectcontext.Component{{ID: "a", Paths: []string{"a"}}, {ID: "b", Paths: []string{"b"}}}
	gitTest(t, dir, "rm", "go.mod")
	gitTest(t, dir, "commit", "-qm", "drop the Go module")
	withoutModule := gitTest(t, dir, "rev-parse", "HEAD")
	gate := exactGateFor(t, dir, base, parts...)
	if got := strings.Join(gate.Blocking, "\n"); len(gate.Blocking) != 2 || !strings.Contains(got, "a/a.go") || !strings.Contains(got, "b/b.go") {
		t.Fatalf("unchanged sources lost their module: %+v", gate)
	}
	writeRepoFile(t, dir, "go.work", "go 1.26\n")
	gitTest(t, dir, "add", "go.work")
	gitTest(t, dir, "commit", "-qm", "add workspace configuration")
	if gate := exactGateFor(t, dir, withoutModule, parts...); len(gate.Blocking) != 0 {
		t.Fatalf("pre-existing unknowns blocked an unchanged source: %+v", gate)
	}
}
