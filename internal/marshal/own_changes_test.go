package marshal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// The user's own changes that are in the way of a merge, seen from the windows. Only the
// engines are played.

// inTheWay is a project with finished work that changes a file which the user has changed too.
type inTheWay struct {
	t      *testing.T
	o      oldProject // only for its folder and its Git
	r      *root
	p      *page
	run    string
	window terminal.Needs
}

const (
	sevenLines = "1\n2\n3\n4\n5\n6\n7\n"
	workOfIt   = "1\n2\n3\n4\n5\n6\nworker\n"
)

func beginInTheWay(t *testing.T, mine string) inTheWay {
	t.Helper()
	w := inTheWay{t: t, o: oldProject{t: t, git: gitHere(t), folder: t.TempDir()}}
	w.r, _ = begin(t, w.o.folder, t.TempDir())
	repository(t, w.o.git, w.o.folder)
	for _, step := range []struct{ branch, text string }{{"", sevenLines}, {"worked", workOfIt}} {
		if step.branch != "" {
			w.o.run("checkout", "-q", "-b", step.branch)
		}
		w.o.write(filepath.Join(w.o.folder, "list.txt"), step.text)
		w.o.run("add", "list.txt")
		w.o.run("commit", "-q", "-m", "List")
	}
	w.o.run("checkout", "-q", "main")
	w.o.write(filepath.Join(w.o.folder, "list.txt"), mine)
	w.o.write(filepath.Join(w.o.folder, "other.txt"), "also mine\n") // in nobody's way
	w.window = w.r.needsOfTerminal(nil)
	w.p, _ = startPage(t, w.r)
	w.p.do("work", "bring", map[string]any{"id": "worked"})
	runs, err := w.r.work.Runs()
	if err != nil || len(runs) != 1 {
		t.Fatalf("not one run: %+v %v", runs, err)
	}
	w.run = runs[0].ID
	soonTrue(t, "the run on the page", func() bool { return w.stands().ID != "" })
	return w
}

// press is a press under Tasks that may be refused.
func (w inTheWay) press(action string, aside bool) (status, text string) {
	w.t.Helper()
	on := w.stands() // the version and the names go with the click as they stand on the page
	return w.pressAt(on.Decision, on.MyFiles, action, aside)
}

// pressAt is press on a page that showed this version and these files.
func (w inTheWay) pressAt(version string, files []string, action string, aside bool) (status, text string) {
	w.t.Helper()
	what := map[string]any{"section": "work", "action": action, "id": w.run, "decision": version, "on": aside}
	if action == "settle" {
		what["files"] = files
	}
	got := w.p.ask("/api/do", what)
	status, _ = got["status"].(string)
	text, _ = got["text"].(string)
	return status, text
}

// offers waits until the page has the two buttons for the run, or has them no more.
func (w inTheWay) offers(want bool) {
	w.t.Helper()
	soonTrue(w.t, map[bool]string{true: "the two buttons", false: "the end of the two buttons"}[want], func() bool {
		on := w.stands()
		return on.ID != "" && on.InWay == want
	})
}

// onBoard is the run as it stands on the page.
type onBoard struct {
	ID, Decision string
	InWay        bool     // with the two buttons
	MyFiles      []string // the user's own files that are named beside them
}

func (w inTheWay) stands() (on onBoard) {
	w.t.Helper()
	var d struct {
		Places struct {
			Work struct {
				Can  struct{ Settle bool }
				Runs []onBoard
			}
		}
	}
	if err := json.Unmarshal([]byte(w.p.get("/api/board")), &d); err != nil {
		w.t.Fatal(err)
	}
	for _, k := range d.Places.Work.Runs {
		if k.ID == w.run {
			on = k
			on.InWay = k.InWay && d.Places.Work.Can.Settle
		}
	}
	return on
}

func (w inTheWay) file(name string) string {
	data, _ := os.ReadFile(filepath.Join(w.o.folder, name))
	return string(data)
}

