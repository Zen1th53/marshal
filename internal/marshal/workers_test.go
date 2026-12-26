package marshal

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the eighth round of the branches offers, and what the run with a real Codex found,
// seen from the Web page. Only the engines are played.

// slow is the played engine with a list of models that comes late.
type slow struct {
	*playedEngine
	may  chan struct{} // closed when the list may come
	asks *atomic.Int32
}

func (s slow) ModelsOf(ctx context.Context, engine, account string) (engines.Models, *engines.Failure) {
	if engine == "claude" {
		s.asks.Add(1)
		select {
		case <-s.may:
		case <-ctx.Done():
			return engines.Models{}, &engines.Failure{Text: "It did not answer."}
		}
	}
	return s.playedEngine.ModelsOf(ctx, engine, account)
}

// The page says that an engine is still asked, and its models come by themselves.
func TestModelsComeLate(t *testing.T) {
	alone(t)
	e := slow{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}, make(chan struct{}), new(atomic.Int32)}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	f := p.until("that it is asked", rawHas("It is being asked."))
	if f.Marshal.Provider != "claude" || f.Conversation.Facts.Model.Current == "opus" {
		t.Fatalf("not an engine without models: %s", f.raw)
	}
	close(e.may)
	p.until("its models", func(f frame) bool {
		return f.Conversation.Facts.Model.Current == "opus" && !strings.Contains(f.raw, "It is being asked.")
	})
}

// An answer of the engines that came between two looks of a window is not lost.
func TestLateAnswerIsKept(t *testing.T) {
	alone(t)
	e := slow{&playedEngine{Head: engines.New()}, make(chan struct{}), new(atomic.Int32)}
	whole := beginWith(t, e, t.TempDir(), t.TempDir())
	defer whole.close()
	// The page of a whole Marshal asks beside the test, so this one has no page and counts alone.
	h := *whole.heads
	e.asks = new(atomic.Int32)
	h.engines = e
	r := &root{heads: &h, opened: whole.opened, life: t.Context()}
	if all, coming, err := r.offersSoon(t.Context()); err != nil || !coming || len(all) != 1 || all[0].models.Read {
		t.Fatalf("not one that is asked: %+v %v %v", all, coming, err)
	}
	r.asked.mu.Lock()
	done := r.asked.done
	r.asked.mu.Unlock()
	close(e.may)
	<-done
	if all, coming, err := r.offersSoon(t.Context()); err != nil || coming || len(all) != 1 || all[0].models.Usual != "opus" {
		t.Fatalf("the answer is lost: %+v %v %v", all, coming, err)
	}
	if n := e.asks.Load(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
}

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
	e := builder{planning{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 99), opened: make(chan engines.Order, 99), answers: make(chan string)},
		make(chan struct{}, 9), true, make(chan struct{}, 9)}, make(chan struct{}, 9)}
	return beginWith(t, e, folder, state), e
}

func gitHere(t *testing.T) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("there is no git here")
	}
	return git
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
	p.until("the end of its own work", func(frame) bool { return len(r.work.Jobs()) == 0 })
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

// showsEnded waits until the page itself shows that this work has ended, and nothing of it
// runs there any more. Only then has a user the button to send it back; the work branch
// knows of the end a moment earlier.
func (p *page) showsEnded(run string) {
	p.t.Helper()
	p.do("work", "reload", map[string]any{})
	p.until("the ended work on the page", func(f frame) bool {
		var d struct {
			Places struct {
				Work struct {
					Jobs []struct{ Run, State string }
					Runs []struct{ ID, State string }
				}
			}
		}
		_ = json.Unmarshal([]byte(f.raw), &d)
		for _, j := range d.Places.Work.Jobs {
			if j.Run == run && j.State == "running" {
				return false
			}
		}
		for _, k := range d.Places.Work.Runs {
			if k.ID == run {
				return k.State != web.RunRunning
			}
		}
		return false
	})
}

// Work that is sent back goes to the model that did it, by its ID, although the page
// knows it by its name.
func TestSentBackToItsModel(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, e := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	order := func() engines.Order { // of a worker; other sessions name no model
		t.Helper()
		for {
			if o := next(t, e.opened); o.Model != "" {
				return o
			}
		}
	}
	for _, with := range []map[string]any{{"engine": "claude", "model": "opus"}, {"engine": "claude", "model": "haiku"}} {
		with["text"] = "Greet with " + with["model"].(string)
		p.do("work", "build", with)
		if o := order(); o.Model != with["model"] {
			t.Fatalf("built with %q", o.Model)
		}
		var run string
		p.until("the finished work", func(frame) bool {
			all, _ := r.work.Runs()
			run = all[0].ID
			return len(r.work.Jobs()) == 0 && all[0].State != work.Running && all[0].Model == "Opus"
		})
		p.showsEnded(run)
		p.do("work", "goon", map[string]any{"id": run, "text": "Greet louder"})
		if o := order(); o.Model != with["model"] {
			t.Fatalf("sent back to %q instead of %q", o.Model, with["model"])
		}
		p.until("the end", func(frame) bool { return len(r.work.Jobs()) == 0 })
	}
}

