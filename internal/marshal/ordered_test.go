package marshal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// Work that is ordered in the chat or in a form runs as its conversation or its form says.
// The played engine orders it through the real tools, which run inside this process.

// piped is one of Marshal's own tool servers without a program.
type piped struct {
	in  *io.PipeWriter
	out *io.PipeReader
}

func (p piped) Input() io.WriteCloser { return p.in }

func (p piped) Output() io.ReadCloser { return p.out }

func (p piped) Stop() error { _ = p.in.Close(); return p.out.Close() }

func serveHere(program string, args []string, _ string, _ []string) (engines.Process, error) {
	if self, _ := os.Executable(); program != self {
		return nil, errors.New("nothing may start here: " + program)
	}
	in, toIt := io.Pipe()
	fromIt, out := io.Pipe()
	go func() {
		_, err := serveTools(args, in, out)
		_ = out.CloseWithError(err)
	}()
	return piped{toIt, fromIt}, nil
}

// openings are the real engines, and what was opened with them.
type openings struct {
	*engines.Head
	mu  sync.Mutex
	all []engines.Order
}

func (o *openings) OpenTelling(ctx context.Context, order engines.Order, say func(string)) (engines.Session, *engines.Failure) {
	o.mu.Lock()
	o.all = append(o.all, order)
	o.mu.Unlock()
	return o.Head.OpenTelling(ctx, order, say)
}

// workers are the sessions that were opened outside the user's folder.
func (o *openings) workers(folder string) (all []engines.Order) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, one := range o.all {
		if one.Folder != folder {
			all = append(all, one)
		}
	}
	return all
}

// card is the question of a job on the page that is still open. A question that the terminal has
// answered stood on the page too, and can be in a frame that nobody has read yet.
func (p *page) card() (job, question, text string) {
	p.t.Helper()
	asked := func(raw string) (job, question, text string) {
		var d struct {
			Places struct {
				Work struct {
					Jobs []struct {
						ID       string
						Question *struct{ ID, Text string }
					}
				}
			}
		}
		_ = json.Unmarshal([]byte(raw), &d)
		for _, j := range d.Places.Work.Jobs {
			if j.Question != nil {
				job, question, text = j.ID, j.Question.ID, j.Question.Text
			}
		}
		return job, question, text
	}
	p.until("the card", func(f frame) bool {
		if job, question, text = asked(f.raw); job == "" {
			return false
		}
		_, now, _ := asked(p.get("/api/board"))
		return now == question
	})
	return job, question, text
}

