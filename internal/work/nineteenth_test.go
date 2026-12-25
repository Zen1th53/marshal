package work

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// A worker that met a limit goes on with the account that the user chose, and what comes
// after it stays there, until another account or another engine is chosen.
func TestAnotherAccount(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.says(nil) // it is told below, because it goes by the account
	b.needs.Engine.Key = func(Session) string { return "key" }
	var opened []Opening
	open := b.needs.Engine.OpenFor
	b.needs.Engine.OpenFor = func(ctx context.Context, o Opening) (Session, error) {
		opened = append(opened, o)
		return open(ctx, o)
	}
	b.needs.Engine.Send = func(ctx context.Context, s Session, m Message) <-chan Event {
		out := make(chan Event, 1)
		if opened[len(opened)-1].Account == "" {
			out <- Event{Kind: Failed, Text: "The limit is used up.", Limit: &Limit{}}
		} else {
			put(t, opened[len(opened)-1].Folder, "a.txt", time.Now().String())
			out <- Event{Kind: Finished}
		}
		close(out)
		return out
	}
	first := b.run(b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "Do"}, Engine: EngineChoice{Engine: "one"}})).Job)
	if first.Wants != WantsLimit || first.Account != "" {
		t.Fatalf("%+v", first)
	}
	again := func(o ReworkOrder) Run {
		t.Helper()
		return b.run(b.read(b.Rework(ctx, o)).Job)
	}
	moved := again(ReworkOrder{Run: first.ID, Account: "second", Same: true})
	if moved.State != RunFinished || moved.Account != "second" || moved.Ordered.Engine != "one" || opened[1].Resume != "" || b.run(first.ID).Wants != "" {
		t.Errorf("%+v %+v", moved, opened[1])
	}

	// Stopped while it waits, it keeps the account for the one that takes its place.
	later := b.Rework(ctx, ReworkOrder{Run: first.ID, Account: "third", NotBefore: time.Now().Add(time.Hour)})
	waits := (<-later).Job
	b.Stop(waits)
	b.replay(later)
	third := again(ReworkOrder{Run: waits})
	same := again(ReworkOrder{Run: moved.ID, Note: "more", Same: true})
	usual := again(ReworkOrder{Run: moved.ID, Note: "more", Account: "one"})
	other := again(ReworkOrder{Run: moved.ID, Note: "more", Engine: EngineChoice{Engine: "two"}})
	got := []string{third.Account, same.Account, usual.Account, other.Account}
	if want := []string{"third", "second", "one", ""}; !slices.Equal(got, want) {
		t.Errorf("%q, not %q", got, want)
	}
	if opened[3].Resume != "key" {
		t.Errorf("the session of the same account is not opened again: %+v", opened[3])
	}
}

// An engine reads the whole list of tasks, of the work and of what happened, page by page,
// each thing once.
func TestStatusByPages(t *testing.T) {
	w := newTalks(t)
	for i := range 120 {
		if _, err := w.AddTask(Task{Title: fmt.Sprintf("Task no %d.", i)}); err != nil {
			t.Fatal(err)
		}
		w.save(kept{Run: Run{ID: newID(), Task: Task{Title: fmt.Sprintf("Work no %d.", i)}, State: RunFailed, Started: time.Now()}})
		w.happened(about{what: "merge", title: fmt.Sprintf("Event no %d.", i)}, "finished")
	}
	ask := regexp.MustCompile(`only “(\w+)”, after “(\w+)”`)
	digest, _ := w.Digest()
	if all := ask.FindAllStringSubmatch(digest, -1); len(all) != 1 || all[0][1] != "work" || !strings.Contains(digest, "Task no 119. (open)") {
		t.Fatalf("the short state hides a task or does not lead to the older work: %q", all)
	}
	for only, name := range map[string]string{"tasks": "Task", "work": "Work", "events": "Event"} {
		all, after := "", ""
		for pages := 0; ; pages++ {
			text := w.orders("one", "work_status", fmt.Sprintf(`{"only":%q,"after":%q}`, only, after))
			all += text
			next := ask.FindStringSubmatch(text)
			if next == nil {
				break
			}
			if after = next[2]; next[1] != only || pages > 20 {
				t.Fatalf("%s: %q", only, next)
			}
		}
		for i := range 120 {
			if n := strings.Count(all, fmt.Sprintf("%s no %d.", name, i)); n != 1 {
				t.Errorf("%s no %d is there %d times", name, i, n)
			}
		}
	}
	for _, wrong := range []string{`{"after":"x"}`, `{"only":"tasks","after":"x"}`} {
		if text := w.orders("one", "work_status", wrong); strings.Contains(text, "Task no") {
			t.Errorf("%s: %s", wrong, text)
		}
	}
}

