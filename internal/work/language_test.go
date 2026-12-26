package work

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// Whoever works for an order is told its language, near the start and at the very
// end, also when the plan and an earlier report are in another one.
func TestLanguageOfTheOrder(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	s := b.scripted(func(folder, text string, _ <-chan struct{}) string {
		switch {
		case strings.HasPrefix(text, "You plan"):
			return "Task: Добавь счёт\nDo: Добавь метод в магазин"
		case strings.HasPrefix(text, "You review"):
			return "No findings."
		}
		put(t, folder, "a.txt", text[:200])
		return "Готово."
	})
	b.needs.Known = func(Role, string) string { return "что-то" }
	b.read(b.Plan(ctx, PlanOrder{Text: "Add a method that counts, with a test."}))
	tasks, _ := b.Tasks()
	if err := b.Arrange(tasks[0].ID, nil, []string{"a.txt"}); err != nil { // it keeps the language
		t.Fatal(err)
	}
	first := b.read(b.Build(ctx, BuildOrder{Task: tasks[0]})).Job
	b.read(b.Review(ctx, ReviewOrder{Run: first}))
	b.read(b.Rework(ctx, ReworkOrder{Run: first, Note: "Shorter"}))
	if len(s.told) != 4 {
		t.Fatalf("%d messages", len(s.told))
	}
	for _, text := range s.told {
		if !strings.Contains(text, "Write to the user in English, the language of the user's order.") || !strings.HasSuffix(text, "\n\n(Write to the user in English.)") {
			t.Errorf("the language is not named: %s", text)
		}
	}

	// A task that nobody planned speaks for itself, and is not named when that is not sure.
	b.read(b.Build(ctx, BuildOrder{Task: Task{Do: "Bitta fayl yoz. Tamom."}}))
	if last := s.told[4]; strings.Count(last, "the same language as") != 2 || !strings.HasSuffix(last, "“Bitta fayl yoz.”)") || strings.Contains(last, "English") {
		t.Errorf("%s", last)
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
	if _, err := b.Accept(ctx, run.ID); err != nil || strings.Contains(b.git("worktree", "list"), "\n") {
		t.Errorf("%v, or a folder was left", err)
	}
}

// A run tells the permission mode of its own worker, also when it changes and after
// the end, and its stream tells it each time once.
func TestModeOfAWorker(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	goOn, first, second := make(chan struct{}), Mode{"auto", "Auto review"}, Mode{"full", "Full access"}
	var now atomic.Value
	now.Store(first)
	b.scripted(func(folder, _ string, _ <-chan struct{}) string {
		<-goOn
		put(t, folder, "a.txt", "two\n")
		return "Done."
	})
	b.needs.Engine.Mode = func(Session) Mode { return now.Load().(Mode) }
	events := b.Build(ctx, BuildOrder{Task: Task{Title: "Change a"}})
	id := (<-events).Job
	go b.replay(events)
	until(t, "the mode", func() bool { return b.run(id).Mode == first })
	until(t, "the saved mode", func() bool { k, _ := b.load(id); return k.Mode == first })
	if jobs := b.Jobs(); len(jobs) != 1 || jobs[0].Mode != first {
		t.Errorf("%+v", jobs)
	}
	now.Store(second)
	if r := b.run(id); r.Mode != second {
		t.Errorf("after the change %+v", r.Mode)
	}
	close(goOn)
	until(t, "the end", func() bool { return b.run(id).State == RunFinished })
	if r := b.run(id); r.Mode != second {
		t.Errorf("after the end %+v", r.Mode)
	}
	again, _ := b.Watch(ctx, id)
	var told []Mode
	for e := range again {
		if e.Kind == ModeIs {
			told = append(told, e.Mode)
		}
	}
	if !slices.Equal(told, []Mode{first, second}) {
		t.Errorf("the stream told %+v", told)
	}
}
