package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestOutsideReadMasksStayWithinRoot(t *testing.T) {
	folder, outside := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(outside, "private"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(folder, "link")); err != nil {
		t.Fatal(err)
	}
	credential := filepath.Join(folder, ".credentials.json")
	if err := os.WriteFile(credential, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	dirs, files, err := outsideReadMasks(folder, "", []string{filepath.Join(folder, "link", "private")})
	if err != nil || len(dirs) != 0 || !slices.Equal(files, []string{credential}) {
		t.Fatalf("masks = %v, %v, %v", dirs, files, err)
	}
}

func TestOutsideReadMasksProtectCanonicalCredentialRoots(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	keys := filepath.Join(parent, "keys")
	if err := os.Mkdir(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(keys, filepath.Join(home, ".ssh")); err != nil {
		t.Fatal(err)
	}
	if !outsideReadExcluded(keys, home, "") {
		t.Fatal("canonical credential directory is mountable")
	}
	dirs, files, err := outsideReadMasks(parent, home, nil)
	if err != nil || !slices.Equal(dirs, []string{keys}) || len(files) != 0 {
		t.Fatalf("credential masks = %v, %v, %v", dirs, files, err)
	}
}