// The chat's orders about a named piece of work reach that one, also while another worker
// is at work.
func TestOrdersAboutNamedWork(t *testing.T) {
	w := newTalks(t)
	s := w.scripted(func(folder, text string, stop <-chan struct{}) string {
		if strings.Contains(text, "The task: Endless") || strings.Contains(text, "Use one file") {
			<-stop
			return "Stopped."
		}
		put(t, folder, "made.txt", "made\n")
		return "Done."
	})
	w.needs.Rules = func() Rules { return Rules{TestCommand: "make test"} }
	tested := ""
	w.runTests = func(_ context.Context, _, command string, out io.Writer) int {
		tested = command
		fmt.Fprint(out, "all is well")
		return 0
	}
	has := func(tool, arguments, want string) {
		t.Helper()
		if got := w.orders("two", tool, arguments); !strings.Contains(got, want) {
			t.Errorf("%s %s: %q is not in %s", tool, arguments, want, got)
		}
	}
	one, two := w.build("One"), w.build("Two")
	long := w.start(BuildOrder{Task: Task{Title: "Endless"}})
	named := func(id string) string { return fmt.Sprintf(`{"run":%q}`, id) }

	has("work_changes", `{}`, "pieces of work fit")
	has("work_changes", named(one.ID), "made.txt: added, +1 -0")
	has("work_test", named(one.ID), "The tests of “One” run")
	until(t, "the tests", func() bool { return w.run(one.ID).Check != nil })
	if c := w.run(one.ID).Check; c.State != CheckPassed || tested != "make test" || w.run(two.ID).Check != nil {
		t.Errorf("%+v with %q", c, tested)
	}
	has("work_put_aside", named(two.ID), "kept on the branch "+two.Branch)
	has("work_merge", named(one.ID), "“One” is now in trunk")
	if a, b := w.run(one.ID).State, w.run(two.ID).State; a != RunAccepted || b != RunDeclined {
		t.Errorf("%s and %s", a, b)
	}

	has("work_say", fmt.Sprintf(`{"run":%q,"text":"Use one file","now":true}`, long), "The worker gets it")
	until(t, "the words", func() bool { return strings.Contains(s.texts(), "Use one file") })
	has("work_stop", named("nothing"), "Nothing runs under this id")
	has("work_stop", named(long), "It is being stopped")
	until(t, "the end", func() bool { return w.run(long).State != Running })
}

// A worker's step shows what it changed, also after a restart, and very long changes do not
// pile up.
func TestStepShowsItsChange(t *testing.T) {
	b := newBench(t)
	const short = "a.txt\n- one\n+ two"
	long := "b.txt\n" + strings.Repeat("+ a line of a long file\n", 20_000)
	b.says(func(string, EngineChoice) []Event {
		all := []Event{}
		for i := range 80 {
			all = append(all, Event{Kind: ActivityStep, Activity: Activity{ID: fmt.Sprint("long", i), Title: "Edit b.txt", State: ActivityDone, Change: long}})
		}
		return append(all, Event{Kind: ActivityStep, Activity: Activity{ID: "short", Title: "Edit a.txt", State: ActivityDone, Change: short}}, Event{Kind: Finished})
	})
	id := b.build("Change").ID
	look := func(events []Event, most int) {
		t.Helper()
		size, last, whole := 0, "", 0
		for _, e := range events {
			size += len(e.Activity.Change)
			switch c := e.Activity.Change; {
			case e.Activity.ID == "short":
				last = c
			case strings.HasPrefix(c, "b.txt\n+ a line of a long file\n") && strings.HasSuffix(c, "because it is long.)"):
				whole++
			case strings.HasPrefix(e.Activity.ID, "long") && !strings.Contains(c, "is left out"):
				t.Errorf("a change is gone and nothing says so: %q", oneLine(c, 80))
			}
		}
		if last != short || whole == 0 || size > most {
			t.Errorf("%q, %d long ones, %d bytes in all", last, whole, size)
		}
	}
	events, _ := b.Watch(context.Background(), id)
	var all []Event
	for e := range events {
		all = append(all, e)
	}
	look(all, 5<<20)
	kept, err := b.next().Steps(id)
	if err != nil {
		t.Fatal(err)
	}
	look(kept, 150<<10)
}

// Work goes on when its window is left, and another window finds it. Every other end of the
// window's ctx stops it.
func TestWindowIsLeft(t *testing.T) {
	b := newBench(t)
	goOn := make(chan struct{})
	b.scripted(func(folder, _ string, stop <-chan struct{}) string {
		select {
		case <-goOn:
		case <-stop:
		}
		put(t, folder, "made.txt", "made\n")
		return "Done."
	})
	told := make(chan Happening, 99)
	b.needs.Happened = func(w Happening) { told <- w }
	begin := func(title string) (run string, events <-chan Event, leave context.CancelCauseFunc) {
		window, leave := context.WithCancelCause(context.Background())
		page, end := context.WithCancel(window) // as a window makes its own
		t.Cleanup(end)
		events = b.Build(page, BuildOrder{Task: Task{Title: title}})
		return (<-events).Job, events, leave
	}
	stays, events, leave := begin("Stays")
	stops, others, stop := begin("Stops")
	leave(ErrLeft)
	stop(nil)
	for e := range events { // it ends, though the work does not
		if e.Kind == Finished || e.Kind == Failed {
			t.Errorf("%+v", e)
		}
	}
	if last := b.read(others); !last.Stopped || b.run(stops).State != RunStopped {
		t.Errorf("%+v", last)
	}
	until(t, "the one that goes on", func() bool { all := b.Jobs(); return len(all) == 1 && all[0].ID == stays && all[0].Chat })
	watched, there := b.Watch(context.Background(), stays)
	if !there {
		t.Fatal("another window does not find it")
	}
	close(goOn)
	if last := b.read(watched); last.Kind != Finished || last.Stopped || b.run(stays).State != RunFinished {
		t.Errorf("%+v", last)
	}
	until(t, "the word of its end", func() bool {
		for len(told) > 0 {
			if w := <-told; w.Title == "Stays" && w.Text == "finished" {
				return w.Chat
			}
		}
		return false
	})
}
