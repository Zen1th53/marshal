package marshal

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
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

// watched opens Marshal with the slow played engine, as its start does, without a page, and with
// the steps of the engine written down.
func watched(t *testing.T, folder, state string) (*root, *modelWatch) {
	t.Helper()
	return watchedWith(t, slowEngine(t), folder, state)
}

// watchedLong does so with an engine that has many more models. They are read for a quarter of a
// minute, so that a message is sent meanwhile also where the disk is busy and each click is slow.
func watchedLong(t *testing.T) (*root, *modelWatch) {
	t.Helper()
	e := slowEngine(t)
	const last = "model: eighth | Played Eighth | One more\n"
	more := last
	for n := range 16 {
		more += fmt.Sprintf("model: more%d | Played More %d | One more\n", n, n)
	}
	if err := os.WriteFile(os.Getenv("MARSHAL_PLAYED_ENGINE"), []byte(strings.Replace(slowPlay, last, more, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	return watchedWith(t, e, t.TempDir(), t.TempDir())
}

func watchedWith(t *testing.T, slow *openings, folder, state string) (*root, *modelWatch) {
	t.Helper()
	e := &modelWatch{t, slow, make(chan modelStep, 16)}
	r := beginWith(t, e, folder, state)
	r.beside.Go(r.openEarly)
	return r, e
}

func slowEngine(t *testing.T) *openings {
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
	return e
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

// replyTime sends a message and holds that its first word comes without a word of a new start.
func (p *page) replyTime(f frame, text string, turns int) (frame, time.Duration) {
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
	if first.IsZero() {
		p.t.Errorf("%q: no first word", text)
	}
	return f, took
}

func usesModel(model string) func(frame) bool {
	return func(f frame) bool { return f.Conversation.Facts.Model.Current == model }
}

func (r *root) modelsRead() bool {
	return slices.ContainsFunc(r.engines.Engines(), func(e engines.Engine) bool { return e.Name == "played" && e.Models.Read })
}

// Observe completed preparations and the session that actually receives the message.
// A slow page can take longer than an engine start even when no start was needed.
type modelWatch struct {
	t *testing.T
	*openings
	steps chan modelStep
}

type modelStep struct {
	action, model string
	session       engines.Session
	at            time.Time
}

func (e *modelWatch) record(action string, s engines.Session) {
	model, _ := e.Chosen(s)
	select {
	case e.steps <- modelStep{action, model, s, time.Now()}:
	default:
		e.t.Error("too many engine operations")
	}
}

func (e *modelWatch) OpenTelling(ctx context.Context, o engines.Order, say func(string)) (engines.Session, *engines.Failure) {
	s, failed := e.openings.OpenTelling(ctx, o, say)
	if failed == nil {
		e.record("opened", s)
	}
	return s, failed
}

func (e *modelWatch) SetModel(ctx context.Context, s engines.Session, model, effort string) (engines.Modes, *engines.Failure) {
	modes, failed := e.Head.SetModel(ctx, s, model, effort)
	if failed != nil {
		e.record("change failed", s)
	} else {
		e.record("changed", s)
	}
	return modes, failed
}

func (e *modelWatch) SetMode(ctx context.Context, s engines.Session, mode string) (engines.Modes, *engines.Failure) {
	e.record("changing mode", s)
	return e.Head.SetMode(ctx, s, mode)
}

func (e *modelWatch) Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event {
	e.record("sent", s)
	return e.Head.Send(ctx, s, m)
}

func (e *modelWatch) expect(t *testing.T, action, model string, session engines.Session) modelStep {
	t.Helper()
	got := next(t, e.steps)
	if got.action != action || got.model != model || session != "" && got.session != session {
		t.Fatalf("wanted %s %s on %q, got %+v", action, model, session, got)
	}
	return got
}

// The waiting engine follows a model that is not the usual one, without a new start, and keeps
// it when a setting is changed before the message. The next new conversation begins with it too.
func TestFirstWordOfAnotherModel(t *testing.T) {
	r, e := watched(t, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	f := p.until("the models", usesModel("large"))
	first := e.expect(t, "opened", "large", "").session
	f = p.pickModel(f, "small")
	e.expect(t, "changed", "small", first)
	f, _ = p.replyTime(f, "one", 1)
	e.expect(t, "sent", "small", first)
	if all := e.chats(r.opened.Folder); all[0].Model != "" || len(all) > 2 || len(all) == 2 && all[1].Model != "small" { // the second one waits for the next new conversation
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

	second := e.expect(t, "opened", "small", "").session // the one for the next new conversation
	p.conversation(f, "new", "")
	f = p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 && usesModel("small")(f) })
	f = p.pickModel(f, "third")
	e.expect(t, "changed", "third", second)
	if err := r.settings.Set(t.Context(), "appearance", "dark"); err != nil {
		t.Fatal(err)
	}
	third := e.expect(t, "opened", "third", "").session
	if all := e.chats(r.opened.Folder); all[2].Model != "third" {
		t.Errorf("after a change of a setting it was opened for %+v", all[2])
	}
	p.replyTime(f, "two", 1)
	e.expect(t, "sent", "third", third)
}

// A message soon after Marshal started finds the engine open, though the models are still being
// read, which takes several seconds.
func TestFirstWordTwoSecondsAfterTheStart(t *testing.T) {
	r, e := watchedLong(t)
	defer r.close()
	p := visit(t, r)
	f := p.until("the usual model", usesModel("large"))
	waits := e.expect(t, "opened", "large", "").session
	read := r.modelsRead()
	p.sentAtOnce(e, f, "one", 1, waits, "large")
	if read {
		t.Fatal("the models were read before the message, so this shows nothing")
	}
	if all := e.chats(r.opened.Folder); len(all) == 0 || all[0].Model != "" {
		t.Errorf("not the engine that waited: %+v", all)
	}
}

// Another model can be chosen by its name while the levels of the models are being read, and
// its engine waits for the message too.
func TestAnotherModelWhileTheModelsAreRead(t *testing.T) {
	r, e := watchedLong(t)
	defer r.close()
	p := visit(t, r)
	f := p.pickModel(p.until("the names of the models", rawHas("Played Eighth")), "small")
	waits := e.expect(t, "opened", "large", "").session
	e.expect(t, "changed", "small", waits)
	read := r.modelsRead()
	p.sentAtOnce(e, f, "one", 1, waits, "small")
	if read {
		t.Fatal("the models were read before the message, so this shows nothing")
	}
	soonTrue(t, "the levels of the models", func() bool { return r.modelsRead() })
}

// The engine of an earlier conversation starts when it is opened on the page, in the engine's
// own session of it. Send starts nothing and changes nothing then, however slow the computer is.
func TestFirstWordOfAReopenedConversation(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, e := watched(t, folder, state)
	p := visit(t, r)
	f := p.until("the models", usesModel("large"))
	waits := e.expect(t, "opened", "large", "").session
	f = p.pickModel(f, "small")
	e.expect(t, "changed", "small", waits)
	p.sentAtOnce(e, f, "one", 1, waits, "small")
	r.close()

	r, e = watched(t, folder, state)
	defer r.close()
	p = visit(t, r)
	f = p.until("the models", usesModel("small"))
	e.expect(t, "opened", "small", "")
	p.conversation(f, "resume", p.conversation(f, "sessions", "").Sessions[0].ID)
	f = p.until("the conversation", func(f frame) bool { return len(f.Thread.Turns) == 1 && usesModel("small")(f) })
	waits = e.expect(t, "opened", "small", "").session
	p.sentAtOnce(e, f, "two", 2, waits, "small")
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

// sentAtOnce sends a message and holds that the engine has nothing to do before it but to take it,
// in the session that waits. How long the disk needs to save the message first is not measured.
func (p *page) sentAtOnce(e *modelWatch, f frame, text string, turns int, waits engines.Session, model string) {
	p.t.Helper()
	began := time.Now()
	_, took := p.replyTime(f, text, turns)
	sent := e.expect(p.t, "sent", model, waits)
	p.t.Logf("the engine was asked after %v, the first word came %v later", sent.at.Sub(began), took-sent.at.Sub(began))
}

// What is chosen or opened in the terminal is ready before the message too: Send starts
// nothing and changes nothing, however slow the computer is.
func TestFirstWordInTheTerminal(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	small := terminal.Next{Lead: terminal.Choice{EngineID: "played", ModelID: "small"}}
	say := func(needs terminal.Needs, e *modelWatch, waits engines.Session) (id string) {
		t.Helper()
		began, first := time.Now(), time.Duration(0)
		for e := range needs.Send(context.Background(), terminal.Message{Text: "Now", Conversation: small.Conversation, Engine: "played", Model: "small"}) {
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
		asked := e.expect(t, "sent", "small", waits)
		t.Logf("the engine was asked after %v, the first word came after %v", asked.at.Sub(began), first)
		if first == 0 {
			t.Error("no first word")
		}
		return id
	}

	r, e := watched(t, folder, state)
	needs := r.needsOfTerminal(nil)
	waits := e.expect(t, "opened", "large", "").session
	needs.GetReady(t.Context(), small)
	e.expect(t, "changed", "small", waits)
	small.Conversation = say(needs, e, waits)
	r.close()

	r, e = watched(t, folder, state)
	defer r.close()
	needs = r.needsOfTerminal(nil)
	e.expect(t, "opened", "small", "")
	needs.GetReady(t.Context(), small)
	waits = e.expect(t, "opened", "small", "").session
	say(needs, e, waits)
	if all := e.chats(r.opened.Folder); all[0].Resume != "" || all[1].Resume == "" {
		t.Errorf("it is not the earlier session that was made ready: %+v", all)
	}
}

// The model is changed in an older conversation, and that is the choice for the next new one too. The
// engine that waited for that one with the model of before follows when the reply has ended.
func TestTheWaitingEngineFollowsAChoiceInAnOlderConversation(t *testing.T) {
	r, e := watched(t, t.TempDir(), t.TempDir())
	defer r.close()
	needs, older := r.needsOfTerminal(nil), ""
	soonTrue(t, "the models", r.modelsRead)
	first := e.expect(t, "opened", "large", "").session
	for ev := range needs.Send(t.Context(), terminal.Message{Text: "one", Engine: "played", Model: "large"}) {
		older = cmp.Or(ev.Conversation, older)
	}
	e.expect(t, "sent", "large", first)
	waits := e.expect(t, "opened", "large", "").session // for the next new conversation
	needs.GetReady(t.Context(), terminal.Next{Conversation: older, Lead: terminal.Choice{EngineID: "played", ModelID: "small"}})
	e.expect(t, "changed", "small", first)
	for range needs.Send(t.Context(), terminal.Message{Text: "two", Conversation: older, Engine: "played", Model: "small"}) {
	}
	e.expect(t, "changing mode", "small", first)
	e.expect(t, "sent", "small", first)
	if m := r.startsWith(t).ModelID; m != "small" {
		t.Fatalf("a new conversation begins with %q", m)
	}
	e.expect(t, "changed", "small", waits)
}

// turning is two engines of which the first turns out to be signed out when it is asked for
// its models, so that the other one leads.
type turning struct {
	*playedEngine
	waits chan struct{} // closed when the engine that leads at the start is open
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

func (e *turning) ModelsOf(ctx context.Context, engine, _ string) (engines.Models, *engines.Failure) {
	if engine == "claude" {
		select {
		case <-e.waits:
		case <-ctx.Done():
		}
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
		e := &turning{playedEngine: &playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}, waits: make(chan struct{})}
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
			close(e.waits)
			soonTrue(t, "the answer that nobody is signed in", e.asked.Load)
			time.Sleep(time.Second)
			if len(e.opened) > 0 {
				t.Errorf("the choice was undone: %+v", <-e.opened)
			}
		} else {
			close(e.waits)
			if o := next(t, e.opened); o.Engine != "codex" {
				t.Errorf("not the one that leads now: %+v", o)
			}
		}
		r.close()
	}
}

// The terminal names what it shows in the first message too, but no permission mode that
// nobody chose. That is no other choice than the engine that was opened before anybody chose:
// the first word comes without a new start.
func TestFirstWordWhenTheTerminalNamesTheUsual(t *testing.T) {
	r, e := watched(t, t.TempDir(), t.TempDir())
	defer r.close()
	window := r.needsOfTerminal(nil)
	soonTrue(t, "the models", r.modelsRead)
	waits := e.expect(t, "opened", "large", "").session
	came := false
	for ev := range window.Send(t.Context(), terminal.Message{Text: "one", Engine: "played", Model: "large", Effort: "high"}) {
		if ev.Kind == terminal.TextPiece && ev.Text != "" && !came {
			came = true
			if all := e.chats(r.opened.Folder); all[0].Model != "" {
				t.Errorf("not the engine that waited: %+v", all)
			}
		}
	}
	e.expect(t, "sent", "large", waits) // nothing was opened in between; one for the next conversation comes after the reply
	if !came {
		t.Error("no first word")
	}
}

// A first message that leaves while the models are still read has the engine for itself: the
// one for the next conversation starts only when the reply has ended.
func TestNothingStartsBesideTheFirstReply(t *testing.T) {
	st := &stage{list: make(chan struct{})}
	r := timedRoot(t, st)
	defer r.close()
	r.beside.Go(r.openEarly) // as in root.show
	st.ready(t, r, 1)
	window := r.needsOfTerminal(nil)
	modelsRead := func() bool {
		return slices.ContainsFunc(r.engines.Engines(), func(e engines.Engine) bool { return e.Name == "antigravity" && e.Models.Read })
	}
	if modelsRead() {
		t.Fatal("the models are read already, so this shows nothing")
	}
	read, pieces := false, 0
	for e := range window.Send(t.Context(), terminal.Message{Text: "long"}) { // three seconds
		if e.Kind != terminal.TextPiece {
			continue
		}
		if pieces++; pieces == 1 {
			close(st.list) // from here on the models can be read
		}
		if read = modelsRead(); st.opened() != 1 {
			t.Fatalf("%d sessions were opened during the reply", st.opened())
		}
	}
	if !read || pieces < 10 {
		t.Fatalf("the reply had %d pieces, and the models were read during it: %v", pieces, read)
	}
	st.ready(t, r, 2)
}

// While an engine says nothing the page is told whether its process still runs, and in another
// page that follows too; not while the user is asked.
func TestLongSilenceIsTold(t *testing.T) {
	script := filepath.Join(t.TempDir(), "silent.play")
	play := strings.Replace(slowPlay, "otherwise\n  wait: 300ms\n", "otherwise\n  wait: 4s\n", 1)
	if play == slowPlay || os.WriteFile(script, []byte(play), 0o600) != nil {
		t.Fatal("no script")
	}
	r, p := playedHere(t, script)
	defer r.close()
	r.quiet = 300 * time.Millisecond
	f := p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	p.say(f, "Hello")
	p.until("that the engine still runs", rawHas(`"processAlive":true`))
	visit(t, r).until("the same on another page", rawHas(`"processAlive":true`))
	if f = p.until("the reply", ended(1)); strings.Contains(f.raw, `"processAlive"`) {
		t.Fatal("still told after the reply")
	}
}

// The page stops a silent reply by leaving its request. That is the user's click, and the message
// does not say afterwards that Marshal was closed.
func TestReplyLeftByThePageIsStopped(t *testing.T) {
	script := filepath.Join(t.TempDir(), "silent.play")
	play := strings.Replace(slowPlay, "otherwise\n  wait: 300ms\n", "otherwise\n  wait: 4s\n", 1)
	if play == slowPlay || os.WriteFile(script, []byte(play), 0o600) != nil {
		t.Fatal("no script")
	}
	r, p := playedHere(t, script)
	defer r.close()
	p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	id := ""
	for e := range r.needsOfWeb().Conversation.Send(ctx, web.Message{Text: "Hello"}) {
		if id == "" && e.Conversation != "" && e.Turn != "" {
			id = e.Conversation
			leave()
		}
	}
	c, err := r.conversation.Open(id)
	if err != nil || len(c.Turns) != 1 {
		t.Fatal(c, err)
	}
	if said := c.Turns[0]; said.State != conversation.TurnStopped || said.EndedByMarshal || said.CutOff || said.Engine == "" {
		t.Fatalf("%+v", said)
	}
}
