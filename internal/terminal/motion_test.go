package terminal

import (
	"strings"
	"testing"
	"time"
)

// What moves changes its look and never its words or its place, and stands still when
// nothing is to move, when the step has long ended, and when no reply is coming.
func TestMotion(t *testing.T) {
	_, needs := joined()
	frame(needs, 100, 30, func(w *window) {
		looks := func(from int, text string) int {
			seen, words := map[string]bool{}, map[string]bool{}
			for beat := range 34 {
				seen[painted(w, from+beat, text)] = true
				words[strings.NewReplacer("●", ".", "•", ".", "·", ".").Replace(frameWords(w))] = true
			}
			if len(words) != 1 {
				t.Fatalf("the words around %q changed", text)
			}
			return len(seen)
		}
		w.now = func() time.Time { return time.Date(2026, 1, 5, 14, 2, 0, 0, time.Local) }
		w.addYou(w.main, "dig", nil, "14:02")
		w.main.turn = &turn{began: true, cancel: func() {}, since: w.now()}
		w.step(w.main, w.main.turn, "a", PastActivity{Title: "Read a.md", State: ActivityStarted})
		w.step(w.main, w.main.turn, "b", PastActivity{Title: "Read b.md", State: ActivityDone})
		if n := looks(0, "Read a.md"); n != 3 {
			t.Fatalf("a running step has %d looks", n)
		}
		if n := looks(0, "Read b.md"); n != 1 {
			t.Fatalf("a step that came ended has %d looks", n)
		}
		if n := looks(0, "Working"); n < 8 {
			t.Fatalf("the word has %d looks", n)
		}
		painted(w, 99, "Read a.md")
		w.step(w.main, w.main.turn, "a", PastActivity{Title: "Read a.md", State: ActivityDone})
		if first, soon, later := painted(w, 100, "Read a.md"), painted(w, 102, "Read a.md"), painted(w, 103, "Read a.md"); first != soon || soon == later {
			t.Fatalf("the end of a step:\n%q\n%q\n%q", first, soon, later)
		}
		w.step(w.main, w.main.turn, "c", PastActivity{Title: "Read c.md", State: ActivityStarted})
		w.style.Still = true
		if looks(200, "Read c.md") != 1 || looks(200, "Working") != 1 {
			t.Fatal("it moves although nothing is to move")
		}
		w.style.Still = false
		w.addYou(w.main, "go on", nil, "14:03")
		if looks(200, "Read c.md") != 1 {
			t.Fatal("a step of an earlier reply moves")
		}
		w.main.turn = nil
		w.setup, w.listing = "Looking for the engines", 1
		if looks(200, "Read c.md") != 1 {
			t.Fatal("a step moves without a reply")
		}
	})
}
