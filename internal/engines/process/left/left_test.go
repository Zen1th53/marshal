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

func TestInterruptedPage(t *testing.T) {
	b := Book{Folder: t.TempDir(), Boot: "boot", Owner: Mark{10, "one"}}
	first := Mark{11, "two"}
	p := b.Open(first)
	if p == nil {
		t.Fatal("no record")
	}
	data, err := os.ReadFile(p.path)
	if err != nil {
		t.Fatal(err)
	}
	runs := func(Mark) (bool, error) { return false, nil }
	for i := range len(data) {
		if err := os.WriteFile(p.path+".new", data[:i], 0600); err != nil {
			t.Fatal(err)
		}
		count := 0
		b.Left(runs, func(m []Mark, _ func()) {
			count++
			if !slices.Equal(m, []Mark{first}) {
				t.Fatal(i, m)
			}
		})
		if count != 1 {
			t.Fatal(i, count)
		}
	}
	if err := os.WriteFile(p.path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	b.Left(runs, func([]Mark, func()) { t.Fatal("damaged page used") })
	if got, err := os.ReadFile(p.path); err != nil || string(got) != "{" {
		t.Fatal("damaged page discarded")
	}
	b.Folder = p.path
	if b.Open(first) != nil {
		t.Fatal("wrote through a file")
	}
}
