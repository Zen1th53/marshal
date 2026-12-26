package terminal

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A copy is brought back after one question, and nothing says that it is back already.
func TestBringACopyBack(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	busy := make(chan error, 1)
	busy <- errors.New("something still runs in this Marshal")
	needs.Copies = Copies{
		List: func() ([]SavedCopy, int, error) { return []SavedCopy{{ID: "k1", Name: "garden", Same: true}}, 0, nil },
		Restore: func(id string) error {
			did <- "restore " + id
			select {
			case err := <-busy:
				return err
			default:
				return nil
			}
		},
	}
	s := sit(t, needs)
	s.press("half a thought")
	s.menu("Help and updates")
	s.tap("  Saved copies of what Marshal keeps", "  garden", "[ Bring it back ]")
	s.sees("is saved as a copy first")
	s.sees("What you have written and not sent would be lost.")
	s.show("BRING BACK")
	s.tap("[ Leave it ]", "[ Bring it back ]", "[ Yes, bring it back ]")
	s.did(did, "restore k1")
	s.sees("Something still runs in this Marshal.")
	s.tap("[ Yes, bring it back ]")
	s.did(did, "restore k1")
	s.sees("Marshal starts anew now")
	s.loses("[ Yes, bring it back ]")
	s.loses("[ Bring it back ]")
}

// Without the need there is no such button.
func TestNoWayBackWithoutTheNeed(t *testing.T) {
	_, needs := joined()
	needs.Copies.Check = func(string) error { return nil }
	text := frame(needs, 100, 30, func(w *window) { w.openCopy(SavedCopy{ID: "k1", Name: "garden"}) })
	if !strings.Contains(text, "[ Is it whole? ]") || strings.Contains(text, "Bring it back") {
		t.Fatal(text)
	}
}

type shut struct {
	io.Reader
	closed chan string
}

func (s shut) Close() error { s.closed <- "closed"; return nil }

func TestCopiesAndTalks(t *testing.T) {
	w, needs := joined()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, "garden.marshal-copy"), []byte("older"), 0o600); err != nil {
		t.Fatal(err)
	}
	did := make(chan string, 8)
	needs.Copies = Copies{
		List: func() ([]SavedCopy, int, error) {
			return []SavedCopy{{ID: "k1", Name: "garden", Same: true, Size: 2e6}}, 1, nil
		},
		Save:   func() error { did <- "save"; return nil },
		Check:  func(id string) error { did <- "check " + id; return errors.New("this copy is damaged") },
		Remove: func(id string) error { did <- "remove " + id; return nil },
		Open: func(id string) (string, io.ReadCloser, error) {
			return "garden.marshal-copy", shut{strings.NewReader("whole"), did}, nil
		},
		Take: func(from io.Reader) error { all, _ := io.ReadAll(from); did <- "take " + string(all); return nil },
	}
	needs.Elsewhere = func(context.Context) ([]Talk, []string, error) {
		return []Talk{{ID: "far", Title: "Which seeds", Engine: "Engine Two"}, {Title: "Too old"}}, []string{"One folder could not be read."}, nil
	}
	s := sit(t, needs)
	s.menu("Help and updates")
	s.tap("  Saved copies of what Marshal keeps")
	s.sees("1 copy cannot be read.")
	s.tap("[ Save a copy now ]")
	s.did(did, "save")
	s.sees("The copy is saved.")
	s.show("COPIES")
	s.tap("  garden", "[ Is it whole? ]")
	s.did(did, "check k1")
	s.sees("This copy is damaged.")
	s.tap("[ Save it as a file, for another disk or computer ]", "[ Save the copy in this folder ]")
	s.did(did, "closed")
	s.sees("2.marshal-copy") // the other file stays
	if got, _ := os.ReadFile(filepath.Join(home, "garden.marshal-copy")); string(got) != "older" {
		t.Fatalf("overwritten with %q", got)
	}
	s.tap("[ Back ]", "[ Remove it ]", "[ Yes, remove it ]")
	s.did(did, "remove k1")
	s.tap("[ Add a copy from a file ]", "  garden 2.marshal-copy")
	s.did(did, "take whole")
	s.sees("The copy is in the list.")
	s.tap("[ Close ]")
	s.menu("Conversations")
	s.tap("[ Conversations held outside Marshal ]")
	s.sees("One folder could not be read.")
	s.sees("It cannot be shown here.")
	s.show("ELSEWHERE")
	s.tap("  Which seeds")
	s.did(w.opened, "far")
	s.sees("The one in the title.")
}
