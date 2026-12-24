package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

// A file that is there is never overwritten, half a file is not left behind, and a name
// cannot lead out of the folder.
func TestSaveAndRead(t *testing.T) {
	dir := t.TempDir()
	for _, want := range []string{"a.json", "a 2.json", "a 3.json"} {
		if got, err := Save(dir, "../a.json", strings.NewReader(want)); err != nil || got != filepath.Join(dir, want) {
			t.Fatal(got, err)
		}
	}
	if got, err := Read(filepath.Join(dir, "a.json"), 6); err != nil || string(got) != "a.json" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := Read(filepath.Join(dir, "a.json"), 5); !errors.Is(err, ErrLarge) {
		t.Fatal(err)
	}
	if _, err := Save(dir, "b", iotest.ErrReader(errors.New("gone"))); err == nil {
		t.Fatal("no error")
	}
	if left, _ := os.ReadDir(dir); len(left) != 3 {
		t.Fatal(left)
	}
}
