package marshal

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/project"
)

// holdersOf names every file of a state folder that has a word, also those inside a saved copy.
func holdersOf(t *testing.T, state, word string) (all []string) {
	t.Helper()
	err := filepath.WalkDir(state, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(state, path)
		if bytes.Contains(data, []byte(word)) {
			all = append(all, name)
		}
		if !strings.HasSuffix(name, ".marshal-copy") {
			return nil
		}
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return err
		}
		for _, one := range z.File {
			in, err := one.Open()
			if err != nil {
				return err
			}
			data, err := io.ReadAll(in)
			in.Close()
			if err != nil {
				return err
			}
			if bytes.Contains(data, []byte(word)) {
				all = append(all, name+": "+one.Name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// The title of a forgotten memory goes as its text does: out of the state folder and out of the
// saved copies. That one was forgotten stays in the list of both windows.
func TestTheTitleOfAForgottenMemoryGoesToo(t *testing.T) {
	const word = "QARAQUM71"
	state := t.TempDir()
	r, _ := beginDuo(t, t.TempDir(), state)
	defer r.close()
	p, _ := startPage(t, r)
	at := time.Now().UTC()
	waits, err := json.Marshal(map[string]any{"id": "proposal", "title": "The " + word + " gate", "body": "It is locked.", "kind": "fact", "by": "agent", "conversation": "",
		"kept": false, "made": at, "changed": at})
	if err == nil {
		err = r.opened.Put(project.Record{Kind: "memory", Key: "proposal", Bytes: waits, Time: at})
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := r.chooseMemoryBeside("proposal", "keep", at, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := r.needsOfWeb().Copies.Save(); err != nil {
		t.Fatal(err)
	}
	one, err := r.memory.Search(word)
	if err != nil || len(one) != 1 {
		t.Fatal(one, err)
	}
	p.do("memory", "delete", map[string]any{"id": one[0].ID, "seen": one[0].Changed})
	cleaningEnds(t, r)
	if err := r.needsOfWeb().Copies.Save(); err != nil {
		t.Fatal(err)
	}
	if all := holdersOf(t, state, word); len(all) > 0 {
		t.Errorf("the title is still in %q", all)
	}
	gone, err := r.needsOfTerminal(nil).Memory.Gone()
	if err != nil || len(gone) != 1 {
		t.Errorf("the terminal lists %+v, %v", gone, err)
	}
}

// What an earlier version wrote of a forgotten memory loses its title at the next start: the
// list, the journal and the saved copies. One that was only dropped keeps its name, and a copy
// that is brought back brings no title.
func TestTitlesOfAnEarlierVersionGoToo(t *testing.T) {
	const word, stays = "QARAQUM71", "SAXAUL55"
	state, folder := t.TempDir(), t.TempDir()
	r, _ := beginDuo(t, folder, state)
	defer func() { r.close() }()
	at := time.Now().UTC().Add(-time.Hour)
	for id, text := range map[string]string{
		"old":  `{"id":"old","title":"The ` + word + ` gate","kind":"fact","by":"user","kept":true,"at":"` + at.Format(time.RFC3339Nano) + `"}`,
		"drop": `{"id":"drop","title":"The ` + stays + ` gate","kind":"fact","by":"agent","kept":false,"at":"` + at.Format(time.RFC3339Nano) + `"}`,
	} {
		if err := r.opened.Put(project.Record{Kind: "memory-gone", Key: id, Bytes: []byte(text), Time: at}); err != nil {
			t.Fatal(err)
		}
	}
	for how, title := range map[string]string{"kept": word, "forgotten": word, "dropped": stays} {
		r.noteHere("memory", "A memory was "+how+".", "The memory “The "+title+" gate” was "+how+".")
	}
	if err := r.needsOfWeb().Copies.Save(); err != nil {
		t.Fatal(err)
	}
	if all := holdersOf(t, state, word); len(all) != 4 { // the list and the journal, here and in the copy
		t.Fatalf("not as an earlier version left it: %q", all)
	}
	look := func(when string) {
		t.Helper()
		cleaningEnds(t, r)
		if all := holdersOf(t, state, word); len(all) > 0 {
			t.Errorf("%s the title is still in %q", when, all)
		}
		gone, err := r.needsOfTerminal(nil).Memory.Gone()
		if err != nil || len(gone) != 2 {
			t.Errorf("%s the terminal lists %+v, %v", when, gone, err)
		}
		if all := holdersOf(t, state, stays); len(all) < 4 {
			t.Errorf("%s the dropped one is named only in %q", when, all)
		}
	}
	r.close()
	r, _ = beginDuo(t, folder, state)
	look("after the next start")

	all, _, err := r.opened.Copies()
	if err != nil || len(all) != 1 {
		t.Fatal(all, err)
	}
	if _, err := r.opened.RestoreCopy(all[0].ID, r.staysForgotten()...); err != nil {
		t.Fatal(err)
	}
	r.close()
	r, _ = beginDuo(t, folder, state)
	look("after a copy was brought back")
}

// Where nothing was ever forgotten the journal and the copies stay as they are, and nobody
// reads of a memory that went. The first Forget takes the names out.
func TestNothingIsCleanedBeforeTheFirstForget(t *testing.T) {
	const word = "QARAQUM71"
	state, folder := t.TempDir(), t.TempDir()
	r, _ := beginDuo(t, folder, state)
	defer func() { r.close() }()
	r.noteHere("memory", "A memory was kept.", "The memory “"+word+"” was kept.")
	glass := r.needsOfTerminal(nil).Memory
	if err := glass.Add(word, "It is locked.", "fact"); err != nil {
		t.Fatal(err)
	}
	if err := r.needsOfWeb().Copies.Save(); err != nil {
		t.Fatal(err)
	}
	r.close()
	r, _ = beginDuo(t, folder, state)
	cleaningEnds(t, r)
	if text := r.before.textOf(cleanedNotes); text != "" {
		t.Errorf("nothing was forgotten, and it says %q", text)
	}
	if all := holdersOf(t, state, word); len(all) != 4 {
		t.Errorf("not as it was: %q", all)
	}
	glass = r.needsOfTerminal(nil).Memory
	one, err := r.memory.Search(word)
	if err != nil || len(one) != 1 {
		t.Fatal(one, err)
	}
	if err := glass.Forget(one[0].ID, "", one[0].Changed); err != nil {
		t.Fatal(err)
	}
	cleaningEnds(t, r)
	if all := holdersOf(t, state, word); len(all) > 0 {
		t.Errorf("after the Forget it is still in %q", all)
	}
	if text := r.before.textOf(cleanedNotes); text != "Forgotten memories were taken out of 1 saved copy." {
		t.Errorf("then it says %q", text)
	}
}
