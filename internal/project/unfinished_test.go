//go:build unix

package project

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A put that was cut off leaves the words of its record in a file without the record's name.
// Delete takes that away too, and not what another record's put is writing just now.
func TestDeleteTakesUnfinishedPuts(t *testing.T) {
	p := openIn(t, t.TempDir(), t.TempDir())
	for _, key := range []string{"mine", "other"} {
		requireOK(t, p.Put(Record{Kind: "note", Key: key, Bytes: []byte("old words of " + key)}))
	}
	files, err := filepath.Glob(filepath.Join(p.records.Dir, "*", "*.record"))
	if err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	dir := filepath.Dir(files[0])
	leave := func(name string, data []byte, age time.Duration) string {
		file := filepath.Join(dir, ".new-"+name)
		requireOK(t, os.WriteFile(file, data, 0o600))
		at := time.Now().Add(-age)
		requireOK(t, os.Chtimes(file, at, at))
		return file
	}
	var mine, other []byte
	for _, file := range files {
		data, err := os.ReadFile(file)
		requireOK(t, err)
		if bytes.Contains(data, []byte("mine")) {
			mine = data
		} else {
			other = data
		}
	}
	gone := []string{leave("1", mine, 0), leave("2", mine[:len(mine)-4], 0), leave("3", mine[:9], 2*time.Hour)}
	stays := []string{leave("4", other, 0), leave("5", nil, 0)}
	for range 2 { // the second time there is nothing left
		requireOK(t, p.Delete("note", "mine"))
	}
	for _, file := range gone {
		if _, err := os.Stat(file); err == nil {
			t.Errorf("%s is still there", filepath.Base(file))
		}
	}
	for _, file := range stays {
		if _, err := os.Stat(file); err != nil {
			t.Error(err)
		}
	}
	if _, found, err := p.Get("note", "other"); !found || err != nil {
		t.Error(found, err)
	}
}

// leftBeside puts what a save left that did not end beside the records of a kind.
func leftBeside(t *testing.T, p *Project, kind, name string, data []byte) string {
	t.Helper()
	requireOK(t, p.Put(Record{Kind: kind, Key: "any", Bytes: []byte("any")}))
	files, err := filepath.Glob(filepath.Join(p.records.Dir, "*", "*.record"))
	requireOK(t, err)
	for _, file := range files {
		if saved, _ := os.ReadFile(file); bytes.HasPrefix(saved, []byte(`{"kind":"`+kind+`","key":"any"`)) {
			left := filepath.Join(filepath.Dir(file), ".new-"+name)
			requireOK(t, os.WriteFile(left, data, 0o600))
			return left
		}
	}
	t.Fatal("no folder of that kind")
	return ""
}

func isThere(file string) bool {
	_, err := os.Lstat(file)
	return err == nil
}

// A put writes its first line whole and right, or not yet to its end. So a whole one that
// is wrong is no put that runs, however new it is.
func TestDeleteTakesDamagedPutsAtOnce(t *testing.T) {
	for name, first := range map[string]string{"no key": "{}", "null": "null", "not JSON": "\x00\x00"} {
		t.Run(name, func(t *testing.T) {
			p := openIn(t, t.TempDir(), t.TempDir())
			left := leftBeside(t, p, "note", "1", []byte(first+"\nforgotten words"))
			requireOK(t, p.Delete("note", "mine"))
			if isThere(left) {
				t.Error("its words are still there")
			}
		})
	}
}

// Something odd beside the records does not keep a record from being deleted.
func TestDeleteBesideWhatCannotBeRead(t *testing.T) {
	p := openIn(t, t.TempDir(), t.TempDir())
	closed := leftBeside(t, p, "note", "closed", []byte("words"))
	requireOK(t, os.Chmod(closed, 0))
	folder := filepath.Join(filepath.Dir(closed), ".new-folder")
	requireOK(t, os.Mkdir(folder, 0o700))
	requireOK(t, p.Delete("note", "any"))
	if _, found, err := p.Get("note", "any"); found || err != nil {
		t.Error(found, err)
	}
	if isThere(closed) || !isThere(folder) {
		t.Errorf("closed file there: %v, folder there: %v", isThere(closed), isThere(folder))
	}
}

// Who enters clears away every put that did not end: also of a record that is gone, which
// nobody deletes again, and one that a power cut damaged. While somebody uses the data, one
// of these can be a put that runs, so they stay, and Marshal starts all the same.
func TestEnterTakesUnfinishedPuts(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	p := openIn(t, dir, folder)
	left := []string{
		leftBeside(t, p, "note", "1", []byte(`{"kind":"note","key":"gone long ago","time":"2026-01-02T03:04:05Z"}`+"\nforgotten words")),
		leftBeside(t, p, "note", "2", []byte("\x00\x00\x00 forgotten words")),
		leftBeside(t, p, "turn", "3", []byte(`{"kind":"tu`)),
	}
	there := func() (n int) {
		for _, file := range left {
			if isThere(file) {
				n++
			}
		}
		return n
	}
	release, err := openIn(t, dir, folder).access(true)
	requireOK(t, err)
	enterAndLeave(t, p)
	if there() != len(left) {
		t.Errorf("taken from a put that may run: %d left", there())
	}
	release()
	enterAndLeave(t, p)
	if there() != 0 {
		t.Errorf("%d left", there())
	}
	for _, kind := range []string{"note", "turn"} {
		if _, found, err := p.Get(kind, "any"); !found || err != nil {
			t.Error(kind, found, err)
		}
	}
}
