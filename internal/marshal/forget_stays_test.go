package marshal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Before a Forget and after it both windows say how many saved copies can still hold the
// words, and that the files of the engines can. No copy is deleted.
func TestForgetSaysWhereTheWordsCanStillBe(t *testing.T) {
	const files = "The files that the engines keep on this computer can hold them too, and are not Marshal's to clean."
	state := t.TempDir()
	r, _ := beginDuo(t, t.TempDir(), state)
	defer r.close()
	p, _ := startPage(t, r)
	glass := r.needsOfTerminal(nil).Memory
	copies := 0
	forgets := func(title string, want string) {
		t.Helper()
		if said := p.get("/api/places/memory?what=stays"); !strings.Contains(said, want) {
			t.Errorf("the page is told %s, not %q", said, want)
		}
		if said := glass.Stays(); said != want {
			t.Errorf("the terminal is told %q, not %q", said, want)
		}
		if err := glass.Add(title, "KESTREL42 unlocks it.", "fact"); err != nil {
			t.Fatal(err)
		}
		one, err := r.memory.Search(title)
		if err != nil || len(one) != 1 {
			t.Fatal(one, err)
		}
		p.do("memory", "delete", map[string]any{"id": one[0].ID, "seen": one[0].Changed})
		p.shows("what the Forget leaves", rawHas("You still see all your conversations. "+want))
		if all, _, err := r.opened.Copies(); err != nil || len(all) != copies {
			t.Errorf("there are %d copies and not %d: %v", len(all), copies, err)
		}
	}
	saves := func() {
		t.Helper()
		if err := r.needsOfWeb().Copies.Save(); err != nil {
			t.Fatal(err)
		}
		copies++
	}

	forgets("Gate", "The files that the engines keep on this computer can still hold these words, and are not Marshal's to clean.")
	saves()
	forgets("Door", "1 saved copy of this project, made before now, can still hold these words. "+files)
	saves()
	forgets("Quay", "2 saved copies of this project, made before now, can still hold these words. "+files)

	// One that cannot be read is not counted, and no number is given then.
	var broken string
	_ = filepath.WalkDir(state, func(at string, _ os.DirEntry, _ error) error {
		if strings.HasSuffix(at, ".marshal-copy") {
			broken = at
		}
		return nil
	})
	if broken == "" {
		t.Fatal("no copy was found on the disk")
	}
	if err := os.WriteFile(broken, []byte("no copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if said := glass.Stays(); said != "Saved copies of this project, made before now, can still hold these words. "+files {
		t.Errorf("with a broken copy: %q", said)
	}
}
