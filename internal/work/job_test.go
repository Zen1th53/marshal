package work

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// All that an engine tells of its steps reaches the stream, and is there after a restart.
func TestWhatAnEngineTells(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	helper := Activity{ID: "h", Title: "Look for tests", State: ActivityStarted, Helper: true}
	inner := Activity{ID: "i", Title: "Read", State: ActivityDone, Of: "h"}
	command := Activity{ID: "c", Title: "go test", State: ActivityFailed, Took: 3 * time.Second, Output: "FAIL\n", Cut: true, Why: "It ended with 1."}
	question := Question{ID: "q", Text: "Run it?\nFirst\nThen", Plan: "# First\n- Then", Reason: "To see the tests", Choices: []Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "Leave it", No: true}}}
	todo := []Step{{"Read", ActivityDone}, {"Write", ActivityWaits}}
	ended := Activity{ID: "h", State: ActivityDone, Helper: true}
	b.says(func(string, EngineChoice) []Event {
		return []Event{{Kind: ToDo, Steps: todo[:1]}, {Kind: ToDo, Steps: todo}, {Kind: ActivityStep, Activity: helper}, {Kind: ActivityStep, Activity: inner},
			{Kind: ActivityStep, Activity: ended}, {Kind: ActivityStep, Activity: command}, {Kind: Asked, Question: question}, {Kind: Finished}}
	})
	b.needs.Engine.Answer = func(Session, string, string) error { return nil }
	var lists [][]Step
	var got Activity
	id := ""
	for e := range b.Build(ctx, BuildOrder{Task: Task{Title: "Test"}}) {
		id = e.Job
		switch {
		case e.Kind == Helpers:
			lists = append(lists, e.Steps)
		case e.Kind == ActivityStep && e.Activity.ID == "c":
			got = e.Activity
		case e.Kind == Asked:
			if time.Since(e.Question.At) > time.Minute {
				t.Errorf("asked at %v", e.Question.At)
			}
			if e.Question.At = question.At; !reflect.DeepEqual(e.Question, question) {
				t.Errorf("%+v", e.Question)
			}
		}
	}
	want := [][]Step{{{"Look for tests", ActivityStarted}}, {{"Look for tests", ActivityDone}}}
	if !reflect.DeepEqual(lists, want) || got != command {
		t.Errorf("%+v %+v", lists, got)
	}

	next := New() // the next start
	next.Connect(b.needs)
	defer next.Close()
	kept, err := next.Steps(id)
	is := func(what func(Event) bool) bool { return slices.ContainsFunc(kept, what) }
	if err != nil || !is(func(e Event) bool { return e.Activity == command }) || !is(func(e Event) bool { return e.Activity == inner }) ||
		!is(func(e Event) bool { return e.Activity.Title == "Asked you: Run it?" }) ||
		!is(func(e Event) bool { return e.Kind == ToDo && reflect.DeepEqual(e.Steps, todo) }) ||
		!is(func(e Event) bool { return e.Kind == Helpers && reflect.DeepEqual(e.Steps, want[1]) }) {
		t.Errorf("%+v %v", kept, err)
	}
}

// A worker that prints without end fills neither the memory nor the store.
func TestOutputIsBounded(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.says(func(string, EngineChoice) (all []Event) {
		for i := range 200 {
			id := string(rune('A' + i))
			all = append(all, Event{Kind: ActivityStep, Activity: Activity{ID: id, Title: "print " + id, State: ActivityDone, Output: strings.Repeat("я", 40<<10) + id}})
		}
		return append(all, Event{Kind: Finished})
	})
	id := b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "Print"}})).Job
	size, last := 0, Event{}
	for _, e := range b.job(id).events {
		size += len(e.Activity.Output)
		if strings.HasPrefix(e.Activity.Title, "print ") {
			last = e
		}
	}
	if end := string(rune('A' + 199)); size > mostPrinted || size < mostPrinted/4 || !last.Activity.Cut || !strings.HasSuffix(last.Activity.Output, end) {
		t.Errorf("%d bytes in the memory", size)
	}
	r, _, _ := b.needs.Store.Load(stepsKind, id)
	kept, err := b.Steps(id)
	printed := 0
	for _, e := range kept {
		if strings.HasPrefix(e.Activity.Title, "print ") {
			printed++
		}
	}
	if err != nil || len(r.Data) > 200<<10 || printed != 200 {
		t.Errorf("%d bytes in the store, %d commands, %v", len(r.Data), printed, err)
	}
}

