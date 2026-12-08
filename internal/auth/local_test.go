package auth

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalPrincipalOwnerAndContext(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p, err := LocalOwner(dir, "project-one")
	if err != nil {
		t.Fatal(err)
	}
	ctx := p.Context(context.Background())
	copy, ok := LocalFromContext(ctx)
	if !ok || copy.ID() != p.ID() || copy.ProjectID() != "project-one" {
		t.Fatal("identity not carried")
	}
	copy.project = "forged"
	read, _ := LocalFromContext(ctx)
	if read.ProjectID() != "project-one" {
		t.Fatal("context principal is mutable")
	}
	if _, ok := LocalFromContext(context.Background()); ok {
		t.Fatal("ambient operator identity")
	}
	if _, err := LocalOwner(dir, ""); err == nil {
		t.Fatal("empty project accepted")
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	_, err = LocalOwner(dir, "project-one")
	want := fmt.Sprintf("Marshal's state folder %s is mode 0755; it must be 0700. Run: chmod 700 %s", dir, dir)
	if err == nil || err.Error() != want {
		t.Fatalf("LocalOwner error = %v, want %q", err, want)
	}
	link := filepath.Join(t.TempDir(), "state")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := LocalOwner(link, "project-one"); err == nil {
		t.Fatal("symlink state directory accepted")
	}
	if _, err := LocalOwner(filepath.Join(dir, "missing"), "project-one"); err == nil {
		t.Fatal("absent state directory accepted")
	}
}

func TestRestoreStatePermissions(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"state.db", "state.db-wal", "state.db-shm", "state.db-journal", "unrelated"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if report, err := RepairStatePermissions(dir); err != nil || !report.Changed() {
		t.Fatalf("restore = %t, %v", report.Changed(), err)
	}
	assertStateMode(t, dir, 0o700)
	for _, name := range []string{"state.db", "state.db-wal", "state.db-shm", "state.db-journal"} {
		assertStateMode(t, filepath.Join(dir, name), 0o600)
	}
	// Everything else in the folder is Marshal's state too.
	assertStateMode(t, filepath.Join(dir, "unrelated"), 0o600)
	if _, err := LocalOwner(dir, "project-one"); err != nil {
		t.Fatal(err)
	}
	if report, err := RepairStatePermissions(dir); err != nil || report.Changed() {
		t.Fatalf("repeat restore = %t, %v", report.Changed(), err)
	}
}

func TestRestoreStatePermissionsRefusesAliases(t *testing.T) {
	outside := t.TempDir()
	if err := os.Chmod(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "linked-state")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if report, err := RepairStatePermissions(link); err == nil || report.Changed() {
		t.Fatalf("restore through directory symlink = %t, %v", report.Changed(), err)
	}
	assertStateMode(t, outside, 0o755)

	target := filepath.Join(outside, "outside.db")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, alias := range []struct {
		name string
		link func(string, string) error
	}{{"symlink", os.Symlink}, {"hard link", os.Link}} {
		t.Run(alias.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := alias.link(target, filepath.Join(dir, "state.db-wal")); err != nil {
				t.Fatal(err)
			}
			if report, err := RepairStatePermissions(dir); err == nil || report.Changed() {
				t.Fatalf("restore through database alias = %t, %v", report.Changed(), err)
			}
			assertStateMode(t, target, 0o644)
		})
	}
}

func assertStateMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %04o, want %04o", path, got, want)
	}
}
