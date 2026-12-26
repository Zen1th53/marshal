package project

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFoldersIn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"shop", "Books", ".hidden", "shop/inner"} {
		if err := os.MkdirAll(filepath.Join(home, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(home, "a file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{"link": "shop", "nowhere": "gone", "to a file": file} {
		if err := os.Symlink(to, filepath.Join(home, link)); err != nil {
			t.Fatal(err)
		}
	}
	h := New()
	in, err := h.FoldersIn("")
	if err != nil || in.Folder.Path != home || in.Up != filepath.Dir(home) || len(in.Folders) != 3 ||
		in.Folders[0].Name != "Books" || in.Folders[1].Name != "link" || in.Folders[2] != (Folder{filepath.Join(home, "shop"), "shop"}) {
		t.Errorf("%+v, %v", in, err)
	}
	if in, err = h.FoldersIn("/"); err != nil || in.Up != "" {
		t.Errorf("the top: %q, %v", in.Up, err)
	}
	gone := filepath.Join(home, "gone")
	if _, err = h.FoldersIn(gone); err == nil || err.Error() != "There is no folder "+gone+"." {
		t.Error(err)
	}
}
