//go:build external

package work

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/git"
)

// What the user, or the Marshal, changed in the folder can be seen and reviewed, and
// looking changes nothing.
func TestChanges(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	seen := ""
	b.scripted(func(folder, text string, _ <-chan struct{}) string {
		seen = read(folder, "new.txt")
		return "Finding: low | new.txt:1 | short"
	})
	put(t, b.repo, ".gitignore", "secret.txt\n")
	put(t, b.repo, "before.txt", "before\n")
	if err := b.Mark(ctx, "talk-1"); err != nil {
		t.Fatal(err)
	}
	put(t, b.repo, "a.txt", "one\ntwo\n")
	b.git("add", "a.txt")
	put(t, b.repo, "a.txt", "one\nthree\n")
	put(t, b.repo, "new.txt", "new\n")
	put(t, b.repo, "secret.txt", "s\n")
	put(t, b.repo, "huge.bin", strings.Repeat("x", 6<<20))
	before := b.git("status", "--porcelain")
	names := func(s Source) string {
		t.Helper()
		d, err := b.Changes(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		var all []string
		for _, f := range d.Files {
			all = append(all, fmt.Sprintf("%s+%d-%d", f.Path, f.Added, f.Removed))
		}
		return strings.Join(all, " ")
	}
	if got := names(Source{Kind: "folder"}); got != ".gitignore+1-0 a.txt+1-0 before.txt+1-0 new.txt+1-0" {
		t.Errorf("folder: %s", got)
	}
	sources, err := b.Sources(ctx, Source{Key: "talk-1", Title: "This conversation"}, Source{Key: "unknown"})
	if err != nil || len(sources) != 3 || sources[0].Title != "This conversation" || sources[2].Title != "first" {
		t.Fatalf("%+v %v", sources, err)
	}
	if got := names(sources[0]); got != "a.txt+1-0 new.txt+1-0" {
		t.Errorf("since: %s", got)
	}
	if got := names(sources[2]); got != "a.txt+1-0" {
		t.Errorf("commit: %s", got)
	}
	if last := b.read(b.ReviewChanges(ctx, sources[0], EngineChoice{}, Mode{})); last.Kind != Finished {
		t.Fatalf("%+v", last)
	}
	if all, err := b.ReviewsOfChanges(); err != nil || len(all) != 1 || all[0].Review.Findings[0].Wrong != "short" || seen != "new\n" {
		t.Errorf("%+v %v %q", all, err, seen)
	}
	if b.git("status", "--porcelain") != before {
		t.Error("looking changed the folder or the list of files")
	}
	b.git("checkout", "-q", "-b", "side")
	b.git("commit", "-q", "-am", "side")
	b.git("branch", "-q", "-m", "trunk", "main")
	if got := names(Source{Kind: "branch"}); got != "a.txt+1-0" {
		t.Errorf("branch: %s", got)
	}
}

func TestTooMuchToRead(t *testing.T) {
	b := newBench(t)
	put(t, b.repo, "big.txt", strings.Repeat("0123456789abcde\n", git.Most/16+10))
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "big")
	sources, _ := b.Sources(context.Background())
	if _, err := b.Changes(context.Background(), sources[1]); err == nil || !strings.Contains(err.Error(), "16 MB") {
		t.Errorf("%v", err)
	}
}

// A merge of a run that is not kept here is named without the worker's branch.
func TestMergeWithoutItsRun(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	r := b.build("Write the page")
	if _, err := b.Accept(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	b.needs.Store = memory()
	all, err := b.next().Sources(ctx)
	if err != nil || !slices.ContainsFunc(all, func(s Source) bool { return s.Title == "Taken in: Write the page" }) {
		t.Errorf("%+v %v", all, err)
	}
}

// A file that the user changes is offered as soon as somebody asks, without a job.
func TestOwnChangesAreOfferedAtOnce(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	if err := b.Mark(ctx, "talk"); err != nil {
		t.Fatal(err)
	}
	offered := func(since, folder bool) {
		t.Helper()
		all, err := b.Sources(ctx, Source{Key: "talk"})
		if err != nil || len(all) < 2 || all[0].Empty == since || all[1].Empty == folder {
			t.Errorf("%+v %v", all, err)
		}
	}
	offered(false, false)
	put(t, b.repo, "a.txt", "two\n")
	offered(true, true)
	if err := b.Mark(ctx, "talk"); err != nil {
		t.Fatal(err)
	}
	offered(false, true)
	put(t, b.repo, "a.txt", "ten\n") // the same size, and changed before
	offered(true, true)
	put(t, b.repo, "a.txt", "one\n")
	offered(true, false)
}

// Git writes down the time of a file in whole seconds on some computers. A change in the
// same second as a commit, with the same size, is seen all the same.
func TestChangeInTheSecondOfACommit(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second))) // a whole second is left
	put(t, b.repo, "a.txt", "two\n")
	b.git("add", "-A")
	put(t, b.repo, "a.txt", "ten\n")
	time.Sleep(1100 * time.Millisecond)
	d, err := b.Changes(ctx, Source{Kind: "folder"})
	if err != nil || len(d.Files) != 1 || len(d.Files[0].Lines) == 0 || !strings.Contains(fmt.Sprint(d.Files[0].Lines), "ten") {
		t.Errorf("%+v %v", d, err)
	}
}