// Work that was begun without a choice, in the terminal or on the page, is sent back to the
// engine that did it.
func TestSentBackWithoutAChoice(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, e := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	for i, begin := range []func(){
		func() {
			for range r.needsOfTerminal(nil).Work.Build(t.Context(), terminal.Task{Title: "Greet", Do: "Greet"}, terminal.Choice{}) {
			}
		},
		func() { p.do("work", "build", map[string]any{"text": "Greet again"}) },
	} {
		done := func(runs int) (first work.Run) {
			p.until("finished work", func(frame) bool {
				running := len(r.work.Jobs()) != 0 // before the runs: a worker can end in between
				all, _ := r.work.Runs()
				if len(all) != runs || running {
					return false
				}
				first = all[0]
				return true
			})
			if first.State != work.RunFinished {
				t.Fatalf("not finished: %+v", first)
			}
			return first
		}
		begin()
		before := done(2*i + 1)
		p.showsEnded(before.ID)
		for len(e.opened) > 0 {
			<-e.opened
		}
		p.do("work", "goon", map[string]any{"id": before.ID, "text": "Greet louder"})
		after := done(2*i + 2)
		if o := next(t, e.opened); o.Engine != "claude" || after.Ordered != before.Ordered || after.Model != "Opus" {
			t.Fatalf("sent back as %+v, %+v instead of %+v", o, after.Ordered, before.Ordered)
		}
	}
}

// An old conversation says the permission mode it is in, also in a copy, and goes on in it.
// The one that the settings have is for a new conversation.
func TestOldConversationKeepsItsMode(t *testing.T) {
	r, e := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	needs := r.needsOfTerminal(nil)
	send := func(m terminal.Message) {
		t.Helper()
		var last terminal.Event
		for last = range needs.Send(t.Context(), m) {
		}
		if last.Kind != terminal.Finished {
			t.Fatalf("not answered: %+v", last)
		}
	}
	send(terminal.Message{Text: "Go on"})
	all, _ := r.conversation.Conversations()
	id := all[0].ID
	if c, _ := r.conversation.Open(id); c.GoesOn.PermissionMode != "" {
		t.Fatalf("not one without a mode: %+v", c.GoesOn)
	}
	p, f := startPage(t, r)
	p.do("settings", "set", map[string]any{"id": "permissions", "option": f.option(t, "permissions", "Plans")})
	if usual, _ := r.startMode("claude"); usual != "plans" {
		t.Fatalf("the settings have %q", usual)
	}
	past, err := needs.OpenConversation(t.Context(), id)
	if err != nil || past[0].Choice.Permission != "asks" {
		t.Fatalf("it says %+v %v", past, err)
	}
	copied, err := needs.CopyConversation(t.Context(), id, "")
	if err != nil || copied.GoesOn.Permission != "asks" {
		t.Fatalf("the copy says %+v %v", copied, err)
	}
	for _, in := range []string{id, copied.ID} { // as the window sends it
		send(terminal.Message{Conversation: in, Text: "Go on", Engine: "claude", Permission: past[0].Choice.Permission})
		if now := e.mode.Load(); now != "asks" {
			t.Fatalf("the engine works in %v", now)
		}
	}
	// When the mode could not be found out, the next message begins as a new one does.
	if c := r.toTerminalPast(conversation.Turn{Engine: "claude", ModeUnknown: true})[0].Choice; c.Permission != "" {
		t.Fatalf("a mode that nobody knows: %+v", c)
	}
}

