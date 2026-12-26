//go:build unix

package project

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestExclusiveLaunch(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	requireOK(t, os.Symlink(folder, alias))
	a, b := openIn(t, dir, folder), openIn(t, dir, alias)
	if a.ID != b.ID {
		t.Fatal("alias split the project")
	}
	var wg sync.WaitGroup
	var entries [2]*Presence
	var failures [2]error
	handles := []*Project{a, b}
	for i, p := range handles {
		wg.Go(func() { entries[i], failures[i] = p.Enter() })
	}
	wg.Wait()
	i := 0
	if entries[i] == nil {
		i = 1
	}
	requireOK(t, failures[i])
	if !errors.Is(failures[1-i], ErrOpenElsewhere) {
		t.Fatalf("second launch: %v", failures)
	}
	owner, other := handles[i], handles[1-i]
	c, err := owner.SaveCopy()
	requireOK(t, err)
	r := Record{Kind: "turn", Key: "one", Bytes: []byte("finished")}
	requireOK(t, owner.Put(r))
	if _, err := owner.Enter(); !errors.Is(err, ErrOpenElsewhere) {
		t.Fatalf("duplicate: %v", err)
	}
	// A missing listing must never let a restore through.
	requireOK(t, os.Remove(entries[i].entry.File))
	if _, err := other.RestoreCopy(c.ID); !errors.Is(err, ErrOpenElsewhere) {
		t.Fatalf("restore: %v", err)
	}
	entries[i].Leave()
	next, err := other.Enter()
	requireOK(t, err)
	defer next.Leave()
	entries[i].Leave()
	if _, err := owner.Enter(); !errors.Is(err, ErrOpenElsewhere) {
		t.Fatalf("late leave: %v", err)
	}
	if err := owner.Put(Record{Kind: r.Kind, Key: r.Key}); err == nil {
		t.Fatal("late write")
	}
	got, ok, err := other.Get(r.Kind, r.Key)
	if err != nil || !ok || !bytes.Equal(got.Bytes, r.Bytes) {
		t.Fatalf("lost turn: %v %v", got, err)
	}
}

func TestDamagedRecord(t *testing.T) {
	p := openIn(t, t.TempDir(), t.TempDir())
	r := Record{Kind: "turn", Key: "O‘zbekcha Ўзбекча Привет 🌱\n\x00", Bytes: []byte("some text")}
	requireOK(t, p.Put(r))
	files, err := filepath.Glob(filepath.Join(p.records.Dir, "*", "*.record"))
	requireOK(t, err)
	data, err := os.ReadFile(files[0])
	requireOK(t, err)
	for _, broken := range [][]byte{data[:len(data)-1], []byte("{}\n"), []byte("{")} {
		requireOK(t, os.WriteFile(files[0], broken, 0600))
		_, _, err = p.Get(r.Kind, r.Key)
		plainFailure(t, err)
		_, err = p.List(r.Kind)
		plainFailure(t, err)
		plainFailure(t, p.Put(r))
		// A safety copy preserves even unreadable bytes. Its archive checksum
		// alone cannot establish that the saved record was whole.
		c, err := p.SaveCopy()
		requireOK(t, err)
		target := openIn(t, filepath.Dir(p.running), t.TempDir())
		requireOK(t, target.Put(r))
		if _, err = target.RestoreCopy(c.ID); !errors.Is(err, ErrCopyDamaged) {
			t.Fatalf("damaged record restored: %v", err)
		}
		if saved, ok, err := target.Get(r.Kind, r.Key); err != nil || !ok || !bytes.Equal(saved.Bytes, r.Bytes) {
			t.Fatal("restore replaced a good turn")
		}
		got, err := os.ReadFile(files[0])
		requireOK(t, err)
		if !bytes.Equal(got, broken) {
			t.Fatal("damage overwritten")
		}
	}
}

func plainFailure(t *testing.T, err error) {
	t.Helper()
	if err == nil || strings.ContainsAny(err.Error(), "/\n\x00{}") || !strings.HasSuffix(err.Error(), ".") {
		t.Errorf("expected a plain refusal, got %v", err)
	}
}