// What has not changed is marked, so that no window offers to look at it.
func TestNothingChanged(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.Mark(ctx, "talk")
	empty := func() (all []string) {
		sources, err := b.Sources(ctx, Source{Key: "talk"})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range sources {
			if s.Empty {
				all = append(all, s.Kind)
			}
		}
		return all
	}
	if got := empty(); !slices.Equal(got, []string{"since", "folder"}) {
		t.Errorf("%q", got)
	}
	put(t, b.repo, "new.txt", "new\n")
	if got := empty(); len(got) != 0 {
		t.Errorf("%q", got)
	}
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "new")
	if got := empty(); !slices.Equal(got, []string{"folder"}) {
		t.Errorf("%q", got)
	}
}

// What Marshal has merged for a run is no change outside a task; the user's own merge is.
func TestOwnMergesAreNoOutsideChanges(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	run := b.build("Say hello")
	if _, err := b.Accept(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	side := func(branch string) { // a branch with a commit, and one of trunk beside it
		b.git("checkout", "-q", "-b", branch)
		put(t, b.repo, branch+".txt", "x\n")
		b.git("add", "-A")
		b.git("commit", "-q", "-m", "on "+branch)
		b.git("checkout", "-q", "trunk")
	}
	side("mine")
	b.git("merge", "-q", "--no-ff", "-m", "Merge mine: by hand", "mine")
	side("theirs")
	brought, err := b.Bring(ctx, "theirs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Accept(ctx, brought.ID); err != nil {
		t.Fatal(err)
	}
	put(t, b.repo, "a.txt", "two\n")
	b.git("commit", "-q", "-am", "Merge "+run.Branch+": not a merge")
	sources, err := b.Sources(ctx)
	var titles []string
	for _, s := range sources {
		if s.Kind == "commit" {
			titles = append(titles, s.Title)
		}
	}
	if want := []string{"Merge " + run.Branch + ": not a merge", "Merge mine: by hand", "first"}; err != nil || !slices.Equal(titles, want) {
		t.Errorf("%q %v", titles, err)
	}
}

// Work that is accepted after a moment is no change of the user since then. What is
// changed beside it is still shown, also between two merges.
func TestAcceptedWorkIsNotSinceAMoment(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	put(t, b.repo, "a.txt", "mine\n") // in no commit when the moment is
	if err := b.Mark(ctx, "talk"); err != nil {
		t.Fatal(err)
	}
	since := func() string {
		t.Helper()
		all, err := b.Sources(ctx, Source{Key: "talk"})
		if err != nil || all[0].Kind != "since" {
			t.Fatalf("%+v %v", all, err)
		}
		d, err := b.Changes(ctx, all[0])
		if err != nil || all[0].Empty != (len(d.Files) == 0) {
			t.Fatalf("%+v %+v %v", all[0], d, err)
		}
		var names []string
		for _, f := range d.Files {
			names = append(names, f.Path)
		}
		return strings.Join(names, " ")
	}
	accept := func(file string) {
		t.Helper()
		b.play.write = func(folder string) { put(t, folder, file, "work\n") }
		if _, err := b.Accept(ctx, b.build("Write "+file).ID); err != nil {
			t.Fatal(err)
		}
	}
	accept("one.txt")
	accept("two.txt")
	if got := since(); got != "" {
		t.Errorf("after two merges: %s", got)
	}
	put(t, b.repo, "own.txt", "own\n")
	b.git("add", "own.txt")
	b.git("commit", "-q", "-m", "own")
	accept("three.txt")
	put(t, b.repo, "one.txt", "work, and mine\n")
	if got := since(); got != "one.txt own.txt" {
		t.Errorf("after changes of one's own: %s", got)
	}
}