// noted counts the lines of the journal that a window shows with this text.
func (w inTheWay) noted(part string) (n int) {
	w.t.Helper()
	lines, err := w.r.opened.LastLines(50)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, l := range lines {
		if strings.Contains(lineShown(l), part) {
			n++
		}
		if strings.Contains(l.Text, "list.txt") {
			w.t.Errorf("a report would name the file: %q", l.Text)
		}
	}
	return n
}

// toItsCard ends the answer to a press on Accept: the card names the files, beside the two buttons.
const toItsCard = "Choose on its card what becomes of your own changes."

func (w inTheWay) refusedFirst() {
	w.t.Helper()
	w.offers(true) // before anybody pressed Accept
	if files := w.stands().MyFiles; !slices.Contains(files, "list.txt") {
		w.t.Fatalf("the card names %q", files)
	}
	if status, text := w.press("accept", false); status != "refused" || !strings.Contains(text, toItsCard) {
		w.t.Fatalf("not refused: %q %q", status, text)
	}
	w.offers(true)
	runs, err := w.window.Work.Runs()
	if err != nil || !slices.Equal(runs[0].InTheWay, []string{"list.txt"}) {
		w.t.Fatalf("the terminal does not name the file: %+v %v", runs, err)
	}
}

// Own changes in the way of a merge are committed by one press on the page, and the work is
// merged. Everything else of the user stays as it is.
func TestOwnChangesAreCommittedOnThePage(t *testing.T) {
	w := beginInTheWay(t, "mine\n2\n3\n4\n5\n6\n7\n")
	defer w.r.close()
	w.refusedFirst()
	if status, text := w.press("settle", false); status != "done" || !strings.Contains(text, "list.txt are in a commit on your branch main now") {
		t.Fatalf("not settled: %q %q", status, text)
	}
	if got := w.file("list.txt"); got != "mine\n2\n3\n4\n5\n6\nworker\n" || w.file("other.txt") != "also mine\n" {
		t.Errorf("the folder has %q", got)
	}
	w.offers(false)
	if runs, _ := w.r.work.Runs(); runs[0].State != work.RunAccepted {
		t.Errorf("not accepted: %+v", runs[0])
	}
	if a, b := w.noted("was accepted into main"), w.noted("are in a commit on your branch"); a != 1 || b != 1 {
		t.Errorf("noted %d merges and %d commits", a, b)
	}
}

// When both changed the same places the changes are committed, the page says so and why
// nothing was merged, each once, and does not offer to commit them again.
func TestOwnChangesMeetAConflict(t *testing.T) {
	w := beginInTheWay(t, "1\n2\n3\n4\n5\n6\nmine\n")
	defer w.r.close()
	w.refusedFirst()
	status, text := w.press("settle", false)
	if status != "refused" || strings.Count(text, "are in a commit on your branch main now") != 1 || strings.Count(text, "Nothing was merged") != 1 || !strings.Contains(text, "both changed the same places") {
		t.Fatalf("it says %q %q", status, text)
	}
	if n := w.noted("are in a commit on your branch"); n != 1 {
		t.Errorf("the commit is noted %d times", n)
	}
	w.offers(false)
	if !w.r.conflicts(w.run) {
		t.Error("it is not shown as a conflict")
	}
	if got := w.file("list.txt"); got != "1\n2\n3\n4\n5\n6\nmine\n" {
		t.Errorf("the folder has %q", got)
	}
}