// A new to-do list does not break a sentence, the lists of a very long run are kept,
// and the word that a command is silent is no sign of life.
func TestListsBesideTheText(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	todo := []Step{{"Write", ActivityStarted}}
	b.says(func(string, EngineChoice) []Event {
		all := []Event{{Kind: ToDo, Steps: todo}, {Kind: TextPiece, Text: "All is "}, {Kind: ToDo, Steps: todo}, {Kind: Progress, Text: "It is silent."}, {Kind: TextPiece, Text: "done."}}
		for i := range 60 {
			all = append(all, Event{Kind: ActivityStep, Activity: Activity{ID: string(rune('A' + i)), Title: strings.Repeat("x", 8<<10), State: ActivityDone}})
		}
		return append(all, Event{Kind: Finished})
	})
	run := b.run(b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "Do"}})).Job)
	kept, err := b.Steps(run.ID)
	if run.Report != "All is done." || err != nil || kept[0].Activity.ID != "marshal-cut" ||
		!slices.ContainsFunc(kept, func(e Event) bool { return e.Kind == ToDo && reflect.DeepEqual(e.Steps, todo) }) {
		t.Errorf("%q, %d steps, %v", run.Report, len(kept), err)
	}

	quiet, asked := make(chan Event), make(chan struct{})
	b.needs.Engine.Send = func(context.Context, Session, Message) <-chan Event { close(asked); return quiet }
	events := b.Build(ctx, BuildOrder{Task: Task{Title: "Do"}})
	id := (<-events).Job
	go b.replay(events)
	<-asked
	j := b.job(id)
	long := time.Now().Add(-time.Hour)
	j.mu.Lock()
	j.heard = long
	j.mu.Unlock()
	quiet <- Event{Kind: Progress, Text: "It is silent."}
	quiet <- Event{Kind: Progress, Text: "It is silent."} // the first one is through then
	j.mu.Lock()
	if !j.heard.Equal(long) {
		t.Error("it counts as a sign of life")
	}
	j.mu.Unlock()
	quiet <- Event{Kind: Finished}
	until(t, "the end", func() bool { return b.run(id).State == RunFinished })
}

// The last step of a worker that only writes does not speak of its folder.
func TestTheLastStepIsNotOld(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	put(t, b.repo, "a.txt", "not committed\n")
	b.scripted(func(string, string, <-chan struct{}) string { return "Page after page." })
	var titles []string
	for e := range b.Build(ctx, BuildOrder{Task: Task{Title: "Write"}}) {
		if e.Kind == ActivityStep {
			titles = append(titles, e.Activity.Title)
		}
	}
	if len(titles) < 3 || !strings.HasPrefix(titles[0], "Starts from your last commit") || titles[len(titles)-1] != "The worker has begun" {
		t.Errorf("%q", titles)
	}
}

// What the user has stopped stays stopped, also when Marshal is closed before the engine
// has ended.
func TestStopAndQuit(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	begun := make(chan struct{}, 9)
	b.scripted(func(folder, text string, stop <-chan struct{}) string {
		if !strings.HasPrefix(text, "You review") {
			put(t, folder, "new.txt", "new\n")
			return "Done."
		}
		begun <- struct{}{}
		<-stop
		time.Sleep(200 * time.Millisecond)
		return ""
	})
	run := b.build("New")
	go b.replay(b.Review(ctx, ReviewOrder{Run: run.ID, Merge: true}))
	<-begun
	b.StopAll()
	b.Close()
	next := New()
	next.Connect(b.needs)
	defer next.Close()
	if n := next.ResumeReviews(); n != 0 {
		t.Error("a review that the user stopped goes on")
	}
	if k, _ := next.load(run.ID); k.ReviewWhy != "The review was stopped." {
		t.Errorf("%q", k.ReviewWhy)
	}
}

