//go:build unix

package project

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A project is the same one after its folder got another name.
func TestRenamedFolderKeepsItsConversations(t *testing.T) {
	dir, place := t.TempDir(), t.TempDir()
	was, is := filepath.Join(place, "app"), filepath.Join(place, "app2")
	requireOK(t, os.Mkdir(was, 0o700))
	p := openIn(t, dir, was)
	requireOK(t, p.Put(Record{Kind: "turn", Key: "one", Bytes: []byte("said")}))

	// An entry saved before folders were told apart gets what it lacks when it is opened.
	entry := filepath.Join(p.home, "project.json")
	data, err := os.ReadFile(entry)
	requireOK(t, err)
	if !strings.Contains(string(data), `"sign"`) {
		t.Skip("this disk does not say when a folder was made")
	}
	older := regexp.MustCompile(`,"sign":"[^"]*"`).ReplaceAll(data, nil)
	requireOK(t, os.WriteFile(entry, older, 0o600))
	openIn(t, dir, was)

	requireOK(t, os.Rename(was, is))
	p = openIn(t, dir, is)
	if r, ok, err := p.Get("turn", "one"); err != nil || !ok || string(r.Bytes) != "said" || p.Name != "app2" {
		t.Errorf("after renaming: %q %v %v in %s", r.Bytes, ok, err, p.Name)
	}
}

// moveToAnotherDisk leaves the folder with other numbers, as a move between disks does.
func moveToAnotherDisk(t *testing.T, from, to string) {
	t.Helper()
	requireOK(t, os.CopyFS(to, os.DirFS(from)))
	requireOK(t, os.RemoveAll(from))
}

func TestMovedToAnotherDisk(t *testing.T) {
	for _, yes := range []bool{true, false} {
		h, place := New(), t.TempDir()
		h.KeepIn(t.TempDir())
		open := func(folder string) *Project {
			t.Helper()
			p, err := h.Open(folder)
			requireOK(t, err)
			return p
		}
		asked := func(p *Project) string {
			t.Helper()
			was, ok, err := h.MaybeMoved(p)
			requireOK(t, err)
			if !ok {
				return "nothing"
			}
			return was.Name
		}
		was, is := filepath.Join(place, "app"), filepath.Join(place, "elsewhere")
		requireOK(t, os.Mkdir(was, 0o700))
		p := open(was)
		same(t, "the first project", asked(p), "nothing")
		requireOK(t, p.Put(Record{Kind: "turn", Key: "one", Bytes: []byte("said")}))
		moveToAnotherDisk(t, was, is)

		p = open(is)
		same(t, "after the move", asked(p), "app")
		requireOK(t, p.Put(Record{Kind: "turn", Key: "new", Bytes: []byte("meanwhile")}))
		p = open(is)
		same(t, "opened again without an answer", asked(p), "app")

		requireOK(t, h.AnswerMoved(p, yes))
		p = open(is)
		same(t, "after the answer", asked(p), "nothing")
		_, former, err := p.Get("turn", "one")
		requireOK(t, err)
		_, meanwhile, err := p.Get("turn", "new")
		requireOK(t, err)
		if former != yes || meanwhile == yes {
			t.Errorf("yes %v: former %v, meanwhile %v", yes, former, meanwhile)
		}
		if !yes {
			continue
		}
		copies, _, err := p.Copies()
		requireOK(t, err)
		if len(copies) != 1 || !copies[0].Same {
			t.Fatalf("copies: %+v", copies)
		}
		_, err = p.RestoreCopy(copies[0].ID)
		requireOK(t, err)
		if _, ok, _ := p.Get("turn", "new"); !ok {
			t.Error("what was saved meanwhile is lost")
		}
	}
}

func TestNothingToAskAboutAMove(t *testing.T) {
	h, place := New(), t.TempDir()
	h.KeepIn(t.TempDir())
	folder := func(name string) string {
		requireOK(t, os.MkdirAll(filepath.Join(place, name), 0o700))
		return filepath.Join(place, name)
	}
	open := func(name string, want bool) *Project {
		t.Helper()
		p, err := h.Open(folder(name))
		requireOK(t, err)
		if _, ok, err := h.MaybeMoved(p); err != nil || ok != want {
			t.Errorf("%s: asked %v, %v", name, ok, err)
		}
		return p
	}
	open("a", false)
	open("b", false) // the other one is there
	requireOK(t, os.RemoveAll(folder("a")))
	open("b", false) // not new
	c := open("c", true)
	open("a", false) // it is there again
	if _, ok, _ := h.MaybeMoved(c); ok {
		t.Error("asked about a folder that is there")
	}
	if err := h.AnswerMoved(c, true); err == nil {
		t.Error("took over a project whose folder is there")
	}
	requireOK(t, os.RemoveAll(folder("a")))
	requireOK(t, os.RemoveAll(folder("b")))
	open("d", false) // nobody can say which of the two
}
