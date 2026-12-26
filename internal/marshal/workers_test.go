package marshal

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// The work of a worker, begun in one window and seen in the other. Only the engines are
// played.

// builder asks before it does a task, and its reviewer waits until it is let go on.
type builder struct {
	planning
	look chan struct{}
}

func (b builder) Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event {
	switch {
	case strings.Contains(m.Text, "Ask first"):
		m.Text += " ask" // see playedEngine
	case strings.HasPrefix(m.Text, "You review"):
		out := make(chan engines.Event)
		go func() {
			defer close(out)
			b.begun <- struct{}{}
			select {
			case <-b.look:
				out <- engines.Event{Kind: engines.KindText, Text: "NO FINDINGS"}
				out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: "Claude Code", Model: "Opus"}}
			case <-b.ends:
				out <- engines.Event{Kind: engines.KindFailed, Failed: engines.Failed{Text: "Stopped.", Stopped: true}}
			}
		}()
		return out
	}
	return b.planning.Send(ctx, s, m)
}

func beginBuilder(t *testing.T, folder, state string) (*root, builder) {
	t.Helper()
	alone(t)
	return startBuilder(t, folder, state)
}

// beginBuilderAgain is the next start in a repository. It goes on with what the last one had
// begun, so Git is there before it starts.
func beginBuilderAgain(t *testing.T, git, folder, state string) (*root, builder) {
	t.Helper()
	alone(t)
	onlyGit(t, git)
	return startBuilder(t, folder, state)
}

func startBuilder(t *testing.T, folder, state string) (*root, builder) {
	t.Helper()
	e := builder{planning{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 99), opened: make(chan engines.Order, 99), answers: make(chan string)},
		make(chan struct{}, 9), true, make(chan struct{}, 9)}, make(chan struct{}, 9)}
	return beginWith(t, e, folder, state), e
}

// Work that was begun in the terminal window stands on the page while it runs, its question
// is answered there, and the page's own work comes once.
func TestTerminalWorkIsOnThePage(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, _ := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	over := make(chan terminal.Event, 1)
	go func() {
		var last terminal.Event
		for last = range r.needsOfTerminal(nil).Work.Build(context.Background(), terminal.Task{Title: "Greet", Do: "Ask first"}, terminal.Choice{}) {
		}
		over <- last
	}()
	job, question := p.workAsks("Greet")
	p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "y"})
	if last := next(t, over); last.Kind != terminal.Finished || last.Stopped {
		t.Fatalf("not built: %+v", last)
	}

	p.do("work", "build", map[string]any{"text": "Ask first, then begin"})
	job, question = p.workAsks("Ask first, then begin")
	for _, j := range r.needsOfWeb().Work.Jobs() {
		if j.Chat {
			t.Fatalf("the page would follow its own work twice: %+v", j)
		}
	}
	for _, j := range r.needsOfTerminal(nil).Work.Jobs() {
		if j.With.EngineID != "claude" || j.Mode.ID != "asks" {
			t.Fatalf("the terminal window does not know who works: %+v", j)
		}
	}
	p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "y"})
	soonTrue(t, "the end of its own work", func() bool { return len(r.work.Jobs()) == 0 })
}

// workAsks waits for the question of a job with that title on the page.
func (p *page) workAsks(title string) (job, question string) {
	p.t.Helper()
	p.until("the question of "+title, func(f frame) bool {
		var d struct {
			Places struct {
				Work struct {
					Jobs []struct {
						ID, Title string
						Question  *struct{ ID, Text string }
					}
				}
			}
		}
		_ = json.Unmarshal([]byte(f.raw), &d)
		for _, j := range d.Places.Work.Jobs {
			if j.Title == title && j.Question != nil && j.Question.Text == "Change it?" {
				job, question = j.ID, j.Question.ID
			}
		}
		return question != ""
	})
	return job, question
}

// The page shows under a worker's step which lines it changed.
func TestWhatAStepChangedIsOnThePage(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, p := playedIn(t, filepath.Join(t.TempDir(), "walk.play"), folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	p.do("work", "build", map[string]any{"text": "Write one page", "mode": "worker"})
	p.until("the changed lines", func(f frame) bool {
		var d struct {
			Places struct {
				Work struct {
					Jobs []struct {
						Steps []struct{ Title, Change string }
					}
				}
			}
		}
		_ = json.Unmarshal([]byte(f.raw), &d)
		for _, j := range d.Places.Work.Jobs {
			for _, s := range j.Steps {
				if strings.Contains(s.Change, "It was written by the played engine.") {
					return true
				}
			}
		}
		return false
	})
}

// saveTasks writes the task list anew over the one that the window has just read.
func saveTasks(c terminal.Work, text string) ([]terminal.Task, error) {
	_, revision, err := c.TasksText()
	if err != nil {
		return nil, err
	}
	return c.SaveTasks(text, revision)
}
