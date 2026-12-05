package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestRuntimeAndLocalControlRestoreStatePermissions(t *testing.T) {
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	layout, err := Bootstrap(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	expose := func() {
		t.Helper()
		for path, mode := range map[string]os.FileMode{layout.RuntimeDir: 0o755, layout.Database: 0o644} {
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(r *Runtime) {
		t.Helper()
		for path, want := range map[string]os.FileMode{layout.RuntimeDir: 0o700, layout.Database: 0o600} {
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != want {
				t.Errorf("%s mode = %04o, want %04o", path, got, want)
			}
		}
		if _, err := auth.LocalOwner(layout.RuntimeDir, r.ProjectIdentity()); err != nil {
			t.Fatal(err)
		}
	}
	expose()
	var notice bytes.Buffer
	r, err := OpenWithOptions(ctx, root, Options{StatePermissionNotice: &notice})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	check(r)
	if want := "Marshal's state folder was readable by others; restored 2 entries to owner-only: .marshal, .marshal/state.db.\n"; notice.String() != want {
		t.Errorf("notice = %q, want %q", notice.String(), want)
	}
	expose()
	if _, err := r.OpenLocalControl(ctx); err != nil {
		t.Fatal(err)
	}
	check(r)
}

func TestRuntimeRefusesSymlinkedStateFolder(t *testing.T) {
	root := runtimeRepo(t).Path()
	target := t.TempDir()
	if err := os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, statepath.Path(root)); err != nil {
		t.Fatal(err)
	}
	if r, err := Open(t.Context(), root); err == nil {
		r.Close()
		t.Fatal("Open accepted a symlinked state folder")
	}
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Fatalf("symlink target mode = %04o, want 0755", got)
	}
}

func TestBootstrapDoesNotAdoptOtherVariantState(t *testing.T) {
	// Existing public state always takes precedence over a separately retained source.
	repo := runtimeRepo(t)
	if err := os.MkdirAll(statepath.Path(repo.Path()), 0700); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(repo.Path(), statepath.OtherDirName)
	if err := os.MkdirAll(foreign, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"state.db", "runtime.sock", "pid", "default-provider", "tmux-chat.json"} {
		if err := os.WriteFile(filepath.Join(foreign, name), []byte("foreign-sentinel"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	layout, err := Bootstrap(context.Background(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := Open(context.Background(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	status, err := runtime.Status(context.Background())
	if err != nil || status.TaskCount != 0 {
		t.Fatalf("fresh state status: %v", err)
	}
	if layout.Database != statepath.Path(repo.Path(), "state.db") || runtime.layout.Socket != layout.Socket {
		t.Fatal("runtime entrypoint escaped selected namespace")
	}
	for _, name := range []string{"state.db", "runtime.sock", "pid", "default-provider", "tmux-chat.json"} {
		data, err := os.ReadFile(filepath.Join(foreign, name))
		if err != nil || string(data) != "foreign-sentinel" {
			t.Fatalf("foreign %s was consumed/changed", name)
		}
	}
}

func TestRuntimeRefusesAliasedDatabaseBeforeOpen(t *testing.T) {
	repo := runtimeRepo(t)
	foreign := filepath.Join(repo.Path(), statepath.OtherDirName)
	if err := os.MkdirAll(foreign, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(statepath.Path(repo.Path()), 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(foreign, "state.db")
	if err := os.WriteFile(sentinel, []byte("foreign-sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sentinel, statepath.Path(repo.Path(), "state.db")); err != nil {
		t.Fatal(err)
	}
	if _, err := Bootstrap(context.Background(), repo.Path()); err == nil {
		t.Fatal("Bootstrap followed foreign state")
	}
	if rt, err := Open(context.Background(), repo.Path()); err == nil {
		rt.Close()
		t.Fatal("Open followed foreign state")
	}
	data, err := os.ReadFile(sentinel)
	if err != nil || string(data) != "foreign-sentinel" {
		t.Fatal("foreign DB changed on rejected entrypoint")
	}
}

func TestProjectMigrationRefusalExplainsRecovery(t *testing.T) {
	if !statepath.PublicEngine {
		t.Skip("namespace preservation is used by the public engine")
	}
	root := runtimeRepo(t).Path()
	old := filepath.Join(root, ".marshal-extreme")
	if err := os.MkdirAll(old, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "runtime.sock"), []byte("stale socket sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := ValidateProject(t.Context(), root)
	if err == nil || !strings.Contains(err.Error(), "close the old Marshal runtime") || strings.Contains(err.Error(), "no usable Git") {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("source was not preserved", err)
	}
}

// After `chmod -R go+rwX .marshal`, opening as the Marshal's MCP server does
// (knowledge index not deferred) restores every entry the readers check and
// works: before, only the folder and state.db were restored, the knowledge
// index refused its loose folder ("project knowledge root binding
// mismatch"), the MCP server exited and the architecture review state was
// refused, so its card vanished.
func TestOpenRestoresWholeStateTreeAfterRecursiveChmod(t *testing.T) {
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	layout, err := Bootstrap(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	review := filepath.Join(layout.RuntimeDir, "architecture", "review")
	if err := os.MkdirAll(review, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(review, "state.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	knowledge := filepath.Join(layout.RuntimeDir, "knowledge", "index-v1.db")
	if _, err := os.Lstat(knowledge); err != nil {
		t.Fatalf("setup made no knowledge index: %v", err)
	}
	// chmod -R go+rwX .marshal
	if err := filepath.Walk(layout.RuntimeDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return err
		}
		mode := info.Mode().Perm() | 0o066
		if info.IsDir() || info.Mode().Perm()&0o100 != 0 {
			mode |= 0o011
		}
		return os.Chmod(path, mode)
	}); err != nil {
		t.Fatal(err)
	}
	var notice bytes.Buffer
	r, err := OpenWithOptions(ctx, root, Options{StatePermissionNotice: &notice})
	if err != nil {
		t.Fatalf("open after chmod -R go+rwX: %v", err)
	}
	defer r.Close()
	for _, path := range []string{layout.RuntimeDir, filepath.Dir(knowledge), knowledge, review, filepath.Join(review, "state.json"), layout.Database} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got&0o077 != 0 {
			t.Errorf("%s mode = %04o, want owner-only", path, got)
		}
	}
	if !strings.Contains(notice.String(), "restored") || !strings.Contains(r.StatePermissionNote(), "restored") {
		t.Errorf("notice = %q, kept note = %q", notice.String(), r.StatePermissionNote())
	}
}
