//go:build unix || windows

package attached

import (
	"os"
	"path/filepath"
	"testing"
)

// What a Marshal that lives no more has left goes; what is used, or is not ours, stays.
func TestClear(t *testing.T) {
	in := t.TempDir()
	t.Setenv("TMPDIR", in)
	fill := func() *Folder {
		f, err := Make(in)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(f.Path, "file-1"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.Path, "file-1", "a.png"), []byte("a"), 0o600); err != nil {
			t.Fatal(err)
		}
		return f
	}
	lives, dead, mixed, plain := fill(), fill(), fill(), fill()
	// The system does the same when a process is killed.
	dead.lock.Close()
	mixed.lock.Close()
	plain.lock.Close()
	os.WriteFile(filepath.Join(mixed.Path, "notes.txt"), []byte("mine"), 0o600)
	os.Remove(filepath.Join(plain.Path, held))
	Inactive(in).Clear(nil)
	for what, f := range map[string]*Folder{"lives": lives, "mixed": mixed, "plain": plain} {
		if _, err := os.Stat(filepath.Join(f.Path, "file-1", "a.png")); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := os.Stat(dead.Path); !os.IsNotExist(err) {
		t.Errorf("what was left is still there: %v", err)
	}
	lives.Release()
	file := filepath.Join(lives.Path, "file-1", "a.png")
	Inactive(in).Clear([]string{file})
	if data, err := os.ReadFile(file); err != nil || string(data) != "a" {
		t.Fatal("lost a waiting file", err)
	}
	Inactive(in).Clear(nil)
	if _, err := os.Stat(lives.Path); !os.IsNotExist(err) {
		t.Errorf("it is still there: %v", err)
	}
}
