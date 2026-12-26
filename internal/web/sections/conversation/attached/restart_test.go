//go:build unix

package attached

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestInterruptedFolder(t *testing.T) {
	dir := t.TempDir()
	makeFolder := func() *Folder {
		f, err := Make(dir)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	active := makeFolder()
	defer active.Release()
	old := makeFolder()
	old.Release()
	// A crash can leave just the directory, the lock before rename, an
	// empty file directory or any prefix of the contents.
	data := []byte("O‘zbekcha Ўзбекча Русский 🙂")
	for i := range data {
		path := filepath.Join(old.Path, "file-"+strconv.Itoa(i))
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			if err := os.WriteFile(filepath.Join(path, "part"), data[:i], 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := range 2 {
		path := filepath.Join(dir, "marshal-files-"+strconv.Itoa(i))
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			if err := os.WriteFile(filepath.Join(path, made), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	Inactive(dir).Clear(nil)
	if _, err := os.Stat(old.Path); !os.IsNotExist(err) {
		t.Error("interrupted files remain")
	}
	if _, err := os.Stat(active.Path); err != nil {
		t.Error("active files lost")
	}
}

func TestManyFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("creates 5000 files")
	}
	dir := t.TempDir()
	f, err := Make(dir)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	var keep []string
	for i := range 5000 {
		path := filepath.Join(f.Path, "file-"+strconv.Itoa(i))
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(path, "a")
		if err := os.WriteFile(file, []byte("🙂"), 0600); err != nil {
			t.Fatal(err)
		}
		if i%100 == 0 {
			keep = append(keep, file)
		}
	}
	f.Release()
	t.Log("create", time.Since(start))
	start = time.Now()
	Inactive(dir).Clear(keep)
	t.Log("clear", time.Since(start))
	entries, err := os.ReadDir(f.Path)
	if err != nil || len(entries) != len(keep)+1 {
		t.Fatal(len(entries), err)
	}
	for _, file := range keep {
		if data, err := os.ReadFile(file); err != nil || string(data) != "🙂" {
			t.Fatal(file, err)
		}
	}
}

func TestAlternateFolderName(t *testing.T) {
	dir := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	f, err := Make(dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.Path, "file-1")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(path, "plan")
	if err := os.WriteFile(file, []byte("waiting"), 0600); err != nil {
		t.Fatal(err)
	}
	f.Release()
	Inactive(alias).Clear([]string{file})
	if data, _ := os.ReadFile(file); string(data) != "waiting" {
		t.Error("opening the same storage under another name lost the queued file")
	}
}
