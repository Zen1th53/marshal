package marshal

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/install"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// figures is what a frame shows of the limits.
func figures(f frame) (left []float64, stale bool) {
	var s struct {
		Limits []struct {
			Stale bool
			Rows  []struct{ PercentLeft *float64 }
		}
	}
	_ = json.Unmarshal([]byte(f.raw), &s)
	for _, l := range s.Limits {
		stale = stale || l.Stale
		for _, one := range l.Rows {
			if one.PercentLeft != nil {
				left = append(left, *one.PercentLeft)
			}
		}
	}
	return left, stale
}

// usedUp says that the page shows a limit without room, and not the figure from before.
func usedUp(f frame) bool {
	left, stale := figures(f)
	return !stale && slices.Contains(left, 0) && !slices.Contains(left, 58)
}

// At a limit the figures are new while its question still stands there, and what the user
// writes with the answer is kept, from either window and over a restart.
func TestAtALimit(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	script := filepath.Join(t.TempDir(), "walk.play")
	r, p := playedIn(t, script, folder, state)
	f := p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	p.say(f, "Hello")
	f = p.until("the reply", ended(1))
	if left, _ := figures(f); !slices.Contains(left, 58) {
		f = p.until("the figures before", func(f frame) bool { left, _ := figures(f); return slices.Contains(left, 58) })
	}
	p.say(f, "limit")
	f = p.until("the question with new figures", func(f frame) bool { return asks(f) && usedUp(f) })
	p.decide(f, "Stop", "I go home now")
	stopped := func(f frame) bool {
		all := drawn(f).Thread.Turns
		return len(all) == 2 && all[1].State != "running" && all[1].State != "streaming" && strings.Contains(f.raw, `"run":"ready"`)
	}
	p.until("the end", stopped)

	list, err := r.conversation.Conversations()
	if err != nil || len(list) != 1 {
		t.Fatalf("not one conversation: %+v %v", list, err)
	}
	id, window := list[0].ID, r.needsOfTerminal(nil)
	if limits, err := window.LimitList(t.Context()); err != nil || !slices.ContainsFunc(limits, func(l terminal.Limit) bool { return l.Used >= 100 }) ||
		slices.ContainsFunc(limits, func(l terminal.Limit) bool { return l.Used == 42 }) {
		t.Fatalf("the terminal shows old figures: %+v %v", limits, err)
	}
	if turns, err := r.needsOfWeb().Conversation.Open(id); err != nil || !turns[1].Limited || turns[0].Limited {
		t.Fatalf("the page does not know that it was a limit: %+v %v", turns, err)
	}

	// The same in the terminal.
	var told string
	for e := range window.Send(t.Context(), terminal.Message{Conversation: id, Text: "limit"}) {
		switch e.Kind {
		case terminal.Question:
			at := slices.IndexFunc(e.Choices, func(c terminal.QuestionChoice) bool { return strings.HasPrefix(c.Label, "Stop") })
			if at < 0 {
				t.Fatalf("no Stop: %+v", e.Choices)
			}
			if err := window.AnswerWith(t.Context(), id, e.QuestionID, e.Choices[at].ID, "I am tired"); err != nil {
				t.Fatal(err)
			}
		case terminal.Answered:
			told = e.Words
		}
	}
	if told != "I am tired" {
		t.Fatalf("the answered card has the words %q", told)
	}
	r.close()

	r, p = playedIn(t, script, folder, state)
	defer r.close()
	f = p.until("the page", func(f frame) bool { return f.Conversation.ID != "" })
	p.conversation(f, "resume", id)
	p.until("the words on the page", rawHas("I go home now", "I am tired"))
	past, err := r.needsOfTerminal(nil).OpenConversation(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var words []string
	for _, b := range past {
		for _, k := range b.Pieces {
			if k.Question != nil {
				words = append(words, k.Question.Words)
			}
		}
	}
	if !slices.Equal(words, []string{"I go home now", "I am tired"}) {
		t.Fatalf("the terminal has the words %q", words)
	}
}

// The limit of a worker is one of the same account.
func TestWorkerAtItsLimitShowsNewFigures(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, p := playedIn(t, filepath.Join(t.TempDir(), "walk.play"), folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	f := p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	p.say(f, "Hello")
	p.until("the figures before", func(f frame) bool { left, _ := figures(f); return ended(1)(f) && slices.Contains(left, 58) })
	p.do("work", "build", map[string]any{"text": "limit"})
	p.until("the new figures", usedUp)
}

// A used up limit is a question, not a failure: with one click the message is tried again.
func TestLimitIsAQuestion(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "This is too much")
	f = p.until("the question about the limit", asks)
	next(t, engine.got)
	var labels []string
	for _, c := range f.Decision.Choices {
		labels = append(labels, c.Label)
	}
	if len(labels) < 2 || strings.Contains(strings.Join(labels, "\n"), "Codex") {
		t.Fatalf("not the choices, Codex is not here: %q", labels)
	}
	p.decide(f, "Try again", "")
	f = p.until("the reply", complete)
	if said(f) != "All done." {
		t.Fatalf("not the reply: %+v", f.Thread)
	}
}

// limited is the played engine with limits whose names say already what they are for.
type limited struct{ *playedEngine }

func (l limited) Accounts() []engines.Account {
	all := l.playedEngine.Accounts()
	all[1].Limits = append(all[1].Limits, engines.Limit{Name: "Opus weekly", Pool: "Opus"}, engines.Limit{Name: "Extra usage: Monthly spend limit", Pool: "Extra usage"})
	return all
}

// The terminal window says whose limit it is, once.
func TestLimitIsNamedOnce(t *testing.T) {
	alone(t)
	r := beginWith(t, limited{&playedEngine{Head: engines.New(), opened: make(chan engines.Order, 9)}}, t.TempDir(), t.TempDir())
	defer r.close()
	all, err := r.limitsOfTerminal(t.Context())
	if err != nil || len(all) != 3 || all[0].Name != "5h limit" || all[1].Name != "Opus weekly" || all[2].Name != "Extra usage: Monthly spend limit" {
		t.Fatalf("not the names: %+v %v", all, err)
	}
}

// silent is the played engine with one that was asked and tells no limits.
type silent struct{ *playedEngine }

func (s silent) Accounts() []engines.Account {
	return append(s.playedEngine.Accounts(), engines.Account{Engine: "antigravity", Usual: true, NoLimits: "Antigravity does not tell its limits.", TellsNone: true})
}

// The terminal window hears it only of an engine that was asked; "Not asked yet." alone
// would not say that it is about limits.
func TestOnlyAnAskedEngineTellsNoLimits(t *testing.T) {
	alone(t)
	r := beginWith(t, silent{&playedEngine{Head: engines.New(), opened: make(chan engines.Order, 9)}}, t.TempDir(), t.TempDir())
	defer r.close()
	for id, want := range map[string]string{"codex": "", "antigravity": "Antigravity does not tell its limits."} {
		if got := r.toTerminalState(install.EngineState{ID: id}).NoLimits; got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
}
