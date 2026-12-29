package marshal

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/project"
)

// Versions up to 1.1.2 kept the title of a forgotten memory in the record that says that it is
// gone. The next start takes it out here and out of the saved copies, and a copy that comes
// back brings no title with it. The name of a dropped proposal stays.
func TestEarlierTitlesLeaveTheRecordsAndTheCopies(t *testing.T) {
	state, folder := t.TempDir(), t.TempDir()
	r, _ := beginDuo(t, folder, state)
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for key, one := range map[string]string{
		"one": `{"id":"one","title":"KESTREL41","kind":"fact","by":"user","forgotten":true,"kept":true,"at":"2026-12-01T09:00:00Z"}`,
		"two": `{"id":"two","title":"HERON44","kind":"fact","by":"agent","kept":false,"at":"2026-12-01T09:00:00Z"}`,
	} {
		if err := r.opened.Put(project.Record{Kind: "memory-gone", Key: key, Bytes: []byte(one), Time: at}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.needsOfWeb().Copies.Save(); err != nil {
		t.Fatal(err)
	}
	with, files := copiesWith(t, state, "KESTREL41")
	if with != 1 {
		t.Fatal("the copy does not have it")
	}
	old, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	r.close()
	r, _ = beginDuo(t, folder, state)
	defer func() { r.close() }()
	cleaningEnds(t, r)
	nowhere := func(state, when string) {
		t.Helper()
		if with, _ := copiesWith(t, state, "KESTREL41"); with != 0 {
			t.Errorf("%s: %d copies have the title", when, with)
		}
		err := filepath.WalkDir(state, func(at string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return err
			}
			data, err := os.ReadFile(at)
			if strings.Contains(string(data), "KESTREL41") {
				t.Errorf("%s: %s has the title", when, at)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	nowhere(state, "after the start")
	if with, _ := copiesWith(t, state, "HERON44"); with != 1 {
		t.Error("the name of the dropped one went")
	}
	all, err := r.needsOfTerminal(nil).Memory.Gone()
	if err != nil || len(all) != 2 {
		t.Fatal(all, err)
	}

	// A project that knows nothing of it brings such a copy back, and is opened again.
	other, elsewhere := t.TempDir(), t.TempDir()
	to, _ := beginDuo(t, elsewhere, other)
	added, err := to.opened.TakeCopy(bytes.NewReader(old))
	if err != nil {
		t.Fatal(err)
	}
	if told, back := to.bringBack(added.ID); !back {
		t.Fatal(told)
	}
	to.close()
	to, _ = beginDuo(t, elsewhere, other)
	defer to.close()
	cleaningEnds(t, to)
	if all, err := to.needsOfTerminal(nil).Memory.Gone(); err != nil || len(all) != 2 {
		t.Error("what the copy knew of it is lost", all, err)
	}
	nowhere(other, "after a copy was brought back")
}
