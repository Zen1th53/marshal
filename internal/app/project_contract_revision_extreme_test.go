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
	err := validateProjectBaseline(t.Context(), root, c)
	for _, part := range []string{"main.go", "internal/core", "internal/ui", "web"} {
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Fatalf("missing %s from baseline refusal: %v", part, err)
		}
	}
	c.Components = []projectcontext.Component{{ID: "app", Paths: []string{"main.go", "internal", "web"}}}
	if err := validateProjectBaseline(t.Context(), root, c); err != nil {
		t.Fatal(err)
	}
	c.Components[0].Removed = true
	if err := validateProjectBaseline(t.Context(), root, c); err == nil {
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
	if err := validateProjectBaseline(t.Context(), root, projectcontext.Contract{}); err == nil || !strings.Contains(err.Error(), "add component paths covering main.go") {
		t.Fatalf("untracked file was not counted: %v", err)
	}
	c := projectcontext.Contract{Components: []projectcontext.Component{{ID: "app", Paths: []string{"main.go"}}}}
	if err := validateProjectBaseline(t.Context(), root, c); err != nil {
		t.Fatalf("ignored unreadable directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := validateProjectBaseline(t.Context(), root, c)
	if err == nil || !strings.Contains(err.Error(), "data/cache") || !strings.Contains(strings.ToLower(err.Error()), "permission denied") || strings.Contains(err.Error(), "chmod") {
		t.Fatalf("unreadable source directory: %v", err)
	}
}
