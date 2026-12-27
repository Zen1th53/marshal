package files

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// Check the same directory another window would see between writes.
type interrupted struct {
	path string
	t    *testing.T
}

func (r interrupted) Read([]byte) (int, error) {
	if _, err := os.Stat(r.path); !os.IsNotExist(err) {
		r.t.Error("a partial export is visible")
	}
	return 0, errors.New("interrupted")
}

func TestExportPublication(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "copy")
	for _, part := range []string{"", "half", "complete"} {
		if _, err := Save(dir, "copy", io.MultiReader(strings.NewReader(part), interrupted{path, t})); err == nil {
			t.Fatal("lost read error")
		}
	}
	var wg sync.WaitGroup
	for _, text := range []string{"Сохранено", "Saqlandi"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			where, err := Save(dir, "copy", strings.NewReader(text))
			if err != nil {
				t.Error(err)
				return
			}
			if b, err := os.ReadFile(where); err != nil || string(b) != text {
				t.Error("export lost", err)
			}
		}()
	}
	wg.Wait()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
	if _, err := Save(path, "other", strings.NewReader("no")); err == nil {
		t.Fatal("write to a file as a folder succeeded")
	}
}

func TestExportAfterInterruption(t *testing.T) {
	dir := t.TempDir()
	const content = "Oʻzbekcha Ўзбекча Привет 👩🏽‍💻"
	path := filepath.Join(dir, "copy")
	for i := 0; i <= len(content); i++ {
		if _, err := Save(dir, "copy", io.MultiReader(strings.NewReader(content[:i]), interrupted{path, t})); err == nil {
			t.Fatalf("published interrupted copy at byte %d", i)
		}
	}
	// A hard stop before publication can leave a hidden temporary file.
	if err := os.WriteFile(filepath.Join(dir, ".marshal-export-old"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Save(dir, "copy", strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	items, err := List(dir)
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	for name, want := range map[string]string{path: "damaged", got: content} {
		if b, err := Read(name, 100); err != nil || string(b) != want {
			t.Fatal(name, err)
		}
	}
}