func TestRefusingDisk(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	p := openIn(t, dir, folder)
	for _, d := range []string{p.running, p.records.Dir, p.copies.Dir} {
		requireOK(t, os.WriteFile(d, nil, 0600))
	}
	requireOK(t, os.Mkdir(p.journal.File, 0700))
	_, err := p.Enter()
	plainFailure(t, err)
	p = openIn(t, dir, folder)
	_, err = p.SaveCopy()
	plainFailure(t, err)
	plainFailure(t, p.Put(Record{Kind: "x", Key: "y"}))
	plainFailure(t, p.Log(Line{Text: "Started."}))
	requireOK(t, os.WriteFile(filepath.Join(p.home, "project.json"), []byte("{"), 0600))
	h := New()
	h.KeepIn(dir)
	_, err = h.Open(folder)
	plainFailure(t, err)
}

func TestManyTurns(t *testing.T) {
	if testing.Short() {
		t.Skip("large copy")
	}
	dir, folder := t.TempDir(), t.TempDir()
	p := openIn(t, dir, folder)
	text := "O‘zbekcha Ўзбекча Привет 🌱\n\x00\x1b"
	start := time.Now()
	for i := range 1000 {
		requireOK(t, p.Put(Record{Kind: "turn", Key: fmt.Sprint(i, text), Bytes: []byte(text)}))
	}
	large := bytes.Repeat([]byte(text), (8<<20)/len(text))
	requireOK(t, p.Put(Record{Kind: "turn", Key: text, Bytes: large}))
	saved := time.Now()
	c, err := p.SaveCopy()
	requireOK(t, err)
	packed := time.Now()
	requireOK(t, p.Delete("turn", text))
	_, err = p.RestoreCopy(c.ID)
	requireOK(t, err)
	restored := time.Now()
	all, err := openIn(t, dir, folder).List("turn")
	requireOK(t, err)
	if len(all) != 1001 || all[1000].Key != text || !bytes.Equal(all[1000].Bytes, large) {
		t.Fatal("round trip")
	}
	t.Logf("1000 small + %d bytes: put %v, copy %v, restore %v, reopen/list %v", len(large), saved.Sub(start), packed.Sub(saved), restored.Sub(packed), time.Since(restored))
}

func TestRestartDuringRestore(t *testing.T) {
	// Each rename is atomic. Reopen on either side of every one, including
	// the removal of a formerly absent file during rollback.
	for stop := range 11 {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			dir, folder := t.TempDir(), t.TempDir()
			p := openIn(t, dir, folder)
			active := filepath.Join(p.home, ".restoring")
			write := func(name, text string) {
				file := filepath.Join(p.home, name)
				requireOK(t, os.MkdirAll(filepath.Dir(file), 0700))
				requireOK(t, os.WriteFile(file, []byte(text), 0600))
			}
			write("records/a", "current")
			write("places/map/a", "current")
			write(".restoring/new/records/a", "replacement")
			write(".restoring/new/places/map/a", "replacement")
			write(".restoring/new/journal.jsonl", "replacement")
			plan := `[{"Name":"records","Had":true},{"Name":"places/map","Had":true},{"Name":"journal.jsonl","Had":false}]`
			sum := sha256.Sum256([]byte(plan))
			write(".restoring/plan", string(sum[:])+plan)
			moves := [][2]string{
				{"records", ".restoring/old/records"},
				{".restoring/new/records", "records"},
				{"places/map", ".restoring/old/places/map"},
				{".restoring/new/places/map", "places/map"},
				{".restoring/new/journal.jsonl", "journal.jsonl"},
				{"journal.jsonl", ".restoring/new/journal.jsonl"},
				{"places/map", ".restoring/new/places/map"},
				{".restoring/old/places/map", "places/map"},
				{"records", ".restoring/new/records"},
				{".restoring/old/records", "records"},
			}
			for _, m := range moves[:stop] {
				dst := filepath.Join(p.home, m[1])
				requireOK(t, os.MkdirAll(filepath.Dir(dst), 0700))
				requireOK(t, os.Rename(filepath.Join(p.home, m[0]), dst))
			}
			for range 2 {
				p = openIn(t, dir, folder)
				if _, err := os.Stat(active); !os.IsNotExist(err) {
					t.Errorf("unfinished restore: %v", err)
				}
				for _, file := range []string{"records/a", "places/map/a"} {
					data, err := os.ReadFile(filepath.Join(p.home, file))
					if err != nil || string(data) != "current" {
						t.Fatalf("%s: %s %v", file, data, err)
					}
				}
				if _, err := os.Stat(p.journal.File); !os.IsNotExist(err) {
					t.Fatal("unexpected journal")
				}
			}
		})
	}
}

