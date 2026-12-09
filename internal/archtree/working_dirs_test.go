package archtree

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// The architecture scan resolved every file from the repository root, which
// on a repository of tens of thousands of files made the owner's Accept time
// out. Each directory is now opened once for the files it holds, and a
// symlinked parent is still refused.
func TestWorkingDirsOpenEachDirectoryOnceAndRefuseSymlinkParents(t *testing.T) {
	root := t.TempDir()
	var rels []string
	for d := range 12 {
		for f := range 6 {
			rel := fmt.Sprintf("pkg/a%d/b%02d/f%d.go", d%3, d, f)
			rels = append(rels, rel)
			if err := os.MkdirAll(filepath.Join(root, filepath.Dir(rel)), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, rel), []byte("package p\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.Symlink(filepath.Join(root, "pkg", "a0"), filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	sort.Strings(rels) // as Git lists them
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	walk := &workingDirs{root: dir}
	defer walk.close()
	for _, rel := range rels {
		info, err := walk.lstat(rel)
		if err != nil {
			t.Fatal(err)
		}
		f, err := openWorkingFile(walk, rel, info)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	// pkg, three aN and twelve bNN directories.
	if walk.opens != 1+3+12 {
		t.Fatalf("opened %d directories, want 16", walk.opens)
	}
	if _, err := walk.lstat("linked/b00/f0.go"); !errors.Is(err, errSymlinkParent) {
		t.Fatalf("symlinked parent followed: %v", err)
	}
}
