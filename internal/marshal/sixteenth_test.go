package marshal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/work"
)

// Work that is ordered in the chat runs as its conversation does. The played engine orders it
// through the real tools, which run inside this process.

// piped is one of Marshal's own tool servers without a program.
type piped struct {
	in  *io.PipeWriter
	out *io.PipeReader
}

func (p piped) Input() io.WriteCloser { return p.in }
func (p piped) Output() io.ReadCloser { return p.out }
func (p piped) Stop() error           { _ = p.in.Close(); return p.out.Close() }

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

// card is the question of a job on the page.
func (p *page) card() (job, question, text string) {
	p.t.Helper()
	p.until("the card", func(f frame) bool {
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
		_ = json.Unmarshal([]byte(f.raw), &d)
		for _, j := range d.Places.Work.Jobs {
			if j.Question != nil {
				job, question, text = j.ID, j.Question.ID, j.Question.Text
			}
		}
		return job != ""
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
		f = p.until("the reply", ended(2+i))
		names(f, "Played · Played Small · Ask first")
		p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": c.choice})
		if c.choice == "no" {
			p.until("that it was not started", rawHas("You said No, so this worker was not started."))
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
