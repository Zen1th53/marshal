package marshal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the first run with a real Claude Code found, seen from the Web page. Only the
// engines are played.

// planning is the played engine with two models. It asks a yes to a plan after "plan",
// and goes on until it is ended after "for ever" and at every task.
type planning struct {
	*playedEngine
	begun  chan struct{}
	choice bool // it has models to choose from
	ends   chan struct{}
}

func (e planning) Cancel(engines.Session) { e.ends <- struct{}{} }

const planShown = "# Greet\n\n## Steps\n1. Write it."

func (e planning) ModelsOf(ctx context.Context, engine, account string) (engines.Models, *engines.Failure) {
	all, failure := e.playedEngine.ModelsOf(ctx, engine, account)
	if failure == nil {
		all.Read = true
		all.List = append(all.List, engines.Model{ID: "haiku", Name: "Haiku"})
		if !e.choice {
			all.Usual, all.List = "", nil
		}
	}
	return all, failure
}

func (e planning) Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event {
	plans, stays := strings.HasSuffix(m.Text, "plan"), strings.HasSuffix(m.Text, "for ever") || strings.Contains(m.Text, "Stay at it")
	if !plans && !stays {
		return e.playedEngine.Send(ctx, s, m)
	}
	out := make(chan engines.Event)
	go func() {
		defer close(out)
		if plans {
			out <- engines.Event{Kind: engines.KindQuestion, Question: engines.Question{ID: "q", Plan: planShown,
				Text: "Claude Code wants to go on with this plan:\nGreet\n\nSteps\n1. Write it.", Choices: []engines.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
			<-e.answers
			out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: "Claude Code", Model: "Opus"}}
			return
		}
		out <- engines.Event{Kind: engines.KindText, Text: "I begin."}
		e.begun <- struct{}{}
		select {
		case <-e.ends:
		case <-ctx.Done():
		}
		out <- engines.Event{Kind: engines.KindFailed, Failed: engines.Failed{Text: "Stopped.", Stopped: true}}
	}()
	return out
}

func beginPlanning(t *testing.T, folder, state string) (*root, planning) {
	t.Helper()
	alone(t)
	e := planning{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}, make(chan struct{}, 9), true, make(chan struct{}, 9)}
	return beginWith(t, e, folder, state), e
}

