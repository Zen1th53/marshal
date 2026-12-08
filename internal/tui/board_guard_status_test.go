package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

func TestPlannerNoticeGuardDetectsIgnoredFilesAndSkipsGeneratedCaches(t *testing.T) {
	repo := testgit.New(t)
	write := func(path, content string) {
		t.Helper()
		path = filepath.Join(repo.Path(), path)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", ".env.local\n.pytest_cache/\nnode_modules/ignored/\n")
	status := func() guardSnapshot {
		t.Helper()
		snapshot, err := guardStatusAt(t.Context(), repo.Path())
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	write(".env.local", "existing")
	base := status()
	for _, path := range []string{"__pycache__/test.cpython-313.pyc", "src/.pytest_cache/lastfailed", "node_modules/lib/index.js", "node_modules/ignored/tool.js", ".env.local", "orphan.pyc", "exec.pyc", ".pytest_cache/config.toml", ".pytest_cache/v/cache/nodeids", ".pytest_cache/v/cache/lastfailed", "planner-edit.py"} {
		write(path, path)
	}
	for _, path := range []string{".pytest_cache/v/cache/lastfailed", "exec.pyc"} {
		if err := os.Chmod(filepath.Join(repo.Path(), path), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if got := guardChanged(base.files, status().files); !slices.Equal(got, []string{".env.local", "exec.pyc", "node_modules/lib/index.js", "planner-edit.py"}) {
		t.Fatalf("guard paths = %q", got)
	}
}

// A wholly ignored dependency folder is one git entry: its files are neither
// listed nor stat-ed, while an ignored file in a normal folder is still seen.
func TestPlannerNoticeGuardIgnoredFolderIsOneEntryButIgnoredFilesAreSeen(t *testing.T) {
	repo := testgit.New(t)
	write := func(path string) {
		t.Helper()
		path = filepath.Join(repo.Path(), path)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(path), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore")
	if err := os.WriteFile(filepath.Join(repo.Path(), ".gitignore"), []byte(".env.local\ntarget/\n.venv/\n"), 0644); err != nil {
		t.Fatal(err)
	}
	snap := func() guardSnapshot {
		t.Helper()
		s, err := guardStatusAt(t.Context(), repo.Path())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	base := snap()
	for i := 0; i < 300; i++ {
		write(fmt.Sprintf("target/debug/f%03d.o", i))
		write(fmt.Sprintf(".venv/lib/m%03d.py", i))
	}
	write(".env.local")
	write("src/.env.local")
	write("newdir/sub/a.py")
	got := guardChanged(base.files, snap().files)
	if !slices.Equal(got, []string{".env.local", "newdir/sub/a.py", "src/.env.local"}) {
		t.Fatalf("guard paths = %q", got)
	}
}
