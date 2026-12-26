package marshal

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// finder is a reviewer that finds one thing, and writes it with marks.
type finder struct{ *playedEngine }

func (e finder) Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event {
	if !strings.HasPrefix(m.Text, "You review") {
		return e.playedEngine.Send(ctx, s, m)
	}
	out := make(chan engines.Event, 2)
	out <- engines.Event{Kind: engines.KindText, Text: "I read it.\nFinding: high | mine.txt:1 | `mine` says nothing"}
	out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: "Claude Code", Model: "Opus"}}
	close(out)
	return out
}

// A finding comes to the page in the form by which the page takes it out of the reviewer's
// words, also when it has marks in it. In other words it would stand there twice.
func TestFindingStandsOnceOnThePage(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	alone(t)
	e := finder{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}}
	r := beginWith(t, e, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	if err := os.WriteFile(filepath.Join(folder, "mine.txt"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	own, err := r.ownSources(t.Context(), "")
	if err != nil || len(own) == 0 {
		t.Fatalf("no changes: %+v %v", own, err)
	}
	p.do("work", "reviewown", map[string]any{"id": ownID(own[0])})
	type job struct {
		Kind, State, Text string
		Findings          []struct{ Place, Wrong, Serious string }
	}
	var done job
	p.until("the end of the review", func(f frame) bool {
		var d struct {
			Places struct{ Work struct{ Jobs []job } }
		}
		_ = json.Unmarshal([]byte(f.raw), &d)
		for _, j := range d.Places.Work.Jobs {
			if j.Kind == "review" && len(j.Findings) > 0 {
				done = j
			}
		}
		return done.Kind != ""
	})
	if done.Findings[0].Wrong != "mine says nothing" || strings.TrimSpace(done.Text) != "I read it.\nFinding: high | mine.txt:1 | mine says nothing" {
		t.Fatalf("%+v", done)
	}
}

// Files that the user changes are offered for a review as soon as the page looks, and no
// longer once they are as they were, without any job.
func TestOwnFilesAreNoticedWithoutAJob(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, p := playedIn(t, filepath.Join(t.TempDir(), "walk.play"), folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	const theirs = "Changes in no commit yet"
	look := func(what, content string, offered bool) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		// The page asks again and again while it is in view: a look that comes while all is
		// being read is left out.
		soonTrue(t, what, func() bool {
			if got := p.get("/api/places/work?what=own"); !strings.Contains(got, "done") {
				t.Fatal(got)
			}
			return strings.Contains(p.get("/api/board"), theirs) == offered
		})
		all, err := r.needsOfTerminal(nil).Work.Sources(t.Context())
		if err != nil || slices.ContainsFunc(all, func(s terminal.Source) bool { return strings.Contains(s.Name, theirs) }) != offered {
			t.Errorf("%s: the terminal has %+v %v", what, all, err)
		}
	}
	p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	look("nothing of the user's", "package main\n", false)
	look("the user's change", "package other\n", true)
	look("nothing any more", "package main\n", false)
	look("the next change, as long as the file was", "package mine\n", true)
	if runs, err := r.work.Runs(); err != nil || len(runs) != 0 {
		t.Fatalf("a job ran: %+v %v", runs, err)
	}
}

// Changes of one's own in which nothing is changed are offered for a review in no window.
func TestNothingChangedIsNotOffered(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, _ := begin(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, f := startPage(t, r)
	p.say(f, "Hello")
	id := p.until("the reply", ended(1)).Conversation.ID
	offered := func() (page, terminal int) {
		t.Helper()
		own, err := r.needsOfWeb().Work.OwnIn(t.Context(), id)
		all, err2 := r.needsOfTerminal(nil).Work.Sources(t.Context())
		if err != nil || err2 != nil {
			t.Fatal(err, err2)
		}
		return len(own), len(all)
	}
	// The commit is there to be reviewed, and nothing else.
	if a, b := offered(); a != 1 || b != 1 {
		t.Fatalf("%d on the page and %d in the terminal, and nothing was changed", a, b)
	}
	if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte("package other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a, b := offered(); a < 2 || b < 2 {
		t.Fatalf("%d on the page and %d in the terminal of a real change", a, b)
	}
}

// The reviews of the user's own changes come to the terminal, under the ID of what they are of.
func TestOwnReviewsInTheTerminal(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, e := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	if err := os.WriteFile(filepath.Join(folder, "mine.txt"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	window := r.needsOfTerminal(nil).Work
	of, err := window.Sources(t.Context())
	if err != nil || len(of) == 0 {
		t.Fatalf("no changes: %+v %v", of, err)
	}
	e.look <- struct{}{}
	for range window.ReviewChanges(t.Context(), of[0].ID, terminal.Choice{}) {
	}
	if all, err := window.OwnReviews(); err != nil || len(all) != 1 || all[0].ID != of[0].ID || all[0].Review.At.IsZero() {
		t.Fatalf("not kept: %+v %v", all, err)
	}
}

// A review of the user's own changes is there after a restart, and a review that the end of
// Marshal cut off goes on once by itself.
func TestReviewsOverARestart(t *testing.T) {
	git, folder, state := gitHere(t), t.TempDir(), t.TempDir()
	r, e := beginBuilder(t, folder, state)
	repository(t, git, folder)
	p, _ := startPage(t, r)
	if err := os.WriteFile(filepath.Join(folder, "mine.txt"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	own, err := r.ownSources(t.Context(), "")
	if err != nil || len(own) == 0 {
		t.Fatalf("no changes: %+v %v", own, err)
	}
	e.look <- struct{}{}
	p.do("work", "reviewown", map[string]any{"id": ownID(own[0])})
	next(t, e.begun)
	soonTrue(t, "the review", func() bool { all, _ := r.work.ReviewsOfChanges(); return len(all) == 1 })

	p.do("work", "build", map[string]any{"text": "Make made.txt"})
	soonTrue(t, "the work", func() bool {
		all, _ := r.work.Runs()
		return len(all) == 1 && all[0].State == work.RunFinished
	})
	all, _ := r.work.Runs()
	p.do("work", "reload", map[string]any{})
	p.until("the work on the page", rawHas(all[0].ID))
	p.do("work", "review", map[string]any{"id": all[0].ID})
	next(t, e.begun)
	r.close()

	r, e = beginBuilderAgain(t, git, folder, state)
	defer r.close()
	next(t, e.begun) // nobody pressed anything
	e.look <- struct{}{}
	p, _ = startPage(t, r)
	soonTrue(t, "the end of the review", func() bool { all, _ := r.work.Runs(); return all[0].Review != nil })
	p.do("work", "reload", map[string]any{})
	p.until("the review of the own changes", rawHas(`"`+ownID(own[0])+`"`, own[0].Title))
	kept, err := r.needsOfWeb().Work.OwnReviews()
	if err != nil || len(kept) != 1 || kept[0].ID != ownID(own[0]) {
		t.Fatalf("not kept: %+v %v", kept, err)
	}
}
