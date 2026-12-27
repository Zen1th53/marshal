//go:build unix

package project

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeIn(t *testing.T, home string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		file := filepath.Join(home, name)
		requireOK(t, os.MkdirAll(filepath.Dir(file), 0o700))
		requireOK(t, os.WriteFile(file, []byte(text), 0o600))
	}
}

func enterAndLeave(t *testing.T, p *Project) {
	t.Helper()
	in, err := p.Enter()
	requireOK(t, err)
	in.Leave()
}

func warnings(t *testing.T, p *Project) (n int) {
	t.Helper()
	lines, err := p.LastLines(99)
	requireOK(t, err)
	for _, l := range lines {
		if l.Kind == "warning" {
			n++
		}
	}
	return n
}

// An earlier version that was cut off while it brought a copy back left a folder with
// what it had moved out of the way. Where it stopped differs.
func TestLeftoverOfEarlierRestore(t *testing.T) {
	const work = ".restore-1/"
	cases := map[string]struct {
		remove string            // what is not in its place any more
		left   map[string]string // in the folder of the restore
		turn   string            // what the project has afterwards
		place  string
		told   int
		aside  bool // is something kept beside it?
	}{
		"while unpacking": {"", map[string]string{"new/records/x": "copy"}, "now", "now", 0, false},
		"nothing in it":   {"", nil, "now", "now", 0, false},
		"after the end":   {"", map[string]string{"old/records/x": "before", "old/places/map/x": "before"}, "now", "now", 1, true},
		"records on their way": {"records", map[string]string{
			"old/records/": "", "new/records/x": "copy", "new/places/map/x": "copy"}, "now", "now", 1, false},
		"records on their way, and new ones since": {"", map[string]string{
			"old/records/x": "before", "new/records/x": "copy"}, "now", "now", 1, true},
		"a place on its way": {"places/map", map[string]string{
			"old/records/x": "before", "old/places/map/": "", "new/places/map/x": "copy"}, "now", "now", 1, true},
		"a place that the copy did not have": {"places/map", map[string]string{
			"old/records/x": "before", "old/places/map/x": "before"}, "now", "", 1, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir, folder := t.TempDir(), t.TempDir()
			p := openIn(t, dir, folder)
			requireOK(t, p.Put(Record{Kind: "turn", Key: "one", Bytes: []byte("now")}))
			writeIn(t, p.home, map[string]string{"places/map/x": "now"})
			requireOK(t, os.MkdirAll(filepath.Join(p.home, work), 0o700))
			for file, text := range c.left {
				if whole, ok := strings.CutSuffix(file, "/"); ok { // moved there as it was
					requireOK(t, os.MkdirAll(filepath.Dir(filepath.Join(p.home, work, whole)), 0o700))
					requireOK(t, os.Rename(filepath.Join(p.home, c.remove), filepath.Join(p.home, work, whole)))
				} else {
					writeIn(t, p.home, map[string]string{work + file: text})
				}
			}
			if c.remove != "" {
				requireOK(t, os.RemoveAll(filepath.Join(p.home, c.remove)))
			}
			for range 2 {
				p = openIn(t, dir, folder)
				r, _, err := p.Get("turn", "one")
				requireOK(t, err)
				enterAndLeave(t, p)
				if _, err := os.Stat(filepath.Join(p.records.Dir, "x")); err == nil {
					t.Error("records of two times are mixed")
				}
				place, _ := os.ReadFile(filepath.Join(p.home, "places", "map", "x"))
				if string(r.Bytes) != c.turn || string(place) != c.place {
					t.Errorf("turn %q, place %q", r.Bytes, place)
				}
			}
			if n := warnings(t, p); n != c.told {
				t.Errorf("told %d times", n)
			}
			if left, _ := filepath.Glob(filepath.Join(p.home, work)); len(left) != 0 {
				t.Errorf("left: %v", left)
			}
			if kept, _ := filepath.Glob(filepath.Join(p.home, "aside-*")); (len(kept) == 1) != c.aside {
				t.Errorf("kept beside: %v", kept)
			}
		})
	}
}

// What a restore unpacked and did not remove goes at the next start, but not while
// another Marshal has the project.
func TestUnpackedCopiesDoNotPileUp(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	p := openIn(t, dir, folder)
	stages := func() int {
		left, _ := filepath.Glob(filepath.Join(p.home, ".stage-*"))
		return len(left)
	}
	in, err := p.Enter()
	requireOK(t, err)
	writeIn(t, p.home, map[string]string{".stage-1/new/records/x": "copy", ".stage-2/old/records/x": "before"})
	other := openIn(t, dir, folder)
	if _, err := other.Enter(); err == nil || stages() != 2 {
		t.Fatalf("taken from a running one: %v, %d left", err, stages())
	}
	in.Leave()
	enterAndLeave(t, openIn(t, dir, folder))
	if stages() != 0 {
		t.Errorf("%d left", stages())
	}
}

// The journal says once that a restore was undone.
func TestUndoneRestoreIsInTheJournal(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	p := openIn(t, dir, folder)
	requireOK(t, p.Log(Line{Text: "Before."}))
	plan := `[{"Name":"records","Had":false}]`
	sum := sha256.Sum256([]byte(plan))
	writeIn(t, p.home, map[string]string{".restoring/plan": string(sum[:]) + plan, "records/x": "copy"})
	for range 2 {
		p = openIn(t, dir, folder)
		enterAndLeave(t, p)
	}
	if n := warnings(t, p); n != 1 {
		t.Errorf("told %d times", n)
	}
}
