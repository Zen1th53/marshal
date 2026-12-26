package marshal

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/work"
)

// systemShown is what these tests read of "This computer".
type systemShown struct {
	Running []struct {
		Folder     string
		Self, Same bool
	}
	Figures []struct {
		Kind, About string
		Count       int
		Most        int64
	}
}

func (p *page) system() (s systemShown) {
	p.t.Helper()
	if err := json.Unmarshal([]byte(p.get("/api/places/computer")), &s); err != nil {
		p.t.Fatal(err)
	}
	return s
}

func (s systemShown) figure(kind project.FigureKind, about string) (count int, most int64) {
	for _, f := range s.Figures {
		if f.Kind == string(kind) && f.About == about {
			return f.Count, f.Most
		}
	}
	return 0, 0
}

// The page says how long a worker was silent, how long the tests took and how long a limit
// lasted. A run of the tests that did not take place is no figure.
func TestFiguresAreOnThePage(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, _ := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	close(r.computer.there) // as with the first reading, which only the windows' life takes
	p, _ := startPage(t, r)
	p.do("work", "build", map[string]any{"text": "Make made.txt"})

	happened := r.needsOfWork("").Happened
	for _, c := range []work.Check{{Command: "make proof", State: work.CheckPassed, Took: 7 * time.Second}, {Command: "make nothing", State: work.CheckNotRun}} {
		c.At = time.Now()
		data, _ := json.Marshal(c)
		if err := r.opened.Put(project.Record{Kind: "work-check", Key: "project", Bytes: data, Time: c.At}); err != nil {
			t.Fatal(err)
		}
		happened(work.Happening{What: "check", Text: "started"})
		happened(work.Happening{What: "check", Text: "finished"})
	}

	limit := func(resets time.Time, model bool) engines.Event {
		return engines.Event{Kind: engines.KindFailed, Failed: engines.Failed{Limit: engines.LimitReached{Reached: true, Resets: resets, Model: model}}}
	}
	finished, soon := engines.Event{Kind: engines.KindFinished}, time.Now().Add(50*time.Millisecond)
	r.measureLimit(limit(time.Time{}, false), "claude", "") // nobody knows how long that one lasts
	r.measureLimit(finished, "claude", "")
	r.measureLimit(limit(soon, true), "claude", "") // another model can go on
	r.measureLimit(finished, "claude", "")
	r.measureLimit(limit(soon, false), "claude", "")
	r.measureLimit(finished, "claude", "second") // another account
	time.Sleep(200 * time.Millisecond)
	r.measureLimit(finished, "claude", "")
	r.measureLimit(finished, "claude", "")

	var s systemShown
	soonTrue(t, "the figures", func() bool {
		s = p.system()
		silent, _ := s.figure(project.FigureSilence, "Claude Code")
		return silent == 1
	})
	if n, most := s.figure(project.FigureCheck, "make proof"); n != 1 || most != int64(7*time.Second) {
		t.Errorf("the tests: %d times, %d", n, most)
	}
	if n, _ := s.figure(project.FigureCheck, "make nothing"); n != 0 {
		t.Error("tests that did not run have a figure")
	}
	if n, most := s.figure(project.FigureLimit, "Claude Code"); n != 1 || most > int64(50*time.Millisecond) {
		t.Errorf("the limit: %d times, %s", n, time.Duration(most))
	}
}

// "This computer" names the other Marshals that run, and forgets one that was closed.
func TestOtherMarshalsAreOnThePage(t *testing.T) {
	state := t.TempDir()
	r, _ := begin(t, t.TempDir(), state)
	defer r.close()
	close(r.computer.there) // as with the first reading, which only the windows' life takes
	p, _ := startPage(t, r)
	other, _ := begin(t, t.TempDir(), state)
	folder := other.opened.Folder
	named := func() bool {
		for _, m := range p.system().Running {
			if m.Folder == folder && !m.Self && !m.Same {
				return true
			}
		}
		return false
	}
	soonTrue(t, "the other one", named)
	other.close()
	soonTrue(t, "its end", func() bool { return !named() })
}