// A file that was staged and then changed again is not touched, and the reason is said once:
// when the press comes before anybody has looked again, and after it. The page has no button
// for it any more then, and says what to do.
func TestOwnChangesInTwoVersionsStay(t *testing.T) {
	for name, looked := range map[string]bool{"before a look": false, "after a look": true} {
		t.Run(name, func(t *testing.T) {
			w := beginInTheWay(t, "mine\n2\n3\n4\n5\n6\n7\n")
			defer w.r.close()
			w.refusedFirst()
			w.o.run("add", "list.txt")
			const later = "mine, later\n2\n3\n4\n5\n6\n7\n"
			w.o.write(filepath.Join(w.o.folder, "list.txt"), later)
			if looked {
				if runs, err := w.window.Work.Runs(); err != nil || len(runs[0].InTheWay) != 0 {
					t.Fatalf("it is offered: %+v %v", runs, err)
				}
			}
			// As the page does it for its button. The page itself can look at any moment.
			needs, version := w.r.needsOfWeb().Work, w.stands().Decision
			_, err := needs.Settle(t.Context(), w.run, version, []string{"list.txt"}, false)
			if err == nil {
				_, err = needs.Accept(t.Context(), w.run, "", version)
			}
			if err == nil || strings.Count(err.Error(), "Nothing was merged") != 1 || !strings.Contains(err.Error(), "list.txt") {
				t.Fatalf("it says %v", err)
			}
			if n := w.noted("failed: Nothing was merged"); n != 2 { // Accept and this press
				t.Errorf("noted %d failures", n)
			}
			if got := w.file("list.txt"); got != later {
				t.Errorf("the folder has %q", got)
			}
			w.p.do("work", "reload", map[string]any{})
			w.offers(false)
			soonTrue(t, "what to do", func() bool {
				return strings.Contains(w.p.get("/api/board"), "save them or put them aside before accepting this work.")
			})
		})
	}
}

// Changes that are put aside in the terminal stand on the page among the branches that can be
// taken in, and the same on the page.
func TestOwnChangesArePutAside(t *testing.T) {
	for _, where := range []string{"terminal", "page"} {
		t.Run(where, func(t *testing.T) {
			w := beginInTheWay(t, "1\n2\n3\n4\n5\n6\nmine\n")
			defer w.r.close()
			w.refusedFirst()
			said := ""
			if where == "terminal" {
				d, text, err := w.window.Work.AcceptPast(t.Context(), w.run, versionIn(t, w.window.Work, w.run), "", []string{"list.txt"}, true)
				if err != nil || d.Into != "main" {
					t.Fatalf("not merged: %+v %v", d, err)
				}
				said = text
			} else {
				status, text := w.press("settle", true)
				if status != "done" {
					t.Fatalf("not merged: %q", text)
				}
				said = text
			}
			if !strings.Contains(said, "are on the branch put-aside-") || w.file("list.txt") != workOfIt || w.file("other.txt") != "also mine\n" {
				t.Errorf("it says %q, and the folder has %q", said, w.file("list.txt"))
			}
			if list := w.p.get("/api/places/work?what=branches"); !strings.Contains(list, "put-aside-") {
				t.Errorf("not among the branches: %s", list)
			}
			if n := w.noted("was accepted into main"); n != 1 {
				t.Errorf("noted %d merges", n)
			}
		})
	}
}

// A file of the user that got in the way after the page was drawn is neither committed nor put
// aside by a click under the older list.
func TestOnlyFilesThatThePageShowedAreSettled(t *testing.T) {
	w := beginInTheWay(t, "mine\n2\n3\n4\n5\n6\n7\n")
	defer w.r.close()
	w.offers(true)
	needs, version := w.r.workOfWeb(), w.stands().Decision
	for _, aside := range []bool{false, true} {
		if said, err := needs.Settle(t.Context(), w.run, version, []string{"other.txt"}, aside); said != "" || err != nil {
			t.Fatalf("it says %q %v", said, err)
		}
		if w.file("list.txt") != "mine\n2\n3\n4\n5\n6\n7\n" || w.file("other.txt") != "also mine\n" {
			t.Fatalf("the folder has %q and %q", w.file("list.txt"), w.file("other.txt"))
		}
		w.o.run("diff", "--cached", "--quiet")         // nothing is staged
		w.o.run("diff", "--quiet", "main", "worked~1") // nothing is committed
	}
	// The same in the terminal, where the refusal names them all.
	for _, aside := range []bool{false, true} {
		if d, said, err := w.window.Work.AcceptPast(t.Context(), w.run, version, "", []string{"other.txt"}, aside); d.Into != "" || said != "" || err == nil || !strings.Contains(err.Error(), "list.txt") {
			t.Fatalf("the terminal: %+v %q %v", d, said, err)
		}
		if w.file("list.txt") != "mine\n2\n3\n4\n5\n6\n7\n" {
			t.Fatalf("the folder has %q", w.file("list.txt"))
		}
	}
	if said, err := needs.Settle(t.Context(), w.run, version, []string{"list.txt"}, false); said == "" || err != nil {
		t.Fatalf("not settled with the list of now: %q %v", said, err)
	}
}