func (p *page) pickModel(f frame, model string) frame {
	p.t.Helper()
	p.post("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "request": "model" + model, "action": "model", "provider": f.Marshal.Provider, "value": model})
	return p.until("the chosen model", func(f frame) bool { return f.Conversation.Facts.Model.Current == model })
}

// A plan that the engine wants a yes to comes to both windows as it was written, and the
// page counts from when it was asked.
func TestPlanComesAsItWasWritten(t *testing.T) {
	r, _ := beginPlanning(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Make a plan")
	const shown = `"plan":"# Greet\n\n## Steps\n1. Write it."`
	f = p.until("the plan", func(f frame) bool { return asks(f) && rawHas(shown)(f) })
	all, err := r.conversation.Conversations()
	if err != nil || len(all) != 1 {
		t.Fatalf("not one conversation: %+v %v", all, err)
	}
	events, runs := r.conversation.Follow(t.Context(), all[0].ID)
	if !runs {
		t.Fatal("no reply runs")
	}
	var asked time.Time
	for e := range events {
		if asked = e.Question.At; !asked.IsZero() {
			break
		}
	}
	_, since, _ := strings.Cut(f.raw, `"since":"`)
	since, _, _ = strings.Cut(since, `"`)
	if at, err := time.Parse(time.RFC3339Nano, since); err != nil || asked.Sub(at).Abs() > time.Microsecond {
		t.Fatalf("asked at %v, and the page counts from %q", asked, since)
	}
	p.decide(f, "Approve", "")
	p.until("the end", ended(1))
	past, err := r.needsOfTerminal(nil).OpenConversation(t.Context(), all[0].ID)
	if err != nil || !slices.ContainsFunc(past, func(b terminal.Past) bool {
		return slices.ContainsFunc(b.Pieces, func(k terminal.PastPiece) bool { return k.Question != nil && k.Question.Plan == planShown })
	}) {
		t.Fatalf("not in the terminal window: %+v %v", past, err)
	}
}

// A reply that ended with Marshal is not called stopped by the user in the journal.
func TestEndOfMarshalIsNoStop(t *testing.T) {
	r, e := beginPlanning(t, t.TempDir(), t.TempDir())
	p, f := startPage(t, r)
	p.say(f, "Go on for ever")
	next(t, e.begun)
	r.close()
	lines, err := r.opened.LastLines(9)
	if err != nil || !slices.ContainsFunc(lines, func(l project.Line) bool { return strings.HasSuffix(l.Text, "because Marshal was closed.") }) {
		t.Fatalf("not in the journal: %+v %v", lines, err)
	}
}

// Nor on the page when Marshal was killed, also after the user has decided about the message.
func TestKilledIsNoStop(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	killed, e := beginPlanning(t, folder, state)
	defer killed.close()
	p, f := startPage(t, killed)
	p.say(f, "Go on for ever")
	next(t, e.begun)

	// Another one finds what a killed one leaves: a reply that never came to its end. It gets
	// a copy, because the first one still lives here and goes on saving its reply.
	left := t.TempDir()
	if err := os.CopyFS(left, os.DirFS(state)); err != nil {
		t.Fatal(err)
	}
	r, _ := beginPlanning(t, folder, left)
	defer r.close()
	p, f = startPage(t, r)
	id := p.conversation(f, "sessions", "").Sessions[0].ID
	p.conversation(f, "resume", id)
	const ended, stopped = "Marshal was closed before the reply was done", "Stopped by you"
	here := func(f frame) bool { return len(f.Thread.Turns) == 1 && rawHas(ended)(f) } // the first page says it too
	f = p.until("what ended it", here)
	turns, err := r.turns(id)
	if err != nil || len(turns) != 1 || !turns[0].CutOff || strings.Contains(f.raw, stopped) {
		t.Fatalf("not cut off: %+v %v", turns, err)
	}
	news := r.needsOfTerminal(nil).News(t.Context())
	p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "arrived", "message": turns[0].ID, "request": "arrived"})
	for next(t, news).Kind != terminal.Settled { // so its question goes in the terminal too
	}
	p, f = startPage(t, r)
	p.conversation(f, "resume", id)
	f = p.until("the same after the decision", here)
	if turns, _ = r.turns(id); turns[0].CutOff || strings.Contains(f.raw, stopped) {
		t.Fatalf("called stopped by the user, or not decided: %+v", turns)
	}
}

// The page names who draws the map before the press, and that one draws it.
func TestChosenModelDrawsTheMap(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, e := beginPlanning(t, folder, t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	if f = p.pickModel(f, "haiku"); !rawHas(`"draws":{"engine":"claude","model":"haiku"`)(f) {
		t.Fatalf("the page does not name who draws: %s", f.raw)
	}
	next(t, e.opened) // the one that waits for a message on that model
	p.do("map", "create", map[string]any{"words": "Three parts"})
	if o := next(t, e.opened); o.Engine != "claude" || o.Model != "haiku" {
		t.Fatalf("another one draws: %+v", o)
	}
	p.do("map", "stop", map[string]any{})
}

// A copy from before the first message has nothing that says what was used. Opened later it
// goes on with the model and the mode all the same.
func TestEmptyCopyKeepsItsModel(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, e := beginPlanning(t, folder, state)
	p, f := startPage(t, r)
	f = p.pickModel(f, "haiku")
	p.pickMode(f, "edits")
	f = p.until("the mode", func(f frame) bool { return f.Conversation.Facts.Mode.Current == "edits" })
	p.say(f, "The first matter")
	f = p.until("the reply", ended(1))
	// It was opened when the model was chosen, and the message brought the mode.
	if o := next(t, e.opened); o.Model != "haiku" || e.mode.Load() != "edits" || len(e.opened) > 0 {
		t.Fatalf("not as chosen: %+v in %v", o, e.mode.Load())
	}
	first, err := r.needsOfWeb().Conversation.Conversations()
	if err != nil || len(first) != 1 {
		t.Fatalf("not one: %+v %v", first, err)
	}
	p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "copy", "target": f.Conversation.ID, "turn": f.Thread.Turns[0].ID, "request": "copy"})
	f = p.until("the empty copy", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	all, _ := r.needsOfWeb().Conversation.Conversations()
	at := slices.IndexFunc(all, func(s web.Summary) bool { return s.ID != first[0].ID })
	if at < 0 {
		t.Fatalf("no copy: %+v", all)
	}
	r.close()

	r, _ = beginPlanning(t, folder, state)
	defer r.close()
	p, f = startPage(t, r)
	p.conversation(f, "resume", all[at].ID)
	p.until("the copy with its own choice", func(f frame) bool {
		return f.Conversation.Facts.Model.Current == "haiku" && f.Conversation.Facts.Mode.Current == "edits"
	})
}

