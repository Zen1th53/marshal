package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreDatabaseStaysInSelectedDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "store?literal#path")
	s, err := Open(t.Context(), dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "store.db"))
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() == 0 {
		t.Fatalf("database in selected directory = %v, %v", info, err)
	}
}

func TestStoreRejectsSymlinkedDatabasePaths(t *testing.T) {
	for _, name := range []string{"store.db", "store.db-wal", "store.db-shm", "store.db-journal"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			outside := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(outside, []byte("fixture"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
			if s, err := Open(t.Context(), dir, t.TempDir()); err == nil {
				s.Close()
				t.Fatal("opened store with a file outside its directory")
			}
		})
	}
}
