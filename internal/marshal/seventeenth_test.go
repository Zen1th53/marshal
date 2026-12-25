package marshal

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// The engine is open for the message that comes next, whichever model and conversation it
// goes to. The played engine takes its time for its start and for each change of its model,
// so Marshal is late when it does one of them only at Send.

const (
	playedStart  = 600 * time.Millisecond
	playedChange = 700 * time.Millisecond
	playedWord   = 300 * time.Millisecond // from the message to its first word
)

const slowPlay = `speed: 1ms
starts in: 600ms
changes in: 700ms
remembers
model: large | Played Large | The usual one | low, medium, high*
model: small | Played Small | Quick, without levels
model: third | Played Third | One more
model: fourth | Played Fourth | One more
model: fifth | Played Fifth | One more
model: sixth | Played Sixth | One more
model: seventh | Played Seventh | One more
model: eighth | Played Eighth | One more
mode: careful | Ask first | Asks before the changes that matter | asks for everything
mode: free | Full access | Asks nothing at all | asks nothing
message from: The user's message:

otherwise
  wait: 300ms
  say: Here it is.
`

// slowly opens Marshal with the slow played engine, as its start does, without a page.
func slowly(t *testing.T, folder, state string) (*root, *openings) {
	t.Helper()
	script := filepath.Join(t.TempDir(), "slow.play")
	if err := os.WriteFile(script, []byte(slowPlay), 0o600); err != nil {
		t.Fatal(err)
	}
	alone(t)
	t.Setenv("MARSHAL_PLAYED_ENGINE", script)
	e := &openings{Head: engines.New()}
	e.StartWith(func(program string, _ []string, _ string, _ []string) (engines.Process, error) {
		return nil, errors.New("nothing may start here: " + program)
	})
	r := beginWith(t, e, folder, state)
	r.beside.Go(r.openEarly) // as in root.show
	return r, e
}

// chats are the sessions that were opened in the user's folder.
func (o *openings) chats(folder string) (all []engines.Order) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, one := range o.all {
		if one.Folder == folder {
			all = append(all, one)
		}
	}
	return all
}

// opens waits until so many were opened, and for the rest of the last start.
func (o *openings) opens(t *testing.T, folder string, n int) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); len(o.chats(folder)) < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not %d sessions: %+v", n, o.chats(folder))
		}
	}
	time.Sleep(playedStart + soon)
}

// firstWord sends a message and holds that its first word is on the page in time, without a
// new start of the engine and without a word of one.
func (p *page) firstWord(f frame, text string, turns int) frame {
	p.t.Helper()
	began := time.Now()
	p.say(f, text)
	var first time.Time
	f = p.until("the reply", func(f frame) bool {
		if len(f.Thread.Turns) != turns {
			return false
		}
		now := f.Thread.Turns[turns-1]
		if strings.HasPrefix(now.Does, "Starting") {
			p.t.Errorf("after Send it says %q", now.Does)
		}
		for _, b := range now.Blocks {
			if first.IsZero() && b.Kind == "text" && b.Text != "" {
				first = f.at
			}
		}
		return ended(turns)(f)
	})
	took := first.Sub(began)
	p.t.Logf("%q: the first word came after %v", text, took)
	if first.IsZero() || took > playedWord+soon {
		p.t.Errorf("%q: the first word came after %v", text, took)
	}
	return f
}

func usesModel(model string) func(frame) bool {
	return func(f frame) bool { return f.Conversation.Facts.Model.Current == model }
}

func (r *root) modelsRead() bool {
	return slices.ContainsFunc(r.engines.Engines(), func(e engines.Engine) bool { return e.Name == "played" && e.Models.Read })
}

