//go:build unix

package project

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopies(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	p := openIn(t, dir, folder)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, text string) {
		t.Helper()
		place, err := p.Place("maps")
		must(err)
		must(os.MkdirAll(filepath.Join(place, filepath.Dir(name)), 0o700))
		must(os.WriteFile(filepath.Join(place, name), []byte(text), 0o600))
	}
	// What the project has: its turns, the two files of the place, the journal.
	now := func(p *Project) string {
		t.Helper()
		turns, err := p.List("turn")
		must(err)
		var all []string
		for _, r := range turns {
			all = append(all, r.Key+"="+string(r.Bytes))
		}
		for _, name := range []string{"kept/1", "index/1"} {
			data, _ := os.ReadFile(filepath.Join(p.home, "places", "maps", name))
			all = append(all, name+"="+string(data))
		}
		return strings.Join(all, " ")
	}
	must(p.Put(Record{Kind: "turn", Key: "a", Bytes: []byte("first")}))
	must(p.Log(Line{Text: "Before the copy."}))
	write("kept/1", "map one")
	write("index/1", "old index")
	c, err := p.SaveCopy("maps/kept", "missing")
	must(err)
	if !c.Same || c.Safety || c.Folder != p.Folder || c.Size == 0 || c.Made.IsZero() {
		t.Errorf("%+v", c)
	}
	must(p.CheckCopy(c.ID))

	must(p.Put(Record{Kind: "turn", Key: "a", Bytes: []byte("changed")}))
	must(p.Put(Record{Kind: "turn", Key: "b", Bytes: []byte("later")}))
	write("kept/1", "map two")
	write("index/1", "new index")
	changed := now(p)
	before, err := p.RestoreCopy(c.ID)
	must(err)
	if got := now(p); got != "a=first kept/1=map one index/1=new index" {
		t.Errorf("brought back: %s", got)
	}
	if lines, _ := p.LastLines(9); len(lines) != 2 || lines[0].Text != "Before the copy." {
		t.Errorf("journal: %+v", lines)
	}
	_, err = p.RestoreCopy(before.ID)
	must(err)
	if got := now(p); got != changed || !before.Safety {
		t.Errorf("and the way back: %s, %+v", got, before)
	}
	if left, _ := filepath.Glob(filepath.Join(p.home, ".*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}

	// Another computer, where the project has another id and nothing saved.
	in, err := p.OpenCopy(c.ID)
	must(err)
	packed, err := io.ReadAll(in)
	must(errors.Join(err, in.Close()))
	far := openIn(t, t.TempDir(), t.TempDir())
	taken, err := far.TakeCopy(bytes.NewReader(packed))
	must(err)
	if taken.Same || taken.Folder != p.Folder {
		t.Errorf("%+v", taken)
	}
	_, err = far.RestoreCopy(taken.ID)
	must(err)
	if got := now(far); got != "a=first kept/1=map one index/1=" {
		t.Errorf("elsewhere: %s", got)
	}
	if lines, _ := far.LastLines(9); len(lines) != 2 || lines[0].Text != "Before the copy." {
		t.Errorf("the journal elsewhere: %+v", lines)
	}

	// Another Marshal in the same project.
	other := openIn(t, dir, folder)
	entry, err := other.Enter()
	must(err)
	if _, err := p.RestoreCopy(c.ID); !errors.Is(err, ErrOpenElsewhere) {
		t.Errorf("with another Marshal: %v", err)
	}
	entry.Leave()

	// Damaged and forged copies change nothing.
	file := filepath.Join(dir, "copies", c.ID+".marshal-copy")
	for name, data := range map[string][]byte{
		"cut":     packed[:len(packed)/2],
		"changed": repack(t, packed, func(name, text string) (string, string) { return name, strings.Replace(text, "first", "worst", 1) }),
		"added":   repack(t, packed, func(name, text string) (string, string) { return name, text }, "records/x"),
		"outside": repack(t, packed, func(name, text string) (string, string) {
			if name == "journal.jsonl" {
				return "places/maps/kept/../../../x", text
			}
			return name, strings.Replace(text, `"journal.jsonl"`, `"places/maps/kept/../../../x"`, 1)
		}),
		"empty": nil,
	} {
		must(os.WriteFile(file, data, 0o600))
		if err := p.CheckCopy(c.ID); !errors.Is(err, ErrCopyDamaged) {
			t.Errorf("%s: checked with %v", name, err)
		}
		if _, err := p.RestoreCopy(c.ID); !errors.Is(err, ErrCopyDamaged) {
			t.Errorf("%s: brought back with %v", name, err)
		}
		if _, err := p.TakeCopy(bytes.NewReader(data)); !errors.Is(err, ErrCopyDamaged) {
			t.Errorf("%s: taken with %v", name, err)
		}
	}
	if got := now(p); got != changed {
		t.Errorf("a damaged copy changed something: %s", got)
	}
	must(os.WriteFile(file, nil, 0o600))
	all, unreadable, err := p.Copies()
	if err != nil || unreadable != 1 || len(all) != 2 { // the two saved before a restore
		t.Errorf("%+v, %d, %v", all, unreadable, err)
	}
	for _, id := range []string{c.ID, before.ID, "../x", "nothing", ""} {
		if err := p.RemoveCopy(id); err != nil {
			t.Errorf("%q: %v", id, err)
		}
	}
	if all, unreadable, _ := p.Copies(); len(all) != 1 || unreadable != 0 {
		t.Errorf("after removing: %+v, %d", all, unreadable)
	}
	if _, err := p.RestoreCopy(c.ID); err == nil {
		t.Error("a removed copy was brought back")
	}
}

// repack packs a copy again with other names and texts, and with more files.
func repack(t *testing.T, packed []byte, change func(name, text string) (string, string), more ...string) []byte {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(packed), int64(len(packed)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	add := func(name, text string) {
		f, err := w.Create(name)
		if err == nil {
			_, err = f.Write([]byte(text))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range z.File {
		in, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(in)
		in.Close()
		add(change(f.Name, string(data)))
	}
	for _, name := range more {
		add(name, "x")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