func TestWorkerRunsAsItsConversation(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	alone(t)
	t.Setenv("MARSHAL_PLAYED_ENGINE", walk(t, "# What the user can say.\n", `# What the user can say.

when: builder
  call: marshal-work work_build
    order: Write one page
  say: The tools answered: {result}
`))
	e := &openings{Head: engines.New()}
	e.StartWith(serveHere)
	r := beginWith(t, e, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	r.beside.Go(r.openEarly) // so that the first conversation was opened without a model
	p := visit(t, r)
	p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	p.do("settings", "reload", map[string]any{}) // as the page does when Settings opens
	f := p.until("its modes in Settings", func(f frame) bool { return f.has("permissions", "Full access") })
	// Workers and new conversations begin in a mode that asks nothing, as Settings has it.
	p.do("settings", "set", map[string]any{"id": "permissions", "option": f.option(t, "permissions", "Full access")})
	f = p.until("the mode of Settings", func(f frame) bool { return f.Conversation.Facts.Mode.Current == "free" })

	worker := func(n int) engines.Order {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if all := e.workers(r.opened.Folder); len(all) == n {
				return all[n-1]
			}
		}
		t.Fatalf("not %d workers: %+v", n, e.workers(r.opened.Folder))
		return engines.Order{}
	}
	names := func(f frame, who string) {
		t.Helper()
		if want := "Start a worker (" + who + "): Write one page"; !strings.Contains(f.raw, want) {
			t.Fatalf("the conversation does not say %q: %+v", want, f.Thread.Turns)
		}
	}

	// It asks nothing, and nobody chose its model: no card comes.
	had := len(e.workers(r.opened.Folder)) // the lists of models
	p.say(f, "builder")
	f = p.until("the first order", ended(1))
	names(f, "Played · Played Large · high effort · Full access")
	if o := worker(had + 1); o.Engine != "played" || o.Model != "large" || o.Effort != "high" || o.Mode != "free" {
		t.Fatalf("not as the conversation: %+v", o)
	}

	// Another model, in the mode that asks: a card comes first, and nothing is there before it
	// is answered.
	f = p.pickModel(f, "small")
	p.pickMode(f, "careful")
	f = p.until("the chosen mode", func(f frame) bool { return f.Conversation.Facts.Mode.Current == "careful" })
	for i, c := range []struct {
		choice string
		opens  int
	}{{"no", had + 1}, {"yes", had + 2}} {
		p.say(f, "builder")
		job, question, text := p.card()
		if !strings.Contains(text, "Write one page") || !strings.Contains(text, "Who does it: Played · Played Small · Ask first") {
			t.Fatalf("the card says %q", text)
		}
		if all := e.workers(r.opened.Folder); len(all) != had+1 {
			t.Fatalf("a worker was opened before the answer: %+v", all)
		}
		f = p.shows("the reply", ended(2+i))
		names(f, "Played · Played Small · Ask first")
		p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": c.choice})
		if c.choice == "no" {
			p.until("that it was not started", rawHas("You chose Not now, so this worker was not started."))
		}
		if o := worker(c.opens); c.choice == "yes" && (o.Engine != "played" || o.Model != "small" || o.Effort != "" || o.Mode != "careful") {
			t.Fatalf("not as the conversation: %+v", o)
		}
	}
	runs, err := r.work.Runs()
	if err != nil || len(runs) != 3 || slices.ContainsFunc(runs, func(k work.Run) bool { return k.State == work.Running && k.Branch == "" }) {
		t.Fatalf("not three pieces of work: %+v %v", runs, err)
	}
}

// A build that is ordered on the page runs in the mode of Settings for its engine, whatever
// the conversation stands on, and the page has the modes for its form. One that is chosen
// there is the one it runs in.
func TestOrderedBuildHasTheModeOfItsForm(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, e := begin(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, f := startPage(t, r)
	p.say(f, "Begin") // in "asks", as the engine does by itself; Settings change after it
	f = p.until("the reply", ended(1))
	if o := next(t, e.opened); o.Mode != "asks" && o.Mode != "" || f.Conversation.Facts.Mode.Current != "asks" {
		t.Fatalf("the conversation began in %q, the page has %q", o.Mode, f.Conversation.Facts.Mode.Current)
	}
	p.do("settings", "set", map[string]any{"id": "permissions", "option": f.option(t, "permissions", "Edits")})

	type shown struct {
		Places struct {
			Work struct {
				Modes map[string]struct {
					Now     string
					Options []struct{ ID, Name string }
				}
				Jobs []struct{ Run, Mode string }
				Runs []struct{ ID, Mode string }
			}
		}
	}
	read := func(f frame) (s shown) {
		_ = json.Unmarshal([]byte(f.raw), &s)
		return s
	}
	f = p.until("the mode of Settings in the form", func(f frame) bool { return read(f).Places.Work.Modes["claude"].Now == "edits" })
	if list := read(f).Places.Work.Modes["claude"].Options; len(list) != 3 || list[2].Name != "Plans" {
		t.Errorf("not the modes of the engine: %+v", list)
	}
	if f.Conversation.Facts.Mode.Current != "asks" {
		t.Error("the conversation has changed its mode")
	}
	for i, one := range []struct{ chosen, id, name string }{{"", "edits", "Edits"}, {"plans", "plans", "Plans"}} {
		p.do("work", "build", map[string]any{"text": "Make it", "engine": "claude", "mode": one.chosen})
		if o := next(t, e.opened); o.Mode != one.id || o.Folder == folder {
			t.Errorf("with %q chosen the worker is opened in %q", one.chosen, o.Mode)
		}
		p.until("the run with its mode", func(f frame) bool {
			runs := read(f).Places.Work.Runs
			return len(runs) == i+1 && slices.ContainsFunc(runs, func(k struct{ ID, Mode string }) bool { return k.Mode == one.name })
		})
		soonTrue(t, "its end", func() bool { return len(r.work.Jobs()) == 0 })
	}
}

// orders opens Marshal in a repository with the played engine, which can order a worker.
func orders(t *testing.T) (*root, *openings) {
	t.Helper()
	git, folder := gitHere(t), t.TempDir()
	alone(t)
	t.Setenv("MARSHAL_PLAYED_ENGINE", walk(t, "# What the user can say.\n", `# What the user can say.

when: builder
  call: marshal-work work_build
    order: Write one page
  say: The tools answered: {result}
`))
	e := &openings{Head: engines.New()}
	e.StartWith(serveHere)
	r := beginWith(t, e, folder, t.TempDir())
	repository(t, git, folder)
	r.beside.Go(r.openEarly) // as in root.show
	return r, e
}

// patience is how long a test waits for what must come. It does not measure how fast the program
// is: on a computer whose disk is busy with other work, half a minute was too short.
const patience = 150 * time.Second

func soonTrue(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(patience); !is(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never came: %s", what)
		}
	}
}

