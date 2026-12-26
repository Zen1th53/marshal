//go:build unix

package project

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/project/running"
)

func TestRunning(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	list := func(p *Project) []Running {
		t.Helper()
		all, err := p.Running()
		if err != nil {
			t.Fatal(err)
		}
		return all
	}
	p, second, other := openIn(t, dir, folder), openIn(t, dir, folder), openIn(t, dir, t.TempDir())
	if all := list(p); len(all) != 0 { // opening alone lists nothing
		t.Fatalf("%+v", all)
	}
	var in []interface{ Leave() }
	for _, one := range []*Project{p, second, other} {
		if one == second {
			if _, err := second.Enter(); !errors.Is(err, ErrOpenElsewhere) {
				t.Fatalf("second launch: %v", err)
			}
			// An older version can still publish a separate listing for this folder.
			legacy, err := running.Enter(second.running, running.Marshal{Project: second.ID, Folder: second.Folder, Started: time.Now().UTC()})
			if err != nil {
				t.Fatal(err)
			}
			in = append(in, legacy)
			continue
		}
		e, err := one.Enter()
		if err != nil {
			t.Fatal(err)
		}
		in = append(in, e)
	}
	// What a program that crashed left behind.
	left := filepath.Join(dir, "running", "1.run")
	if err := os.WriteFile(left, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	all := list(p)
	if len(all) != 3 || !all[0].Self || all[1].Self || all[2].Self || !all[0].Same || !all[1].Same || all[2].Same ||
		all[2].Folder != other.Folder || all[2].Name != other.Name || all[0].Started.IsZero() {
		t.Errorf("%+v", all)
	}
	if _, err := os.Stat(left); err == nil {
		t.Error("the leftover is still there")
	}
	in[1].Leave()
	if all = list(second); len(all) != 2 || all[0].Self {
		t.Errorf("after one left: %+v", all)
	}
	runtime.KeepAlive(in) // a Marshal that nobody holds any more is closed, and then it has left
}

// One program goes from one project to another, and opens one anew.
func TestAnotherProject(t *testing.T) {
	dir, folder, next := t.TempDir(), t.TempDir(), t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	first := openIn(t, dir, folder)
	in, err := first.Enter()
	must(err)
	must(first.Put(Record{Kind: "turn", Key: "a", Bytes: []byte("first")}))

	second := openIn(t, dir, next)
	must(second.Put(Record{Kind: "turn", Key: "a", Bytes: []byte("second")}))
	if r, _, err := first.Get("turn", "a"); err != nil || string(r.Bytes) != "first" {
		t.Errorf("the project before: %q, %v", r.Bytes, err)
	}
	alone := func(p *Project, self bool) {
		t.Helper()
		all, err := p.Running()
		must(err)
		if len(all) != 1 || all[0].Folder != p.Folder || !all[0].Same || all[0].Self != self || all[0].Started.IsZero() {
			t.Errorf("%+v", all)
		}
	}
	in.Leave()
	in, err = second.Enter()
	must(err)
	alone(second, true)
	alone(openIn(t, dir, next), false) // as another program sees it

	// Opened anew, it may still bring back a copy: nobody else is there.
	c, err := second.SaveCopy()
	must(err)
	again := openIn(t, dir, next)
	in.Leave()
	in, err = again.Enter()
	must(err)
	alone(again, true)
	_, err = again.RestoreCopy(c.ID)
	must(err)

	in.Leave()
	if all, err := again.Running(); err != nil || len(all) != 0 {
		t.Errorf("after leaving: %+v, %v", all, err)
	}
}

// What a window shows when the chosen folder cannot be opened.
func TestFolderThatCannotBeOpened(t *testing.T) {
	h, place := New(), t.TempDir()
	h.KeepIn(t.TempDir())
	file, gone := filepath.Join(place, "file"), filepath.Join(place, "gone")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for folder, want := range map[string]string{
		"":   "No folder was chosen.",
		file: file + " is a file, not a folder.",
		gone: "There is no folder " + gone + ".",
	} {
		if _, err := h.Open(folder); err == nil || err.Error() != want {
			t.Errorf("%q: %v", folder, err)
		}
	}
	if all, err := h.Recent(); err != nil || len(all) != 0 {
		t.Errorf("remembered: %+v, %v", all, err)
	}
}

// The journal says that a Marshal was killed, once, and nothing of one that closed.
func TestKilledIsInTheJournal(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	killed, other := openIn(t, dir, folder), openIn(t, dir, t.TempDir())
	lines := func(p *Project) (texts []string) {
		t.Helper()
		all, err := p.LastLines(9)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range all {
			texts = append(texts, l.Text)
		}
		return texts
	}
	kill := func() {
		t.Helper()
		in, err := killed.Enter()
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(in.entry.File)
		if err != nil {
			t.Fatal(err)
		}
		in.Leave()
		if err := os.WriteFile(in.entry.File, data, 0o600); err != nil { // there, and nobody holds it
			t.Fatal(err)
		}
	}
	if err := killed.Log(Line{Text: "A turn started."}); err != nil {
		t.Fatal(err)
	}
	kill()
	if got := lines(killed); len(got) != 1 {
		t.Fatalf("before anybody looked: %q", got)
	}
	in, err := openIn(t, dir, folder).Enter() // the next start
	if err != nil {
		t.Fatal(err)
	}
	if got := lines(killed); len(got) != 2 || !strings.Contains(got[1], "ended without closing") {
		t.Fatalf("after the next start: %q", got)
	}
	in.Leave()

	kill()
	for range 2 { // a Marshal in another folder looks first
		if _, err := other.Running(); err != nil {
			t.Fatal(err)
		}
	}
	if got := lines(killed); len(got) != 3 || !strings.Contains(got[2], "ended without closing") {
		t.Errorf("found from another folder: %q", got)
	}
	if got := lines(other); len(got) != 0 {
		t.Errorf("in the wrong journal: %q", got)
	}
}