// The waiting engine follows a model that is not the usual one, without a new start, and keeps
// it when a setting is changed before the message. The next new conversation has the usual one.
func TestFirstWordOfAnotherModel(t *testing.T) {
	r, e := slowly(t, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	f := p.until("the models", usesModel("large"))
	e.opens(t, r.opened.Folder, 1)
	f = p.pickModel(f, "small")
	time.Sleep(playedChange + soon)
	f = p.firstWord(f, "one", 1)
	if all := e.chats(r.opened.Folder); all[0].Model != "" || len(all) > 2 || len(all) == 2 && all[1].Model != "" {
		t.Errorf("the engine was started again for the model: %+v", all)
	}
	now, known := r.conversationForWork(f.Conversation.ID)
	if !known {
		all, _ := r.conversation.Conversations()
		now, known = r.conversationForWork(all[0].ID)
	}
	if !known || now.Engine.Model != "small" || now.ModelName != "Played Small" {
		t.Errorf("work would go on with %+v", now)
	}

	e.opens(t, r.opened.Folder, 2) // the one for the next new conversation
	p.conversation(f, "new", "")
	f = p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 && usesModel("large")(f) })
	f = p.pickModel(f, "third")
	time.Sleep(playedChange + soon)
	if err := r.settings.Set(t.Context(), "appearance", "dark"); err != nil {
		t.Fatal(err)
	}
	e.opens(t, r.opened.Folder, 3)
	if all := e.chats(r.opened.Folder); all[2].Model != "third" {
		t.Errorf("after a change of a setting it was opened for %+v", all[2])
	}
	time.Sleep(playedChange) // an opening with a model sets it
	p.firstWord(f, "two", 1)
}

// A message two seconds after Marshal started finds the engine open, though the models are
// still being read, which takes several seconds.
func TestFirstWordTwoSecondsAfterTheStart(t *testing.T) {
	r, e := slowly(t, t.TempDir(), t.TempDir())
	defer r.close()
	began := time.Now()
	p := visit(t, r)
	f := p.until("the usual model", usesModel("large"))
	time.Sleep(time.Until(began.Add(2 * time.Second)))
	p.firstWord(f, "one", 1)
	if r.modelsRead() {
		t.Fatal("the models were read before the message, so this shows nothing")
	}
	if all := e.chats(r.opened.Folder); len(all) == 0 || all[0].Model != "" {
		t.Errorf("not the engine that waited: %+v", all)
	}
}

// Another model can be chosen by its name while the levels of the models are being read, and
// its engine waits for the message too.
func TestAnotherModelWhileTheModelsAreRead(t *testing.T) {
	r, _ := slowly(t, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	f := p.pickModel(p.until("the names of the models", rawHas("Played Eighth")), "small")
	time.Sleep(playedChange + soon)
	p.firstWord(f, "one", 1)
	if r.modelsRead() {
		t.Fatal("the models were read before the message, so this shows nothing")
	}
	p.until("the levels of the models", func(frame) bool { return r.modelsRead() })
}

// The engine of an earlier conversation starts when it is opened on the page, in the engine's
// own session of it.
func TestFirstWordOfAReopenedConversation(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, e := slowly(t, folder, state)
	p := visit(t, r)
	f := p.until("the models", usesModel("large"))
	e.opens(t, r.opened.Folder, 1)
	f = p.pickModel(f, "small")
	time.Sleep(playedChange + soon)
	p.firstWord(f, "one", 1)
	r.close()

	r, e = slowly(t, folder, state)
	defer r.close()
	p = visit(t, r)
	f = p.until("the models", usesModel("large"))
	e.opens(t, r.opened.Folder, 1)
	p.conversation(f, "resume", p.conversation(f, "sessions", "").Sessions[0].ID)
	f = p.until("the conversation", func(f frame) bool { return len(f.Thread.Turns) == 1 && usesModel("small")(f) })
	e.opens(t, r.opened.Folder, 2)
	time.Sleep(playedChange) // an opening with a model sets it
	p.firstWord(f, "two", 2)
	resumed := 0
	for _, o := range e.chats(r.opened.Folder) {
		if o.Resume != "" {
			resumed++
		}
	}
	if resumed != 1 {
		t.Errorf("the earlier session was opened %d times: %+v", resumed, e.chats(r.opened.Folder))
	}
}

// What is chosen or opened in the terminal is ready before the message too.
func TestFirstWordInTheTerminal(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, e := slowly(t, folder, state)
	small := terminal.Next{Lead: terminal.Choice{EngineID: "played", ModelID: "small"}}
	say := func(needs terminal.Needs, next terminal.Next) (id string) {
		t.Helper()
		began, first := time.Now(), time.Duration(0)
		for e := range needs.Send(context.Background(), terminal.Message{Text: "Now", Conversation: next.Conversation, Engine: "played", Model: "small"}) {
			if e.Conversation != "" {
				id = e.Conversation
			}
			if e.Kind == terminal.TextPiece && first == 0 {
				first = time.Since(began)
			}
			if e.Kind == terminal.Failed {
				t.Error(e.Text)
			}
		}
		t.Logf("the first word came after %v", first)
		if first == 0 || first > playedWord+soon {
			t.Errorf("the first word came after %v", first)
		}
		return id
	}
	needs := r.needsOfTerminal(nil)
	e.opens(t, r.opened.Folder, 1)
	needs.GetReady(t.Context(), small)
	time.Sleep(playedChange + soon)
	small.Conversation = say(needs, small)
	r.close()

	r, e = slowly(t, folder, state)
	defer r.close()
	needs = r.needsOfTerminal(nil)
	e.opens(t, r.opened.Folder, 1)
	needs.GetReady(t.Context(), small)
	e.opens(t, r.opened.Folder, 2)
	time.Sleep(playedChange)
	say(needs, small)
}

// turning is two engines of which the first turns out to be signed out when it is asked for
// its models, so that the other one leads.
type turning struct {
	*playedEngine
	asked atomic.Bool
}

func (e *turning) Engines() []engines.Engine {
	out := e.asked.Load()
	first := engines.Engine{Name: "claude", Title: "Claude Code", Found: true, Leads: !out}
	if out {
		first.SignIn = engines.SignedOut
	}
	return []engines.Engine{first, {Name: "codex", Title: "Codex", Found: true, Leads: out}}
}

func (e *turning) ModelsOf(_ context.Context, engine, _ string) (engines.Models, *engines.Failure) {
	if engine == "claude" {
		time.Sleep(500 * time.Millisecond)
		e.asked.Store(true)
		return engines.Models{}, &engines.Failure{Text: "Nobody is signed in."}
	}
	return engines.Models{Usual: "one", Read: true, List: []engines.Model{{ID: "one", Name: "One"}}}, nil
}

// When the lists of the models tell that another engine leads, that one waits for the first
// message; but what was chosen stays.
func TestTheEngineThatLeadsNowWaits(t *testing.T) {
	for _, chosen := range []bool{false, true} {
		alone(t)
		e := &turning{playedEngine: &playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}}
		r := beginWith(t, e, t.TempDir(), t.TempDir())
		r.beside.Go(r.openEarly)
		if o := next(t, e.opened); o.Engine != "claude" {
			t.Fatalf("not the one that leads at the start: %+v", o)
		}
		if chosen {
			r.needsOfWeb().Conversation.GetReady(web.Message{Engine: "claude", Model: "haiku"})
			if o := next(t, e.opened); o.Engine != "claude" || o.Model != "haiku" {
				t.Fatalf("not the chosen one: %+v", o)
			}
			time.Sleep(time.Second)
			if len(e.opened) > 0 {
				t.Errorf("the choice was undone: %+v", <-e.opened)
			}
		} else if o := next(t, e.opened); o.Engine != "codex" {
			t.Errorf("not the one that leads now: %+v", o)
		}
		r.close()
	}
}