// The page has the two buttons for the user's own files in the way without a click on Accept
// in any window, and the first click on one of them does it.
func TestOwnFilesInTheWayAreKnownOnThePage(t *testing.T) {
	w := beginInTheWay(t, "mine\n2\n3\n4\n5\n6\n7\n")
	defer w.r.close()
	w.offers(true)
	if status, text := w.press("settle", false); status != "done" {
		t.Fatalf("not settled: %q %q", status, text)
	}
	w.offers(false)
}

// Every click counts for the version that stood on its page. A refused merge changes nothing of
// the work, so a page that has not read it again since can still press the next button, on a
// busy computer too. A real change makes the click too old, in both windows.
func TestLateListingKeepsTheNextClick(t *testing.T) {
	t.Run("settled", func(t *testing.T) {
		w := beginInTheWay(t, "mine\n2\n3\n4\n5\n6\n7\n")
		defer w.r.close()
		w.offers(true)
		old := w.stands()
		if status, text := w.pressAt(old.Decision, nil, "accept", false); status != "refused" || !strings.Contains(text, toItsCard) {
			t.Fatalf("not refused: %q %q", status, text)
		}
		if _, _, err := w.window.Work.AcceptPast(t.Context(), w.run, "", "", old.MyFiles, false); err == nil {
			t.Fatal("a click without a version")
		}
		if status, text := w.pressAt(old.Decision, old.MyFiles, "settle", false); status != "done" {
			t.Fatalf("a late page is refused: %q", text)
		}
	})
	t.Run("in the other window", func(t *testing.T) {
		w := beginInTheWay(t, "mine\n2\n3\n4\n5\n6\n7\n")
		defer w.r.close()
		w.offers(true)
		old := versionIn(t, w.window.Work, w.run)
		w.press("accept", false)
		if d, _, err := w.window.Work.AcceptPast(t.Context(), w.run, old, "", []string{"list.txt"}, true); err != nil || d.Into != "main" {
			t.Fatalf("a late terminal is refused: %+v %v", d, err)
		}
	})
	t.Run("the first click meets a conflict", func(t *testing.T) {
		w := beginInTheWay(t, "1\n2\n3\n4\n5\n6\nmine\n")
		defer w.r.close()
		w.offers(true)
		if status, text := w.press("settle", false); status != "refused" || !strings.Contains(text, "both changed the same places") {
			t.Fatalf("it says %q %q", status, text)
		}
	})
	t.Run("changed", func(t *testing.T) {
		w := beginInTheWay(t, "mine\n2\n3\n4\n5\n6\n7\n")
		defer w.r.close()
		w.offers(true)
		old := w.stands()
		if _, err := w.window.Work.Decline(t.Context(), w.run, old.Decision); err != nil {
			t.Fatal(err)
		}
		if status, _ := w.pressAt(old.Decision, nil, "accept", false); status != "refused" || w.file("list.txt") != "mine\n2\n3\n4\n5\n6\n7\n" {
			t.Fatalf("an old click on work that was put aside: %q", status)
		}
		if _, err := w.window.Work.Accept(t.Context(), w.run, old.Decision, ""); err == nil {
			t.Fatal("the same in the terminal")
		}
	})
}