// A worker that is ordered from the terminal has the effort that its screen shows for the
// chosen model, though the engine was opened with another model and its effort: when the
// window names it, and when a message comes without one.
func TestWorkerHasTheEffortOfTheScreen(t *testing.T) {
	for _, named := range []string{"medium", ""} {
		t.Run("named "+named, func(t *testing.T) {
			r, e := orders(t)
			defer r.close()
			window := r.needsOfTerminal(nil)
			shown := ""
			soonTrue(t, "the efforts in the terminal", func() bool {
				all, _, err := window.Engines(t.Context())
				if err != nil || len(all) != 1 || all[0].Coming {
					return false
				}
				for _, m := range all[0].Models {
					if m.ID == "middle" {
						shown = m.UsualEffort
					}
				}
				return shown != ""
			})
			if shown != "medium" {
				t.Fatalf("the screen shows %q", shown)
			}
			soonTrue(t, "the engine that waits", func() bool { return len(e.chats(r.opened.Folder)) > 0 })
			had := len(e.workers(r.opened.Folder))
			conversation, steps := "", ""
			for ev := range window.Send(t.Context(), terminal.Message{Text: "builder", Engine: "played", Model: "middle", Effort: named, Permission: "free"}) {
				conversation, steps = ev.Conversation, steps+ev.Title+"\n"
				if ev.Kind == terminal.Failed {
					t.Fatal(ev.Text)
				}
			}
			soonTrue(t, "the worker", func() bool { return len(e.workers(r.opened.Folder)) > had })
			if o := e.workers(r.opened.Folder)[had]; o.Model != "middle" || o.Effort != "medium" || o.Mode != "free" {
				t.Errorf("the worker runs with %+v", o)
			}
			if want := "Start a worker (Played · Played Middle · medium effort · Full access)"; !strings.Contains(steps, want) {
				t.Errorf("the conversation does not say %q: %s", want, steps)
			}
			if now, known := r.conversationForWork(conversation); !known || now.Engine.Effort != "medium" {
				t.Errorf("the conversation itself runs with %+v", now)
			}
			if past, err := window.OpenConversation(t.Context(), conversation); err != nil || past[0].Choice.Effort != "medium" {
				t.Errorf("kept as %+v %v", past, err)
			}
		})
	}
}

// cardShown is one of the things that wait, as the conversation shows it beside itself.
type cardShown struct {
	Place, ID, Job, Question, Text string
	Blocks                         bool
	Choices                        []struct{ ID, Label string }
}

func (f frame) cards() []cardShown {
	var d struct{ Waits []cardShown }
	_ = json.Unmarshal([]byte(f.raw), &d)
	return slices.DeleteFunc(d.Waits, func(c cardShown) bool { return len(c.Choices) == 0 })
}