// finder is a reviewer that finds one thing, and writes it with marks.
type finder struct{ *playedEngine }

func (e finder) Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event {
	if !strings.HasPrefix(m.Text, "You review") {
		return e.playedEngine.Send(ctx, s, m)
	}
	out := make(chan engines.Event, 2)
	out <- engines.Event{Kind: engines.KindText, Text: "I read it.\nFinding: high | mine.txt:1 | `mine` says nothing"}
	out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: "Claude Code", Model: "Opus"}}
	close(out)
	return out
}

// A finding comes to the page in the form by which the page takes it out of the reviewer's
// words, also when it has marks in it. In other words it would stand there twice.
func TestFindingStandsOnceOnThePage(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	alone(t)
	e := finder{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}}
	r := beginWith(t, e, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	if err := os.WriteFile(filepath.Join(folder, "mine.txt"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	own, err := r.ownSources(t.Context(), "")
	if err != nil || len(own) == 0 {
		t.Fatalf("no changes: %+v %v", own, err)
	}
	p.do("work", "reviewown", map[string]any{"id": ownID(own[0])})
	type job struct {
		Kind, State, Text string
		Findings          []struct{ Place, Wrong, Serious string }
	}
	var done job
	p.until("the end of the review", func(f frame) bool {
		var d struct {
			Places struct{ Work struct{ Jobs []job } }
		}
		_ = json.Unmarshal([]byte(f.raw), &d)
		for _, j := range d.Places.Work.Jobs {
			if j.Kind == "review" && len(j.Findings) > 0 {
				done = j
			}
		}
		return done.Kind != ""
	})
	if done.Findings[0].Wrong != "mine says nothing" || strings.TrimSpace(done.Text) != "I read it.\nFinding: high | mine.txt:1 | mine says nothing" {
		t.Fatalf("%+v", done)
	}
}