// An engine that has told its list and has no choice of models is not one that is still asked.
func TestNoChoiceOfModels(t *testing.T) {
	alone(t)
	r := beginWith(t, planning{playedEngine: &playedEngine{Head: engines.New()}}, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	p.until("a list without models", func(f frame) bool {
		_, model, _ := strings.Cut(f.raw, `"model":{"chosenBy"`)
		model, _, _ = strings.Cut(model, "}")
		return f.Marshal.Provider == "claude" && strings.Contains(model, `"options":[]`)
	})
	if e := toWebEngine(offer{}); e.Models != nil {
		t.Fatalf("one that was not asked has a list: %+v", e)
	}
}

// Work that was sent back waits once, in its last version, and the one before counts again
// when the last one is declined. A worker that ended with Marshal was not stopped by the user.
func TestLastVersionWaits(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("there is no git here")
	}
	folder, state := t.TempDir(), t.TempDir()
	r, e := beginPlanning(t, folder, state)
	repository(t, git, folder)
	p, _ := startPage(t, r)
	runs := func() (first, second work.Run) {
		all, err := r.work.Runs() // the newest first
		if err != nil || len(all) != 2 {
			t.Fatalf("not two runs: %+v %v", all, err)
		}
		return all[1], all[0]
	}
	finished := func(n int) func(frame) bool {
		return func(f frame) bool {
			all, _ := r.work.Runs()
			return len(all) == n && !slices.ContainsFunc(all, func(k work.Run) bool { return k.State != work.RunFinished })
		}
	}
	p.do("work", "build", map[string]any{"text": "Make made.txt"})
	p.until("the first version", finished(1))
	all, _ := r.work.Runs()
	p.showsEnded(all[0].ID)
	p.do("work", "goon", map[string]any{"id": all[0].ID, "text": "Make it blue"})
	p.until("the second version", finished(2))
	first, second := runs()
	p.do("work", "reload", map[string]any{})
	p.until("which one is the last", rawHas(`"next":"`+second.ID+`"`))
	p.do("work", "decline", map[string]any{"id": second.ID})
	p.until("the first one again", func(f frame) bool { return !rawHas(`"next":"`+second.ID+`"`)(f) && rawHas(first.ID)(f) })

	p.do("work", "build", map[string]any{"text": "Stay at it"})
	next(t, e.begun)
	r.close()
	r, _ = beginPlanning(t, folder, state)
	defer r.close()
	all, err = r.work.Runs()
	if err != nil || len(all) != 3 || all[0].State == work.Running || !strings.Contains(all[0].Why, "Marshal was closed") {
		t.Fatalf("not ended with Marshal: %+v %v", all, err)
	}
}

// When Marshal is told to end, the work that the terminal window began is not stopped by the
// user, and the journal says so.
func TestToldToEndIsNoStop(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("there is no git here")
	}
	folder := t.TempDir()
	r, _ := beginPlanning(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	ctx, end := context.WithCancel(t.Context())
	defer end()
	window, leave := r.lifeOfWindow(ctx)
	defer leave()
	build := r.needsOfTerminal(nil).Work.Build(window, terminal.Task{Title: "Stay at it", Do: "Stay at it"}, terminal.Choice{})
	var last terminal.Event
	for last = range build {
		if last.Kind == terminal.TextPiece {
			end()
		}
	}
	if !last.Stopped || !last.EndedByMarshal {
		t.Fatalf("not ended by Marshal: %+v", last)
	}
	lines, err := r.opened.LastLines(1)
	if err != nil || len(lines) != 1 || !strings.HasSuffix(lines[0].Text, "because Marshal was closed.") {
		t.Fatalf("not in the journal: %+v %v", lines, err)
	}
}
