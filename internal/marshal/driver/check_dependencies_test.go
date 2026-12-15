//go:build !governed

package driver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheckDependencyReuse(t *testing.T) {
	_, main := newTask(t)
	write := func(root, path, value string) {
		t.Helper()
		name := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(main, ".gitignore", "node_modules/\n/backend/vendor/\n")
	for _, lock := range []string{"yarn.lock", "frontend/package-lock.json", "composer.lock", "backend/composer.lock", "changed/bun.lockb"} {
		write(main, lock, "original")
	}
	run(t, main, "git", "add", ".")
	run(t, main, "git", "commit", "-qm", "fixture locks")
	head := run(t, main, "git", "rev-parse", "HEAD")
	task := filepath.Join(t.TempDir(), "task")
	run(t, main, "git", "worktree", "add", "--detach", task, head)
	write(main, "frontend/node_modules/value", "main")
	write(task, "frontend/node_modules/value", "task")
	write(main, "node_modules/value", "root")
	write(main, "vendor/value", "unignored")
	write(main, "backend/vendor/value", "php")
	write(main, "changed/node_modules/value", "stale")
	write(main, "changed/bun.lockb", "different")
	for _, explicit := range []bool{false, true} {
		ctx, root := t.Context(), task
		if explicit {
			ctx, root = WithCheckWorktree(ctx, task), main
		}
		rec := runCheck(ctx, root, head, `test ! -e vendor && test ! -e changed/node_modules &&
 if test -d frontend/node_modules; then cat frontend/node_modules/value && printf different > frontend/node_modules/value; fi`, time.Minute)
		if rec.ExitCode != 0 || strings.Count(rec.Output, "[marshal]") != 3 {
			t.Fatalf("check: %+v", rec)
		}
		for folder, source := range map[string]string{"node_modules": "the main checkout (same yarn.lock)", "frontend/node_modules": "the task's worktree (same package-lock.json)", "backend/vendor": "the main checkout (same composer.lock)"} {
			if strings.Contains(rec.Output, "[marshal] could not reuse "+folder+" here (no copy-on-write); the check installs it itself") {
				continue
			}
			if !strings.Contains(rec.Output, "[marshal] reused "+folder+" from "+source) {
				t.Fatal(rec.Output)
			}
		}
		if data, err := os.ReadFile(filepath.Join(task, "frontend/node_modules/value")); err != nil || string(data) != "task" {
			t.Fatalf("source changed: %q %v", data, err)
		}
	}
}

func TestCheckDependencyCloneUnavailable(t *testing.T) {
	_, root := newTask(t)
	for _, file := range []string{".gitignore", "package-lock.json"} {
		if err := os.WriteFile(filepath.Join(root, file), []byte("node_modules/\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	run(t, root, "git", "add", ".")
	run(t, root, "git", "commit", "-qm", "ignored dependencies")
	checkout := filepath.Join(t.TempDir(), "check")
	run(t, root, "git", "worktree", "add", "--detach", checkout, "HEAD")
	if err := os.Mkdir(filepath.Join(root, "node_modules"), 0755); err != nil {
		t.Fatal(err)
	}
	got := reuseCheckDependencies(t.Context(), checkout, root, func(context.Context, string, string) bool { return false })
	if got != "[marshal] could not reuse node_modules here (no copy-on-write); the check installs it itself\n" {
		t.Fatalf("output = %q", got)
	}
	if _, err := os.Lstat(filepath.Join(checkout, "node_modules")); !os.IsNotExist(err) {
		t.Fatal("unexpected dependency folder", err)
	}
}
