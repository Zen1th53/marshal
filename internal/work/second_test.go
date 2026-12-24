package work

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A new plan adds to the list, also after the user edited it.
func TestPlanAddsToTheList(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.read(b.Plan(ctx, PlanOrder{Text: "Greet"}))
	text, _ := b.TasksText()
	edited, err := b.SaveTasksText(strings.Replace(text, "in English", "in French", 1))
	if err != nil {
		t.Fatal(err)
	}
	if last := b.read(b.Plan(ctx, PlanOrder{Text: "Greet again"})); last.Kind != Finished {
		t.Fatalf("%+v", last)
	}
	tasks, err := b.Tasks()
	if err != nil || len(tasks) != 2 || tasks[0] != edited[0] || !strings.Contains(tasks[1].Do, "in English") || tasks[1].ID == tasks[0].ID {
		t.Fatalf("%+v, %v", tasks, err)
	}

	// A list that cannot be read is not replaced.
	b.needs.Store.Save(Record{Kind: planKind, Key: planKey, Data: []byte("{")})
	if last := b.read(b.Plan(ctx, PlanOrder{Text: "Greet"})); last.Kind != Failed {
		t.Errorf("%+v", last)
	}
	if r, _, _ := b.needs.Store.Load(planKind, planKey); string(r.Data) != "{" {
		t.Error("the list was replaced")
	}
}

// What an engine says while it opens is shown, and its failure keeps its button.
func TestProgressAndButton(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	var late func(string)
	var got EngineChoice
	b.needs.Engine.Open = nil
	b.needs.Engine.OpenTelling = func(_ context.Context, _ string, c EngineChoice, say func(string)) (Session, error) {
		got, late = c, say
		say("Getting the adapter")
		say("")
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

func TestPrepare(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	open := func(name string) string {
		b.needs.Folder = filepath.Join(filepath.Dir(b.repo), name)
		b.repo = b.needs.Folder
		os.MkdirAll(b.repo, 0o700)
		return b.repo
	}
	offer := func() *Preparation { return b.Functions(ctx)[1].Prepare }

	if offer() != nil {
		t.Error("offered for a folder that is ready")
	}
	folder := open("plain")
	put(t, folder, "a.txt", "one\n")
	put(t, folder, "secret.txt", "s\n")
	put(t, folder, ".gitignore", "secret.txt\n")
	o := offer()
	if o == nil || !strings.Contains(o.Button, "Git repository") || !strings.Contains(o.Does, folder) {
		t.Fatalf("%+v", o)
	}
	if err := b.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	if files := b.git("ls-tree", "-r", "--name-only", "HEAD"); files != ".gitignore\na.txt" {
		t.Errorf("committed %q", files)
	}
	if err := b.Prepare(ctx); err != nil || b.git("rev-list", "--count", "HEAD") != "1" {
		t.Errorf("a second click: %v", err)
	}
	if f := b.Functions(ctx)[1]; !f.Ready || f.Prepare != nil {
		t.Errorf("%+v", f)
	}
	if run := b.build("Say hello"); run.State != RunFinished {
		t.Errorf("%+v", run)
	}

	// An empty folder, and a repository that has no commit yet.
	for _, name := range []string{"empty", "begun"} {
		open(name)
		if name == "begun" {
			b.git("init", "-q")
		}
		if err := b.Prepare(ctx); err != nil || !b.Functions(ctx)[1].Ready {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Another repository inside would reach no worker.
	folder = open("outer")
	inner := open("outer/inner")
	b.git("init", "-q")
	b.git("commit", "-q", "--allow-empty", "-m", "first")
	b.needs.Folder, b.repo = folder, folder
	if err := b.Prepare(ctx); err == nil || !strings.Contains(err.Error(), filepath.Base(inner)) {
		t.Errorf("%v", err)
	}
	if b.git("rev-list", "--all") != "" {
		t.Error("something was committed")
	}

	// Neither the home folder nor a broken repository.
	b.needs.Folder = os.Getenv("HOME")
	if offer() != nil || b.Prepare(ctx) == nil {
		t.Error("offered for the home folder")
	}
	put(t, open("broken"), ".git", "gitdir: /nowhere\n")
	if offer() != nil || b.Prepare(ctx) == nil {
		t.Error("offered for a broken repository")
	}
}
