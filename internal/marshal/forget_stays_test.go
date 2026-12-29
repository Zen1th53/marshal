package marshal

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/project"
)

// copiesWith counts the saved copies that have a word in one of their files. A copy is a ZIP.
func copiesWith(t *testing.T, state, word string) (with int, files []string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(state, "copies", "*.marshal-copy"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		z, err := zip.OpenReader(file)
		if err != nil {
			continue // it is broken on purpose
		}
		has := false
		for _, one := range z.File {
			in, err := one.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(in)
			in.Close()
			if err != nil {
				t.Fatal(err)
			}
			has = has || bytes.Contains(data, []byte(word))
		}
		z.Close()
		if has {
			with++
		}
	}
	return with, files
}

// A Forget takes the words out of the saved copies too, and both windows say so before it and
// after it. A copy that cannot be cleaned is named. No copy is deleted.
func TestForgetCleansTheSavedCopies(t *testing.T) {
	const files = "The files that the engines keep on this computer can still hold these words, and are not Marshal's to clean."
	state, folder := t.TempDir(), t.TempDir()
	r, _ := beginDuo(t, folder, state)
	defer func() { r.close() }()
	p, _ := startPage(t, r)
	forgets := func(title, before string, after ...string) {
		t.Helper()
		if said := p.get("/api/places/memory?what=stays"); !strings.Contains(said, before) {
			t.Errorf("the page is told %s, not %q", said, before)
		}
		if said := r.needsOfTerminal(nil).Memory.Stays(); said != before {
			t.Errorf("the terminal is told %q, not %q", said, before)
		}
		one, err := r.memory.Search(title)
		if err != nil || len(one) != 1 {
			t.Fatal(one, err)
		}
		p.do("memory", "delete", map[string]any{"id": one[0].ID, "seen": one[0].Changed})
		p.shows("what the Forget leaves", rawHas("You still see all your conversations. "+before))
		if len(after) > 0 {
			p.shows("what became of the copies", rawHas(after...))
		}
	}
	adds := func(title, body string) {
		t.Helper()
		if err := r.needsOfTerminal(nil).Memory.Add(title, body, "fact"); err != nil {
			t.Fatal(err)
		}
	}
	saves := func() {
		t.Helper()
		if err := r.needsOfWeb().Copies.Save(); err != nil {
			t.Fatal(err)
		}
	}
	const too = "Marshal takes this memory out of the 2 saved copies of this project too, and tells you which it cannot clean. " + files

	adds("Gate", "KESTREL41 unlocks it.")
	forgets("Gate", files) // there is no copy

	// The first copy has the memory and, waiting, what later took its place.
	adds("Door", "KESTREL42 unlocks it.")
	door, err := r.memory.Search("Door")
	if err != nil || len(door) != 1 {
		t.Fatal(door, err)
	}
	// As the memory saves what an engine proposes in the place of a kept one.
	at := time.Now().UTC()
	waits, err := json.Marshal(map[string]any{"id": "proposal", "title": "Door", "body": "OSPREY43 unlocks it.", "kind": "fact", "by": "agent", "conversation": "",
		"kept": false, "made": at, "changed": at, "replaces": door[0].ID, "targetChanged": door[0].Changed})
	if err == nil {
		err = r.opened.Put(project.Record{Kind: "memory", Key: "proposal", Bytes: waits, Time: at})
	}
	if err != nil {
		t.Fatal(err)
	}
	saves()
	if err := r.memory.ChooseSeen("proposal", "keep", at); err != nil {
		t.Fatal(err)
	}
	saves()
	_, both := copiesWith(t, state, "")
	old, err := os.ReadFile(both[0])
	if err != nil {
		t.Fatal(err)
	}
	forgets("Door", too, "Forgotten memories were taken out of 2 saved copies.")
	clean := func(when string, copies int) {
		t.Helper()
		for _, word := range []string{"KESTREL42", "OSPREY43"} {
			if with, all := copiesWith(t, state, word); with != 0 || len(all) != copies {
				t.Errorf("%s: %d of %d copies have %s", when, with, len(all), word)
			}
		}
	}
	clean("after the Forget", 2)

	// One from before the Forget is brought here again.
	if err := r.needsOfWeb().Copies.Take(bytes.NewReader(old)); err != nil {
		t.Fatal(err)
	}
	p.shows("the copy that was added", rawHas("Forgotten memories were taken out of 1 saved copy."))
	clean("after adding one", 3)

	// The last end came before the copies were cleaned, and one was broken since.
	r.close()
	if err := os.WriteFile(both[0], old, 0o600); err != nil {
		t.Fatal(err)
	}
	r, _ = beginDuo(t, folder, state)
	p, _ = startPage(t, r)
	p.shows("what the start did", rawHas("Forgotten memories were taken out of 1 saved copy."))
	clean("after the next start", 3)

	adds("Quay", "HERON44 unlocks it.")
	saves()
	if err := os.WriteFile(both[0], []byte("no copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	forgets("Quay", "Marshal takes this memory out of the saved copies of this project too, and tells you which it cannot clean. "+files,
		"Marshal could not look into what stands below.", "It can still hold forgotten words. This copy is damaged.")
	if with, all := copiesWith(t, state, "HERON44"); with != 0 || len(all) != 4 {
		t.Errorf("%d of %d copies have it", with, len(all))
	}
}

// Two that are forgotten one right after the other are told of together, also when the user has
// put away the first word of it.
func TestTwoForgetsBesideASaveThatRuns(t *testing.T) {
	says := func(text string) func(frame) bool {
		return func(f frame) bool {
			for _, n := range f.Told {
				if n.Text == text {
					return true
				}
			}
			return false
		}
	}
	taking := says("Marshal is taking the forgotten memory out of the saved copies of this project.")
	state := t.TempDir()
	r, _ := beginDuo(t, t.TempDir(), state)
	defer r.close()
	p, _ := startPage(t, r)
	glass := r.needsOfTerminal(nil).Memory
	forgets := func(title string) {
		t.Helper()
		one, err := r.memory.Search(title)
		if err != nil || len(one) != 1 {
			t.Fatal(one, err)
		}
		if err := glass.Forget(one[0].ID, "", one[0].Changed); err != nil {
			t.Fatal(err)
		}
	}
	for _, title := range []string{"Door", "Quay", "Pier"} {
		if err := glass.Add(title, title+"KESTREL unlocks it.", "fact"); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.needsOfWeb().Copies.Save(); err != nil {
		t.Fatal(err)
	}
	if said := glass.Stays(); !strings.HasPrefix(said, "Marshal takes this memory out of the saved copy of this project too, and tells you if it cannot. ") {
		t.Error(said)
	}
	release, err := lockFile(filepath.Join(state, "copies", ".lock")) // as another Marshal that saves a copy
	if err != nil {
		t.Fatal(err)
	}
	forgets("Door")
	forgets("Quay")
	p.until("that it is done", taking)
	r.putAway(cleanedNotes, true)
	p.until("that it was put away", func(f frame) bool { return !taking(f) })
	release()
	p.until("how it ended", says("Forgotten memories were taken out of 1 saved copy."))
	cleaningEnds(t, r)
	if text := r.before.textOf(cleanedNotes); !strings.HasPrefix(text, "Forgotten memories") {
		t.Errorf("then it says %q", text)
	}
	if with, all := copiesWith(t, state, "DoorKESTREL"); with != 0 || len(all) != 1 {
		t.Errorf("%d of %d copies have it", with, len(all))
	}
	if with, _ := copiesWith(t, state, "PierKESTREL"); with != 1 {
		t.Error("the kept memory is gone from the copy")
	}

	// One from after the copy is in none of them.
	if err := glass.Add("Mole", "It is new.", "fact"); err != nil {
		t.Fatal(err)
	}
	forgets("Mole")
	p.until("that no copy has it", says("No saved copy of this project holds the forgotten memory."))
}

// The copies of another project are not promised to be cleaned, and are not.
func TestForgetPromisesNothingOfOtherProjects(t *testing.T) {
	state := t.TempDir()
	other, _ := beginDuo(t, t.TempDir(), state)
	if err := other.needsOfTerminal(nil).Memory.Add("Door", "KESTREL42 unlocks it.", "fact"); err != nil {
		t.Fatal(err)
	}
	if err := other.needsOfWeb().Copies.Save(); err != nil {
		t.Fatal(err)
	}
	other.close()
	r, _ := beginDuo(t, t.TempDir(), state)
	defer r.close()
	glass := r.needsOfTerminal(nil).Memory
	if err := glass.Add("Door", "KESTREL42 unlocks it.", "fact"); err != nil {
		t.Fatal(err)
	}
	if said := glass.Stays(); strings.Contains(said, "copy") || strings.Contains(said, "copies") {
		t.Error(said)
	}
	one, err := r.memory.Search("Door")
	if err != nil || len(one) != 1 {
		t.Fatal(one, err)
	}
	if err := glass.Forget(one[0].ID, "", one[0].Changed); err != nil {
		t.Fatal(err)
	}
	cleaningEnds(t, r)
	if with, all := copiesWith(t, state, "KESTREL42"); with != 1 || len(all) != 1 {
		t.Errorf("%d of %d copies have it", with, len(all))
	}
	if text := r.before.textOf(cleanedNotes); text != "" {
		t.Errorf("it says %q", text)
	}
}

func cleaningEnds(t *testing.T, r *root) {
	t.Helper()
	for end := time.Now().Add(patience); ; time.Sleep(5 * time.Millisecond) {
		r.cleaning.mu.Lock()
		runs := r.cleaning.runs
		r.cleaning.mu.Unlock()
		if !runs {
			return
		}
		if time.Now().After(end) {
			t.Fatal("the copies are still being cleaned")
		}
	}
}