// The end of Marshal is not a stop by the user, and who works is known from the start.
func TestClosingIsNoStop(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.scripted(func(folder, text string, stop <-chan struct{}) string {
		if strings.Contains(text, "The task: Done") && !strings.HasPrefix(text, "You review") {
			put(t, folder, "new.txt", "new\n")
			return "Done."
		}
		<-stop
		return ""
	})
	_, done := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "Done"}, Engine: EngineChoice{Engine: "script"}}))
	choice := EngineChoice{Engine: "script", Model: "one", Effort: "low"}
	read := func(events <-chan Event) (last Event) {
		for e := range events {
			last = e
		}
		return last
	}
	mine := b.Build(ctx, BuildOrder{Task: Task{Title: "Stopped"}, Engine: choice})
	until(t, "the worker", func() bool { all := b.Jobs(); return len(all) == 1 && all[0].With == choice })
	time.Sleep(50 * time.Millisecond)
	b.StopAll()
	if last := read(mine); !last.Stopped || last.Closed || last.Text != "" || b.run(last.Job).Why != "" {
		t.Errorf("%+v", last)
	}
	inner, cancel := context.WithCancel(ctx)
	build := b.Build(inner, BuildOrder{Task: Task{Title: "Closed"}, Engine: choice})
	plan := b.Plan(inner, PlanOrder{Text: "Closed", Engine: choice})
	review := b.Review(inner, ReviewOrder{Run: done.ID, Engine: choice})
	until(t, "all three", func() bool { return len(b.Jobs()) == 3 })
	b.Closing()
	cancel() // as a window does that is closed before the head
	for _, events := range []<-chan Event{plan, build, review} {
		if last := read(events); !last.Closed || !last.Stopped || !strings.HasPrefix(last.Text, "Marshal was closed") {
			t.Errorf("%+v", last)
		}
	}
	if why := b.run(done.ID).ReviewWhy; !strings.HasPrefix(why, "Marshal was closed") {
		t.Errorf("the review: %s", why)
	}
	runs, _ := b.Runs()
	if !strings.HasPrefix(runs[0].Why, "Marshal was closed") || runs[0].Ordered != choice {
		t.Errorf("%+v", runs[0])
	}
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

// What an engine says while it opens is shown, and its failure keeps its button.
func TestProgressAndButton(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	var late func(string)
	var got EngineChoice
	b.needs.Engine.OpenFor = func(_ context.Context, o Opening) (Session, error) {
		got, late = o.Engine, o.Say
		o.Say("Getting the adapter")
		o.Say("")
		return nil, &Failure{Text: "Node.js is missing.", Button: &Button{Title: "Get Node.js", Address: "https://nodejs.org/"}}
	}
	var lines []string
	var last Event
	for e := range b.Build(ctx, BuildOrder{Task: Task{Title: "Say hello"}}) {
		if e.Kind == Progress {
			lines = append(lines, e.Text)
		}
		last = e
	}
	if len(lines) != 1 || lines[0] != "Getting the adapter" {
		t.Errorf("lines %q", lines)
	}
	if last.Kind != Failed || last.Button == nil || last.Button.Title != "Get Node.js" {
		t.Errorf("%+v", last)
	}
	run := b.run(last.Job)
	if run.State != RunFailed || run.Button == nil || *run.Button != *last.Button || run.Engine != "played" {
		t.Errorf("%+v", run)
	}
	if got != (EngineChoice{"played", "usual", "high"}) {
		t.Errorf("opened with %+v", got)
	}

	// Nothing comes after the end, neither from the engine nor from this branch.
	late("too late")
	b.job(run.ID).tell(Event{Kind: Progress, Text: "too late"})
	short, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	again, _ := b.Watch(short, run.ID)
	if b.replay(again) != Failed || short.Err() != nil {
		t.Error("the stream did not end with its last event")
	}
}

func TestEngineIsSettled(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	for _, c := range []struct{ asked, want EngineChoice }{
		{EngineChoice{}, EngineChoice{"played", "usual", "high"}},
		{EngineChoice{Engine: "played", Model: "big"}, EngineChoice{"played", "big", ""}},
		{EngineChoice{Engine: "other"}, EngineChoice{"other", "", ""}},
	} {
		if got, err := b.settled(c.asked); err != nil || got != c.want {
			t.Errorf("%+v became %+v, %v", c.asked, got, err)
		}
	}
	b.needs.Start = nil
	if last := b.read(b.Build(ctx, BuildOrder{Task: Task{Title: "Say hello"}})); last.Kind != Failed || last.Text == "" {
		t.Errorf("%+v", last)
	}
	if runs, _ := b.Runs(); len(runs) != 0 || b.git("branch", "--list", "marshal*") != "" {
		t.Errorf("something was made: %+v", runs)
	}
}
