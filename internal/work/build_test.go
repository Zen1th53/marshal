//go:build external

package work

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Work has its name before it starts, and a worker's branch is not named to the user.
func TestNamesOfWork(t *testing.T) {
	for want, task := range map[string]Task{"Tea": {Title: " Tea ", Do: "Write"}, "Write it": {Do: "\nWrite it\nwell"}, "": {}} {
		if got := TitleOf(task); got != want {
			t.Errorf("%q, not %q", got, want)
		}
	}
	b, ctx := newBench(t), context.Background()
	run := b.build("Say hello")
	b.git("worktree", "remove", "--force", b.play.folders[len(b.play.folders)-1])
	b.git("branch", "-D", run.Branch)
	if _, err := b.Accept(ctx, run.ID); err == nil || strings.Contains(err.Error(), "marshal/") {
		t.Errorf("%v", err)
	}
}

// Work that comes after a merge waits for it, says why it still waits, and does not
// start when the work before it is put aside.
func TestBuildAfterAMerge(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	findings := make(chan string, 9)
	b.scripted(func(folder, text string, _ <-chan struct{}) string {
		if strings.HasPrefix(text, "You review") {
			return <-findings
		}
		put(t, folder, oneLine(text[strings.Index(text, "The task: ")+10:], 100)[:3]+".txt", "x\n")
		return "Done."
	})
	one := b.build("One")
	two := b.start(BuildOrder{Task: Task{Title: "Two"}, AfterRun: one.ID})
	until(t, "the wait", func() bool { return strings.Contains(b.run(two).Waits, "“One” is accepted") })
	go b.replay(b.Review(ctx, ReviewOrder{Run: one.ID, Merge: true}))
	findings <- "Finding: low | One.txt:1 | short"
	b.wake()
	until(t, "the reason", func() bool { b.wake(); return strings.Contains(b.run(two).Waits, "the review found something (1)") })
	if _, err := b.Accept(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	until(t, "the second", func() bool { return b.run(two).State == RunFinished })
	if b.git("show", b.run(two).Branch+":One.txt") != "x" {
		t.Error("not on top of the first")
	}
	three := b.start(BuildOrder{Task: Task{Title: "Three"}, AfterRun: two})
	until(t, "the wait", func() bool { return b.run(three).Waits != "" })
	b.Decline(ctx, two)
	b.wake()
	until(t, "the end", func() bool { return b.run(three).State == RunFailed })
	if r := b.run(three); !strings.Contains(r.Why, "was declined") || r.Branch != "" {
		t.Errorf("%+v", r)
	}
	if last, r := b.last(b.Rework(ctx, ReworkOrder{Run: three})); last.Kind != Finished || r.State != RunFinished {
		t.Errorf("the user cannot start it after all: %+v", last)
	}
}

// Work that comes after work without a change does not wait for ever.
func TestAfterNothing(t *testing.T) {
	b := newBench(t)
	b.scripted(func(string, string, <-chan struct{}) string { return "Nothing to do." })
	empty := b.build("Empty")
	id := b.start(BuildOrder{Task: Task{Title: "Next"}, AfterRun: empty.ID})
	until(t, "the end", func() bool { return b.run(id).State == RunFailed })
	if why := b.run(id).Why; !strings.Contains(why, "changed nothing") {
		t.Error(why)
	}
}

// A worker's tools get caches in its folder, which reach no commit and do not stay.
func TestCaches(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	put(t, b.repo, "go.mod", "module x\n")
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "a module")
	var s *script
	var cache string
	s = b.scripted(func(folder, text string, _ <-chan struct{}) string {
		s.mu.Lock()
		env := s.opened[len(s.opened)-1].Env
		s.mu.Unlock()
		if strings.HasPrefix(text, "You review") {
			if len(env) != 0 {
				t.Errorf("a reviewer got %q", env)
			}
			return "No findings."
		}
		at := slices.IndexFunc(env, func(e string) bool { return strings.HasPrefix(e, "GOCACHE="+folder+"/") })
		if at < 0 || len(env) != 1 {
			t.Errorf("a worker got %q", env)
			return ""
		}
		cache = strings.TrimPrefix(env[at], "GOCACHE=")
		if err := os.MkdirAll(cache, 0o700); err != nil {
			t.Error(err)
		}
		put(t, cache, "object", "x")
		put(t, folder, "a.txt", "two\n")
		b.git("-C", folder, "add", "--all") // a worker can commit by itself
		b.git("-C", folder, "commit", "-q", "-m", "mine")
		return "Done."
	})
	run := b.build("Change a")
	if names := b.git("diff", "--name-only", "trunk", run.Branch); names != "a.txt" {
		t.Errorf("the branch has %q", names)
	}
	if _, err := os.Stat(filepath.Dir(cache)); err == nil {
		t.Error("the caches stayed")
	}
	b.read(b.Review(ctx, ReviewOrder{Run: run.ID}))

	// Those of a Marshal that was cut off go too, also when nothing hides them any more.
	k, _ := b.load(run.ID)
	put(t, k.Path, "more.txt", "more\n")
	os.MkdirAll(cache, 0o700)
	put(t, cache, "object", "x")
	k.State, k.Lock = Running, "gone"
	b.save(k)
	if names := b.git("diff", "--name-only", "trunk", b.run(run.ID).Branch); names != "a.txt\nmore.txt" {
		t.Errorf("the branch has %q", names)
	}
	if _, err := b.Accept(ctx, run.ID); err == nil || !strings.Contains(err.Error(), "Review the new changes") {
		t.Fatalf("the recovered change needs a new review: %v", err)
	}
	if last := b.read(b.Review(ctx, ReviewOrder{Run: run.ID})); last.Kind != Finished || last.Review == nil {
		t.Fatal(last)
	}
	if _, err := b.Accept(ctx, run.ID); err != nil || strings.Contains(b.git("worktree", "list"), "\n") {
		t.Errorf("%v, or a folder was left", err)
	}
}