// Stop on the page ends a reply that was sent from the terminal window and writes already.
func TestPageStopsAReplyOfTheTerminal(t *testing.T) {
	r, e := beginPlanning(t, t.TempDir(), t.TempDir())
	defer r.close()
	needs := r.needsOfTerminal(nil)
	p, f := startPage(t, r)
	p.say(f, "Begin")
	f = p.until("the first reply", ended(1))
	all, _ := r.conversation.Conversations()
	over := make(chan terminal.Event, 1)
	go func() {
		var last terminal.Event
		for last = range needs.Send(context.Background(), terminal.Message{Conversation: all[0].ID, Text: "Go on for ever"}) {
		}
		over <- last
	}()
	next(t, e.begun)
	f = p.until("its text on the page", func(f frame) bool {
		return len(f.Thread.Turns) == 2 && f.Thread.Turns[1].State == "streaming" && strings.Contains(f.raw, "I begin.")
	})
	p.post("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "stop", "turn": f.Thread.Turns[1].ID, "request": "stop"})
	if last := next(t, over); !last.Stopped {
		t.Fatalf("not stopped: %+v", last)
	}
	p.until("the end on the page", func(f frame) bool { return len(f.Thread.Turns) == 2 && f.Thread.Turns[1].State != "streaming" })
}

// Any folder of the computer is found by presses, also one that Marshal never had open.
func TestFolderIsFoundByPresses(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	above := os.Getenv("HOME")
	for _, name := range []string{"garden", ".hidden"} {
		if err := os.Mkdir(filepath.Join(above, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := startPage(t, r)
	got := p.get("/api/places/install?what=inside") // begins at home
	if !strings.Contains(got, `"garden"`) || strings.Contains(got, ".hidden") {
		t.Fatalf("not what is in the folder: %s", got)
	}
	got = p.get("/api/places/install?what=inside&folder=" + url.QueryEscape(filepath.Join(above, "garden")))
	if !strings.Contains(got, `"done"`) || !strings.Contains(got, filepath.Base(above)) {
		t.Fatalf("not the folder with the way back: %s", got)
	}
}

// A review of the user's own changes is there after a restart, and a review that the end of
// Marshal cut off goes on once by itself.
func TestReviewsOverARestart(t *testing.T) {
	git, folder, state := gitHere(t), t.TempDir(), t.TempDir()
	r, e := beginBuilder(t, folder, state)
	repository(t, git, folder)
	p, _ := startPage(t, r)
	if err := os.WriteFile(filepath.Join(folder, "mine.txt"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	own, err := r.ownSources(t.Context(), "")
	if err != nil || len(own) == 0 {
		t.Fatalf("no changes: %+v %v", own, err)
	}
	e.look <- struct{}{}
	p.do("work", "reviewown", map[string]any{"id": ownID(own[0])})
	next(t, e.begun)
	p.until("the review", func(frame) bool { all, _ := r.work.ReviewsOfChanges(); return len(all) == 1 })

	p.do("work", "build", map[string]any{"text": "Make made.txt"})
	p.until("the work", func(frame) bool {
		all, _ := r.work.Runs()
		return len(all) == 1 && all[0].State == work.RunFinished
	})
	all, _ := r.work.Runs()
	p.do("work", "reload", map[string]any{})
	p.until("the work on the page", rawHas(all[0].ID))
	p.do("work", "review", map[string]any{"id": all[0].ID})
	next(t, e.begun)
	r.close()

	r, e = beginBuilder(t, folder, state)
	defer r.close()
	t.Setenv("PATH", filepath.Dir(git))
	next(t, e.begun) // nobody pressed anything
	e.look <- struct{}{}
	p, _ = startPage(t, r)
	p.until("the end of the review", func(frame) bool { all, _ := r.work.Runs(); return all[0].Review != nil })
	p.do("work", "reload", map[string]any{})
	p.until("the review of the own changes", rawHas(`"`+ownID(own[0])+`"`, own[0].Title))
	kept, err := r.needsOfWeb().Work.OwnReviews()
	if err != nil || len(kept) != 1 || kept[0].ID != ownID(own[0]) {
		t.Fatalf("not kept: %+v %v", kept, err)
	}
}

// A second start in the same folder has a fresh link to the page of the Marshal that runs.
func TestSecondStartFindsThePage(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, _ := begin(t, folder, state)
	defer r.close()
	if r.other != "" {
		t.Fatalf("there is no other one: %s", r.other)
	}
	p, _ := startPage(t, r)
	second, _ := begin(t, folder, state)
	defer second.close()
	if !strings.HasPrefix(second.other, p.base+"/?t=") {
		t.Fatalf("no link to %s: %q", p.base, second.other)
	}
	visitLink(t, second.other).until("the page of the first one", func(f frame) bool { return f.Top.Project == filepath.Base(folder) })
	if !slices.ContainsFunc(second.before.notes, func(n notice) bool { return n.text == isOpenElsewhere }) {
		t.Fatal("the second one does not say it")
	}
}

// The guide names every setting that is on the page.
func TestGuideNamesEverySetting(t *testing.T) {
	guide, err := os.ReadFile(filepath.Join("..", "..", "docs", "settings.md"))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	groups, err := r.settings.List(t.Context())
	if err != nil || len(groups) == 0 {
		t.Fatalf("no settings: %v", err)
	}
	for _, g := range groups {
		for _, one := range g.Settings {
			if !strings.Contains(string(guide), "\n| "+one.Title+" | ") {
				t.Errorf("docs/settings.md does not tell of %q", one.Title)
			}
		}
	}
}
