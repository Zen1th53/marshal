package left

import (
	"errors"
	"os"
	"slices"
	"testing"
)

// Only what belongs to a Marshal that is proven to be gone counts as left.
func TestLeft(t *testing.T) {
	folder := t.TempDir()
	book := func(boot string, owner int) Book {
		return Book{Folder: folder, Boot: boot, Owner: Mark{owner, "then"}}
	}
	gone := book("a", 100).Open(Mark{101, "x"})
	gone.Now([]Mark{{103, "y"}, {101, "x"}})
	book("a", 200).Open(Mark{201, "x"})      // its Marshal lives
	book("a", 300).Open(Mark{301, "x"})      // nobody can tell
	book("before", 400).Open(Mark{401, "x"}) // before the computer started anew
	book("a", 100).Open(Mark{105, "x"}).Close()
	runs := func(m Mark) (bool, error) {
		if m.PID == 300 {
			return false, errors.New("unknown")
		}
		return m.PID == 200, nil
	}
	var all [][]Mark
	look := func() {
		all = nil
		book("a", 1000).Left(runs, func(members []Mark, forget func()) {
			all = append(all, members)
			forget()
		})
	}
	look()
	if len(all) != 1 || !slices.Equal(all[0], []Mark{{101, "x"}, {103, "y"}}) {
		t.Errorf("%v", all)
	}
	if look(); len(all) != 0 {
		t.Errorf("found again: %v", all)
	}
	if files, _ := os.ReadDir(folder); len(files) != 2 {
		t.Errorf("%d files are left", len(files))
	}
	if page := (Book{Folder: folder}).Open(Mark{1, ""}); page != nil {
		t.Error("a process without an identity was written down")
	}
}
