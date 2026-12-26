package marshal

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// What the windows say is what holds: the permission mode, the limits, the memory and what is
// ready.

// stubborn is the played engine that stays in the mode in which it is.
type stubborn struct{ *playedEngine }

func (s stubborn) SetMode(context.Context, engines.Session, string) (engines.Modes, *engines.Failure) {
	return s.Modes(""), nil
}

// When an engine does not take the mode that the user chose, the message stays here and the
// page says in which mode the engine is.
func TestMessageWaitsForItsMode(t *testing.T) {
	alone(t)
	e := stubborn{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Begin")
	f = p.until("the reply", ended(1))
	next(t, e.got)
	p.press(f, map[string]any{"action": "mode", "provider": "claude", "value": "plans"})
	f = p.until("the mode on the page", func(f frame) bool { return f.Conversation.Facts.Mode.Current == "plans" })
	p.say(f, "Go on")
	p.until("why nothing was sent", rawHas("did not take the permission mode “Plans” and is in “Asks”, so nothing was sent."))
	if len(e.got) != 0 {
		t.Fatalf("it was sent: %q", (<-e.got).Text)
	}
}

// grouped is the played engine with Antigravity, whose limits count for groups of models.
type grouped struct{ twoEngines }

func (g grouped) Engines() []engines.Engine {
	return append(g.twoEngines.Engines(), engines.Engine{Name: "antigravity", Title: "Antigravity", Found: true})
}

func (g grouped) Accounts() []engines.Account {
	of := func(pool, name string, used float64, window time.Duration) engines.Limit {
		return engines.Limit{Engine: "antigravity", Title: "Antigravity", Pool: pool, Name: name, Used: used, Window: window, Resets: time.Now().Add(time.Hour)}
	}
	return append(g.twoEngines.Accounts(), engines.Account{Engine: "antigravity", Title: "Antigravity", ID: "antigravity", Usual: true, SignIn: engines.SignedIn,
		Limits: []engines.Limit{of("Gemini", "Gemini 5h", 12, 5*time.Hour), of("Claude and GPT", "Claude and GPT wk", 100, 7*24*time.Hour)}})
}

func (g grouped) Limits(context.Context) (all []engines.Limit) {
	for _, a := range g.Accounts() {
		all = append(all, a.Limits...)
	}
	return all
}

func (g grouped) Known(engine, _ string) engines.Models {
	if engine != "antigravity" {
		return engines.Models{}
	}
	return engines.Models{Usual: "gemini-4-neon-high", List: []engines.Model{{ID: "gemini-4-neon-high", Name: "Gemini 4 Neon"}}}
}

// Beside the box stand the limits of the model that works, by the name of its group. The pages
// have those of the other models too, and a full one of them does not stop this model.
func TestLimitsOfTheModelThatWorks(t *testing.T) {
	alone(t)
	r := beginWith(t, grouped{twoEngines{&playedEngine{Head: engines.New(), opened: make(chan engines.Order, 9)}}}, t.TempDir(), t.TempDir())
	defer r.close()
	window := r.needsOfTerminal(nil)
	if line := window.Limits(t.Context()); !strings.Contains(line, "Antigravity Gemini 5h 88% left") || strings.Contains(line, "GPT") {
		t.Errorf("the terminal says %q", line)
	}
	if all, err := window.LimitList(t.Context()); err != nil || !slices.ContainsFunc(all, func(l terminal.Limit) bool { return l.Name == "Claude and GPT wk" && l.Used == 100 }) {
		t.Errorf("not all on its page: %+v %v", all, err)
	}
	all, err := r.needsOfWeb().Limits.Limits(t.Context())
	at := slices.IndexFunc(all, func(a web.Account) bool { return a.Engine == "agy" })
	if err != nil || at < 0 || len(all[at].Spans) != 2 || all[at].Spans[0].Model != "" || all[at].Spans[1].Model != "Claude and GPT" {
		t.Fatalf("not on the page: %+v %v", all, err)
	}
	p, _ := startPage(t, r)
	p.shows("both groups, and that there is room", rawHas(`"label":"Gemini 5h"`, `"label":"Claude and GPT wk"`, `"state":"room"`))
}

// A new conversation is told the memories that find room, and Settings name just these.
func TestSettingsNameWhatIsTold(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	for _, m := range []struct{ title, kind string }{{"Deploy safely", "warning"}, {"Deploy", "fact"}} {
		p.do("memory", "propose", map[string]any{"title": m.title, "body": strings.Repeat("a", 1900), "kind": m.kind})
		one := p.until("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 }).Places.Memory.Waiting[0]
		p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
		p.until("the decision", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })
	}
	titles, err := r.remembered()
	if err != nil || !slices.Equal(titles, []string{"Deploy safely"}) || strings.Contains(r.known("", "claude"), "Deploy:") {
		t.Errorf("named are %q: %v", titles, err)
	}
}

// The user of an earlier Marshal had switched the memory off. As long as that has not come
// over, because an engine is still asked, its memories are not here either.
func TestOldMemoriesComeAfterTheOldChoice(t *testing.T) {
	o := newOldProject(t)
	o.write(o.state("inject-channel"), "off\n")
	o.base(`{"work_mode":"manual","marshal_model_provider":"claude","marshal_model":"opus"}`, `{}`)
	e := slow{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}, make(chan struct{}), new(atomic.Int32)}
	h := newHeads()
	h.engines = e
	r, err := open(h, o.folder, t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	soonTrue(t, "the question for its models", func() bool { return e.asks.Load() > 0 })
	if kept, _ := r.memory.Search(""); len(kept) != 0 || strings.Contains(r.known("", "claude"), "Indent with tabs") {
		t.Errorf("told already: %+v", kept)
	}
	close(e.may)
	<-r.before.over
	kept, err := r.memory.Search("")
	if now, _ := r.settings.Values(); err != nil || now.Memory || len(kept) != 1 || r.known("", "claude") != "" {
		t.Errorf("memory %v, kept %+v, told %q: %v", now.Memory, kept, r.known("", "claude"), err)
	}
}

// To be ready it takes an engine that Settings let work. Nobody is asked to sign in to one that
// is switched off.
func TestSwitchedOffEngineIsNotReady(t *testing.T) {
	alone(t)
	r := beginWith(t, signedOutCodex{twoEngines{&playedEngine{Head: engines.New(), opened: make(chan engines.Order, 9)}}}, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	const sentence = "It is switched off in Settings. Switch it on there to use it."
	if strings.Contains(f.raw, sentence) {
		t.Fatal("it is not switched off yet")
	}
	p.do("settings", "set", map[string]any{"id": "engines", "option": f.partOption(t, "engines", "Claude Code", "Off")})
	p.do("install", "check", map[string]any{})
	p.until("that it is switched off", rawHas(sentence))
	for _, c := range r.needsOfTerminal(nil).Install.FirstUse(t.Context()) {
		if c.Name == "Engine" && c.Ready {
			t.Errorf("ready in the terminal: %+v", c)
		}
	}
}

// signedOutCodex has both engines, and nobody is signed in to Codex.
type signedOutCodex struct{ twoEngines }

func (e signedOutCodex) Accounts() []engines.Account {
	all := e.twoEngines.Accounts()
	all[0].SignIn = engines.SignedOut
	return all
}

// "This computer" in the terminal window names the other Marshals and what was measured, as the
// page does.
func TestComputerOfTheTerminalIsWhole(t *testing.T) {
	state := t.TempDir()
	r, _ := begin(t, t.TempDir(), state)
	defer r.close()
	other := project.New()
	other.KeepIn(state)
	there, err := other.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	here, err := there.Enter()
	if err != nil {
		t.Fatal(err)
	}
	defer here.Leave()
	if err := r.opened.KeepTime(project.FigureCheck, "make proof", 7*time.Second); err != nil {
		t.Fatal(err)
	}
	close(r.computer.there)
	rows, err := r.needsOfTerminal(nil).Computer(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"Marshal in " + filepath.Base(there.Folder): there.Folder, "Check make proof": "7s, once"} {
		if !slices.ContainsFunc(rows, func(x terminal.Reading) bool { return x.Name == name && strings.Contains(x.Value, value) }) {
			t.Errorf("not %q in %+v", name, rows)
		}
	}
}

// A click on a question of one engine says nothing to another one that asks in the same
// conversation later, although both number their questions from the start.
func TestLateClickReachesNoOtherQuestion(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	window := r.needsOfTerminal(nil)
	ask := func(id, engine string) (terminal.Event, <-chan terminal.Event) {
		in := window.Send(t.Context(), terminal.Message{Conversation: id, Text: engine + " may not", Engine: engine})
		for e := range in {
			if e.Kind == terminal.Question {
				return e, in
			}
		}
		t.Fatalf("%s did not ask", engine)
		return terminal.Event{}, nil
	}
	first, in := ask("", "claude")
	if err := window.AnswerIn(t.Context(), first.Conversation, first.QuestionID, "n"); err != nil {
		t.Fatal(err)
	}
	for range in {
	}
	second, in := ask(first.Conversation, "codex")
	if err := window.AnswerIn(t.Context(), first.Conversation, first.QuestionID, "y"); err == nil || !strings.Contains(err.Error(), "no longer open") {
		t.Fatalf("the late click: %v", err)
	}
	if n := len(d.sessions("codex")[0].answers); n != 0 {
		t.Fatal("Codex got the yes that was meant for Claude Code")
	}
	if err := window.AnswerIn(t.Context(), first.Conversation, second.QuestionID, "n"); err != nil {
		t.Fatal(err)
	}
	for range in {
	}
}

// Two open questions of one reply can have the same words. The answer to one leaves the other
// one waiting, and the end of the reply leaves none.
func TestTwoQuestionsWithTheSameWords(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	one := conversation.News{Kind: conversation.NewsAsked, Conversation: "c", Turn: "t", Question: conversation.Question{ID: "session-1/question-1", Text: "Change notes.txt?"}}
	two := one
	two.Question.ID = "session-1/question-2"
	r.hear(one)
	r.hear(two)
	r.hear(two) // told again, because an answer did not arrive
	waits := func() int {
		all, err := r.questions()
		if err != nil {
			t.Fatal(err)
		}
		return len(all)
	}
	if n := waits(); n != 2 {
		t.Fatalf("%d wait", n)
	}
	one.Kind = conversation.NewsAnswered
	r.hear(one)
	if all, _ := r.questions(); len(all) != 1 || all[0].ID != two.Question.ID {
		t.Fatalf("after one answer: %+v", all)
	}
	r.hear(conversation.News{Kind: conversation.NewsEnded, Conversation: "c", Turn: "t"})
	if n := waits(); n != 0 {
		t.Fatalf("%d wait after the end", n)
	}
}
