package marshal

import (
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
)

// Every Forget tells in the terminal window what became of the saved copies, also with the same
// words as last time, which the user has put away. A copy that cannot be looked into is named
// each time.
func TestEveryForgetTellsOfTheCopies(t *testing.T) {
	state := t.TempDir()
	g, r, over := inTerminal(t, t.TempDir(), state)
	n := r.needsOfTerminal(nil).Memory
	forget := func(title string) {
		t.Helper()
		if err := n.Add(title, title+" has a text.", "fact"); err != nil {
			t.Fatal(err)
		}
		if err := r.needsOfWeb().Copies.Save(); err != nil {
			t.Fatal(err)
		}
		one, err := r.memory.Search(title)
		if err != nil || len(one) != 1 {
			t.Fatal(one, err)
		}
		if err := n.Forget(one[0].ID, "", one[0].Changed); err != nil {
			t.Fatal(err)
		}
		cleaningEnds(t, r)
		g.sees("Marshal will not send this fact again")
	}
	const done, damaged = "Forgotten memories were taken out of 1 saved copy.", "It can still hold forgotten words."
	for _, title := range []string{"Gate", "Door"} {
		forget(title)
		g.pressesTo("[ All right ]", done)
		g.pressesAway("[ All right ]")
	}
	_, all := copiesWith(t, state, "")
	if err := os.WriteFile(all[0], []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Quay", "Pier"} {
		forget(title)
		g.pressesTo("[ All right ]", damaged)
		g.pressesAway("[ All right ]")
	}
	g.click("[ Quit ]")
	if err := next(t, over); err != nil {
		t.Fatal(err)
	}
}

// When the user has put away that a cleaning has begun, what could not be cleaned is still told.
// The terminal hears first that the sentence it keeps away is over.
func TestResultComesAfterItsBeginningWasPutAway(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer func() { r.close() }()
	n := r.needsOfTerminal(nil)
	says := n.Says(t.Context())
	about := func() terminal.Said {
		t.Helper()
		for {
			if s := next(t, says); s.ID == cleanedNotes {
				return s
			}
		}
	}
	r.sayOfCopies("Marshal is at it.", nil)
	for s := about(); s.Gone; s = about() {
	}
	n.PutAway(t.Context(), cleanedNotes)
	r.sayOfCopies("One could not be cleaned.", []string{"The copy of today"})
	if s := about(); !s.Gone {
		t.Errorf("%q comes, and nothing said that what was put away is over", s.Text)
	} else if s = about(); !strings.HasPrefix(s.Text, "One could not") || s.More == "" {
		t.Errorf("then comes %+v", s)
	}
}
