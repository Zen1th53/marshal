//go:build !governed

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func TestProjectBaselineCoversExistingCode(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"main.go", "internal/core/core.go", "internal/core/other.go", "internal/ui/ui.go", "web/app.ts", ".marshal/private.go", "node_modules/library/index.js"} {
		file := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("source"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c := projectcontext.Contract{Components: []projectcontext.Component{{ID: "goal", Paths: []string{"internal/core/core.go"}}}}
	err := validateProjectBaseline(t.Context(), root, c, nil)
	for _, part := range []string{"main.go", "internal/core", "internal/ui", "web"} {
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Fatalf("missing %s from baseline refusal: %v", part, err)
		}
	}
	c.Components = []projectcontext.Component{{ID: "app", Paths: []string{"main.go", "internal", "web"}}}
	if err := validateProjectBaseline(t.Context(), root, c, nil); err != nil {
		t.Fatal(err)
	}
	c.Components[0].Removed = true
	if err := validateProjectBaseline(t.Context(), root, c, nil); err == nil {
		t.Fatal("removed parts cannot cover the baseline")
	}
}

func TestProjectBaselineUsesGitIgnores(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read mode-000 directories")
	}
	root := t.TempDir()
	marshalGit(t, root, "init", "-q")
	for path, data := range map[string]string{
		".gitignore":      "/data/cache/\n",
		"main.go":         "package main\n",
		"data/cache/x.go": "package cache\n",
		"vendor/x.go":     "package vendor\n",
	} {
		file := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"data/cache", "vendor"} {
		path := filepath.Join(root, dir)
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(path, 0o700); err != nil {
				t.Error(err)
			}
		})
	}
	if err := validateProjectBaseline(t.Context(), root, projectcontext.Contract{}, nil); err == nil || !strings.Contains(err.Error(), "add component paths covering main.go") {
		t.Fatalf("untracked file was not counted: %v", err)
	}
	c := projectcontext.Contract{Components: []projectcontext.Component{{ID: "app", Paths: []string{"main.go"}}}}
	if err := validateProjectBaseline(t.Context(), root, c, nil); err != nil {
		t.Fatalf("ignored unreadable directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := validateProjectBaseline(t.Context(), root, c, nil)
	if err == nil || !strings.Contains(err.Error(), "data/cache") || !strings.Contains(strings.ToLower(err.Error()), "permission denied") || strings.Contains(err.Error(), "chmod") {
		t.Fatalf("unreadable source directory: %v", err)
	}
}

// Coverage is required on every revision, not only the first: a revision
// cannot leave source files outside the architecture, and removing the part
// that covers code leaves that code uncovered.
func TestProjectContractRevisionMustStillCoverTheProject(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	accepted, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	next := accepted.Contract
	next.Components = append([]projectcontext.Component(nil), accepted.Contract.Components...)
	next.Revision++
	next.SupersedesDigest = accepted.Digest
	next.RevisionReason = "coverage"
	if err := r.ValidateProjectContractSubmission(t.Context(), next); err != nil {
		t.Fatalf("a covering revision was refused: %v", err)
	}
	writeRepoFile(t, dir, "cmd/tool/main.go", "package main\n")
	err = r.ValidateProjectContractSubmission(t.Context(), next)
	if err == nil || !strings.Contains(err.Error(), "every architecture revision must cover the whole project") || !strings.Contains(err.Error(), "cmd/tool") {
		t.Fatalf("uncovered code passed a revision: %v", err)
	}
	next.Components = append(next.Components, projectcontext.Component{ID: "tool", Responsibility: "CLI", Paths: []string{"cmd/tool"}})
	if err := r.ValidateProjectContractSubmission(t.Context(), next); err != nil {
		t.Fatalf("covering the new code was refused: %v", err)
	}
	for i := range next.Components {
		if next.Components[i].ID == "store" {
			next.Components[i].Removed = true
		}
	}
	if err := r.ValidateProjectContractSubmission(t.Context(), next); err == nil || !strings.Contains(err.Error(), "internal/store") {
		t.Fatalf("removing the part that covers code passed: %v", err)
	}
}