// On the card of a worker the user can choose who does the work: the click takes that with it.
func TestStartCardTakesAnotherModel(t *testing.T) {
	r, e := orders(t)
	defer r.close()
	p := visit(t, r)
	f := p.until("the played engine", func(f frame) bool { return usesModel("large")(f) && f.Conversation.Facts.Mode.Current == "careful" })
	had := len(e.workers(r.opened.Folder))
	p.say(f, "builder")
	job, question, _ := p.card()
	p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "yes", "engine": "played", "model": "middle", "effort": "low", "mode": "free"})
	soonTrue(t, "the worker", func() bool { return len(e.workers(r.opened.Folder)) > had })
	if o := e.workers(r.opened.Folder)[had]; o.Engine != "played" || o.Model != "middle" || o.Effort != "low" || o.Mode != "free" {
		t.Fatalf("not as it was chosen on the card: %+v", o)
	}
}

// A worker that was ordered in the chat is allowed or refused there with one click: the card
// has all that the click needs. Before it no window says that the worker builds.
func TestWorkerIsAnsweredInTheConversation(t *testing.T) {
	r, e := orders(t)
	defer r.close()
	window := r.needsOfTerminal(nil)
	p := visit(t, r)
	f := p.until("the played engine", func(f frame) bool { return usesModel("large")(f) && f.Conversation.Facts.Mode.Current == "careful" })
	soonTrue(t, "the models", func() bool {
		all, _, err := window.Engines(t.Context())
		return err == nil && len(all) == 1 && !all[0].Coming
	})
	had := len(e.workers(r.opened.Folder))
	for i, c := range []struct {
		label  string
		opened int
	}{{"Not now", 0}, {"Start", 1}} {
		p.say(f, "builder")
		f = p.until("the card and the end of the reply", func(f frame) bool { return len(f.cards()) == 1 && ended(i+1)(f) })
		card := f.cards()[0]
		if card.Place != "tasks" || !card.Blocks || !strings.Contains(card.Text, "Who does it: Played · Played Large · high effort · Ask first.") || !strings.Contains(card.Text, "Write one page") {
			t.Fatalf("the card says %+v", card)
		}
		job := p.job(card.Job)
		if job.Waits == "" {
			t.Errorf("Tasks says that it builds: %+v", job)
		}
		runs, err := window.Work.Runs()
		if err != nil || !slices.ContainsFunc(runs, func(k terminal.Run) bool { return k.ID == card.ID && k.Asks }) {
			t.Errorf("the terminal says that it builds: %+v %v", runs, err)
		}
		if n := len(e.workers(r.opened.Folder)) - had; n != 0 {
			t.Fatalf("%d workers before the answer", n)
		}
		at := slices.IndexFunc(card.Choices, func(o struct{ ID, Label string }) bool { return o.Label == c.label })
		if at < 0 {
			t.Fatalf("the card has no %q: %+v", c.label, card.Choices)
		}
		p.do("work", "answer", map[string]any{"id": card.Job, "question": card.Question, "choice": card.Choices[at].ID})
		if c.opened > 0 {
			soonTrue(t, "the worker", func() bool { return len(e.workers(r.opened.Folder)) == had+1 })
		}
		// Both in one wait: a frame comes only when something is new, and one can bring both.
		f = p.until("the card is gone, and after a No that nothing was started", func(f frame) bool {
			return (c.opened > 0 || rawHas("You chose Not now, so this worker was not started.")(f)) &&
				!slices.ContainsFunc(f.cards(), func(o cardShown) bool { return o.Question == card.Question && o.Job == card.Job })
		})
		runs, _ = window.Work.Runs()
		if slices.ContainsFunc(runs, func(k terminal.Run) bool { return k.ID == card.ID && k.Asks }) {
			t.Errorf("it still waits for a yes: %+v", runs)
		}
	}
	if n := len(e.workers(r.opened.Folder)) - had; n != 1 {
		t.Errorf("%d workers after one No and one Yes", n)
	}
}

type jobShown struct{ ID, Waits string }

// job is a piece of work as Tasks shows it.
func (p *page) job(id string) (job jobShown) {
	p.t.Helper()
	var d struct {
		Places struct{ Work struct{ Jobs []jobShown } }
	}
	raw := p.get("/api/board")
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		p.t.Fatal(err)
	}
	for _, j := range d.Places.Work.Jobs {
		if j.ID == id {
			return j
		}
	}
	p.t.Fatalf("Tasks has no job %q: %+v", id, d.Places.Work.Jobs)
	return job
}
