package marshal

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal"
)

// What the user has put away in the terminal is said there again when it is new, also when the
// window was busy meanwhile: it is told that the old one is gone, and only then the new one.
func TestTheTerminalHearsOfEachCleaning(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	glass := r.needsOfTerminal(nil)
	said := glass.Says(t.Context())
	hears := func(text string) (all []terminal.Said) {
		t.Helper()
		for end := time.After(patience); ; {
			select {
			case s := <-said:
				if all = append(all, s); s.Text == text {
					return all
				}
			case <-end:
				t.Fatalf("never came: %q, only %+v", text, all)
			}
		}
	}
	const cleaned = "Forgotten memories were taken out of 1 saved copy."
	r.sayOfCopies(cleaned, nil)
	hears(cleaned)
	glass.PutAway(t.Context(), cleanedNotes)

	r.before.say(notice{text: "Something else."}) // the window has not taken it yet
	time.Sleep(50 * time.Millisecond)
	r.sayOfCopies("Marshal is taking it out.", nil)
	r.sayOfCopies(cleaned, nil)
	gone := false
	for _, s := range hears(cleaned) {
		gone = gone || s.ID == cleanedNotes && s.Gone
	}
	if !gone {
		t.Error("the terminal is not told that the one it has put away is gone, so it does not show the new one")
	}
}
