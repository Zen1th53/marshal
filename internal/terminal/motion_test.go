package terminal

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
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

// The last line tells how long a question waits, counted from when it was asked.
func TestHowLongAQuestionWaits(t *testing.T) {
	now := time.Date(2026, 1, 5, 14, 2, 0, 0, time.Local)
	for ago, want := range map[time.Duration]string{0: "answer", 59 * time.Second: "answer", 3*time.Minute + 5*time.Second: "answer, 3 min",
		65 * time.Minute: "answer, 1 h 5 min", -time.Hour: "answer", -1: "answer"} {
		_, needs := joined()
		text := frame(needs, 100, 30, func(w *window) {
			w.now = func() time.Time { return now }
			w.main.turn = &turn{began: true, cancel: func() {}}
			at := now.Add(-ago)
			if ago == -1 {
				at = time.Time{} // nobody knows it
			}
			w.question(w.main, w.main.turn, Event{QuestionID: "q", Text: "Here?", At: at, Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}})
		})
		rows := strings.Split(text, "\n")
		if last := rows[len(rows)-1]; !strings.HasSuffix(last, "Waiting for your "+want) {
			t.Fatalf("%v: %q", ago, last)
		}
	}
}

// Work that was begun elsewhere tells who does it, and tests have no engine.
func TestWhoDoesWorkOfTheChat(t *testing.T) {
	_, needs := permitted()
	jobs := make(chan []WorkJob, 1)
	plan := WorkJob{ID: "p1", What: "plan", Title: "A pond", With: Choice{EngineID: "two", ModelID: "swift"}, Mode: Permission{ID: "read"}}
	jobs <- []WorkJob{plan}
	needs.Work = Work{
		Functions: func(context.Context) []Function { return nil },
		Jobs:      func() []WorkJob { all := <-jobs; jobs <- all; return all },
		Watch: func(ctx context.Context, _ string) (<-chan Event, bool) {
			events := make(chan Event)
			context.AfterFunc(ctx, func() { close(events) })
			return events, true
		},
	}
	s := sit(t, needs)
	s.tap("[ 1 at work ]")
	s.lastHas("Engine Two Swift · Read Only")
	<-jobs
	jobs <- []WorkJob{plan, {ID: "t1", What: "check"}}
	s.menu("Functions")
	s.tap("  Tests")
	s.until("name no engine", func() bool { return !strings.Contains(s.last(), "Engine") })
}

// A worker that is found before the engines are listed has its names, and the mode it
// works in, as soon as they are; also one that waited for a limit.
func TestWorkerBeforeTheEngines(t *testing.T) {
	_, needs := permitted()
	engines, listed := needs.Engines, make(chan struct{})
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) { <-listed; return engines(ctx) }
	needs.Work = Work{
		Functions: func(context.Context) []Function { return nil },
		Jobs:      func() []WorkJob { return []WorkJob{{ID: "r7", What: "build", Run: "r7", Title: "Dig a pond"}} },
		Runs: func() ([]Run, error) {
			return []Run{{ID: "r7", Engine: "two", Model: "swift", State: RunRunning, Mode: Permission{ID: "read"}}}, nil
		},
		Watch: func(ctx context.Context, _ string) (<-chan Event, bool) {
			events := make(chan Event)
			context.AfterFunc(ctx, func() { close(events) })
			return events, true
		},
	}
	s := sit(t, needs)
	s.tap("[ 1 at work ]")
	s.lastHas("two Swift")
	close(listed)
	s.lastHas("Engine Two Swift · Read Only")

	frame(needs, 100, 30, func(w *window) {
		j := &job{ran: Run{ID: "r1", Engine: "two", Model: "swift"}}
		w.at = &talk{job: j}
		before, _, _ := w.atWork()
		w.engines, _, _ = engines(context.Background())
		if after, _, _ := w.atWork(); before != "two Swift" || after != "Engine Two Swift" {
			t.Errorf("%q, then %q", before, after)
		}
	})
}

// painted is the row with a text, with its looks, at a beat.
func painted(w *window, beat int, text string) string {
	w.beat = beat
	w.paint()
	return w.frame.Painted[slices.IndexFunc(strings.Split(words8(w), "\n"), func(row string) bool { return strings.Contains(row, text) })]
}

// words8 is the frame without its looks.
func words8(w *window) string {
	var rows []string
	for _, row := range w.frame.Painted {
		rows = append(rows, screen.Words(row, 100))
	}
	return strings.Join(rows, "\n")
}

// What moves changes its look and never its words or its place, and stands still when
// nothing is to move, when the step has long ended, and when no reply is coming.
func TestMotion(t *testing.T) {
	_, needs := joined()
	frame(needs, 100, 30, func(w *window) {
		looks := func(from int, text string) int {
			seen, words := map[string]bool{}, map[string]bool{}
			for beat := range 34 {
				seen[painted(w, from+beat, text)] = true
				words[strings.NewReplacer("●", ".", "•", ".", "·", ".").Replace(words8(w))] = true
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

// No size breaks the new rows, also with few signs and wide letters.
func TestSizesOfRound8(t *testing.T) {
	_, needs := joined()
	needs.Copies.Restore = func(string) error { return nil }
	long := strings.Repeat("宽 words é ", 30)
	for _, cols := range []int{1, 9, 23, 30, 51, 77, 100, 121} {
		for _, rows := range []int{1, 9, 30, 70} {
			for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}} {
				frame(needs, cols, rows, func(w *window) {
					w.able = able
					w.main.turn = &turn{began: true, cancel: func() {}, hint: long}
					w.step(w.main, w.main.turn, "a", PastActivity{Title: long, State: ActivityStarted, Output: long})
					for beat := range 20 {
						w.beat = beat
						w.paint()
					}
					w.draft.Set(long)
					w.openCopy(SavedCopy{ID: "k", Name: long})
					w.paint()
					for _, r := range w.page.sheet.rows(max(cols-8, 2)) {
						if r.Label == "Bring it back" {
							r.do()
						}
					}
					w.paint()
				})
			}
		}
	}
}