func TestParentAfterLink(t *testing.T) {
	dir, real := t.TempDir(), t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	child := filepath.Join(real, "child")
	requireOK(t, os.Mkdir(child, 0700))
	requireOK(t, os.Symlink(child, link))
	if openIn(t, dir, link+"/..").ID != openIn(t, dir, real).ID {
		t.Fatal("parent of a link target opened the wrong project")
	}
}

func TestUnfinishedFiles(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	p := openIn(t, dir, folder)
	requireOK(t, p.Put(Record{Kind: "turn", Key: "key", Bytes: []byte("kept")}))
	requireOK(t, p.Log(Line{Text: "Old."}))
	files, err := filepath.Glob(filepath.Join(p.records.Dir, "*", "*.record"))
	requireOK(t, err)
	for _, d := range []string{p.home, filepath.Dir(files[0]), p.running, p.copies.Dir, filepath.Join(p.home, ".stage-1", "new")} {
		requireOK(t, os.MkdirAll(d, 0700))
		requireOK(t, os.WriteFile(filepath.Join(d, ".new-cut"), []byte("{"), 0600))
		p = openIn(t, dir, folder)
		if got, ok, err := p.Get("turn", "key"); err != nil || !ok || string(got.Bytes) != "kept" {
			t.Fatalf("turn: %v %v", got, err)
		}
	}
	if all, n, err := p.Copies(); err != nil || n != 0 || len(all) != 0 {
		t.Fatal("partial archive listed")
	}
	if live, err := p.Running(); err != nil || len(live) != 0 {
		t.Fatal("partial launch listed")
	}
	requireOK(t, p.Log(Line{Text: "Salom\x00🌱\x1b Привет"}))
	lines, err := p.LastLines(2)
	requireOK(t, err)
	if len(lines) != 2 || lines[1].Text != "Salom 🌱 Привет" {
		t.Fatalf("lines: %+v", lines)
	}
}

func TestUnsafeRecovery(t *testing.T) {
	for _, name := range []string{".restore-1", ".restoring"} {
		dir, folder := t.TempDir(), t.TempDir()
		p := openIn(t, dir, folder)
		old := filepath.Join(p.home, name, "old", "records")
		requireOK(t, os.MkdirAll(old, 0700))
		requireOK(t, os.WriteFile(filepath.Join(p.home, name, "plan"), []byte("["), 0600))
		h := New()
		h.KeepIn(dir)
		for range 2 {
			_, err := h.Open(folder)
			plainFailure(t, err)
			_, err = os.Stat(old)
			requireOK(t, err)
		}
	}
}

func TestCopyRefusesMissingData(t *testing.T) {
	p := openIn(t, t.TempDir(), t.TempDir())
	place, err := p.Place("map")
	requireOK(t, err)
	file := filepath.Join(place, "one.txt")
	requireOK(t, os.WriteFile(file, []byte("before"), 0600))
	c, err := p.SaveCopy("map/one.txt")
	requireOK(t, err)
	archive, err := os.ReadFile(filepath.Join(p.copies.Dir, c.ID+".marshal-copy"))
	requireOK(t, err)
	bad := repack(t, archive, func(name, text string) (string, string) {
		if name == "manifest.json" {
			text = strings.Replace(text, `"places":["map/one.txt"]`, `"places":["map/one.txt","map/two.txt"]`, 1)
		}
		return name, text
	})
	if _, err := p.TakeCopy(bytes.NewReader(bad)); !errors.Is(err, ErrCopyDamaged) {
		t.Fatalf("missing file accepted: %v", err)
	}
	requireOK(t, os.Rename(place, place+"-original"))
	outside := t.TempDir()
	requireOK(t, os.Symlink(outside, place))
	_, err = p.RestoreCopy(c.ID)
	plainFailure(t, err)
	if _, err = os.Stat(filepath.Join(outside, "one.txt")); !os.IsNotExist(err) {
		t.Fatal("restore followed a link")
	}
}

func TestRestoreRefusesBusyData(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	p, helper := openIn(t, dir, folder), openIn(t, dir, folder)
	c, err := p.SaveCopy()
	requireOK(t, err)
	release, err := helper.access(true)
	requireOK(t, err)
	_, err = p.RestoreCopy(c.ID)
	plainFailure(t, err)
	requireOK(t, helper.Put(Record{Kind: "turn", Key: "new"}))
	release()
	before, err := p.RestoreCopy(c.ID)
	requireOK(t, err)
	_, err = p.RestoreCopy(before.ID)
	requireOK(t, err)
	if _, ok, err := p.Get("turn", "new"); !ok || err != nil {
		t.Fatalf("missing safety record: %v", err)
	}
}
