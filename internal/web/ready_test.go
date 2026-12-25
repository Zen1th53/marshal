package web_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

const (
	startTakes = 800 * time.Millisecond // of the played engine
	wordTakes  = 300 * time.Millisecond // from the message to its first word
)

// starting plays an engine that takes time to start, and whoever opens it before the
// message is sent. One session waits: for the last choice that was told.
type starting struct {
	pairs
	told []web.Message
	open web.Message // what the session that waits was opened for
	at   time.Time   // when it is open
}

func (s *starting) needs() web.Needs {
	needs := s.pairs.needs()
	needs.Conversation.GetReady = func(m web.Message) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.told = append(s.told, m)
		if s.at.IsZero() || !fits(s.open, m) {
			s.open, s.at = m, time.Now().Add(startTakes)
		}
	}
	needs.Conversation.Send = func(_ context.Context, m web.Message) <-chan web.Event {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.got = append(s.got, m)
		s.lead, s.second, s.known = web.Voice{Engine: m.Engine, Model: m.Model, Effort: m.Effort}, m.Second, true
		wait := startTakes
		if !s.at.IsZero() && fits(s.open, m) {
			wait = max(0, time.Until(s.at))
		}
		out := make(chan web.Event)
		go func() {
			defer close(out)
			time.Sleep(wait + wordTakes)
			out <- web.Event{Conversation: "kept-1", Kind: web.TextPiece, Text: "Here."}
			out <- web.Event{Kind: web.Finished}
		}()
		return out
	}
	return needs
}

// fits reports whether a session that was opened for a can take m. What a leaves open is
// the engine's usual, "opus" here with its usual effort.
func fits(a, m web.Message) bool {
	model := func(m web.Message) string {
		if m.Model == "" {
			return "opus"
		}
		return m.Model
	}
	return a.Conversation == m.Conversation && a.Engine == m.Engine && model(a) == model(m) && (a.Effort == m.Effort || a.Effort == "") && a.Mode == m.Mode
}

func (s *starting) heard() []web.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.told)
}

// firstWord sends a message and holds that its first word is on the page in time.
func (s *starting) firstWord(p *page) {
	p.t.Helper()
	since := time.Now()
	p.says(p.press(fields{"action": "send", "text": "Look"}), "done")
	p.until("the first word", func(f frame) bool {
		n := len(f.Thread.Turns)
		return n > 0 && f.Thread.Turns[n-1].Prompt == "Look" && len(f.Thread.Turns[n-1].Blocks) > 0 && f.Thread.Turns[n-1].Blocks[0].Kind == "text"
	})
	late := time.Since(since)
	p.t.Logf("the first word came after %v", late)
	if late > wordTakes+soon {
		s.mu.Lock()
		defer s.mu.Unlock()
		p.t.Errorf("the first word came after %v; opened for %+v, sent %+v", late, s.open, s.got[len(s.got)-1])
	}
}

// The engine that waits is that of the model that was chosen last.
func TestAnotherModelIsReadyWhenItIsChosen(t *testing.T) {
	s := &starting{}
	_, p := openWith(t, s.needs())
	p.shows("conversation.facts.can.two", true)
	p.says(p.press(fields{"action": "model", "value": "sonnet"}), "done")
	time.Sleep(startTakes + soon/2)
	s.firstWord(p)
}

// Nothing waits for the models of the engine, neither a message nor a choice: the usual
// engine is opened outside at the start, and another one as soon as its name is known.
func TestAMessageWhileTheModelsAreRead(t *testing.T) {
	for name, choose := range map[string]bool{"the usual model": false, "another model": true} {
		t.Run(name, func(t *testing.T) {
			s := &starting{}
			needs := s.needs()
			needs.Conversation.Engines = func(context.Context) ([]web.Engine, error) {
				e := web.Engine{ID: "claude", Coming: "Reading its models."}
				if choose {
					e.Models = []web.Model{{ID: "opus"}, {ID: "sonnet"}}
				}
				return []web.Engine{e}, nil
			}
			s.open, s.at = web.Message{Engine: "claude"}, time.Now().Add(startTakes)
			_, p := openWith(t, needs)
			if choose {
				p.shows("conversation.facts.model.options.1.id", "sonnet")
				p.says(p.press(fields{"action": "model", "value": "sonnet"}), "done")
			}
			time.Sleep(2 * time.Second)
			s.firstWord(p)
			if n := len(s.heard()); n > 0 != choose {
				t.Errorf("told %d times", n)
			}
		})
	}
}

// An old conversation has its engine again as soon as it is opened.
func TestAnOldConversationIsReadyWhenItIsOpened(t *testing.T) {
	s := &starting{}
	needs := s.needs()
	needs.Conversation.GoesOn = func(string) (web.GoesOn, bool) {
		return web.GoesOn{Engine: "claude", Model: "sonnet"}, true
	}
	_, p := openWith(t, needs)
	p.shows("conversation.facts.can.two", true)
	p.says(p.json("POST", "/api/conversation", fields{"action": "resume", "target": "kept-1"}), "done")
	time.Sleep(startTakes + soon/2)
	s.firstWord(p)
	if m := s.heard(); m[len(m)-1].Conversation != "kept-1" || m[len(m)-1].Model != "sonnet" {
		t.Errorf("told %+v", m)
	}
}

// What is told is what a message goes out with, once for each choice, and not while a
// reply runs.
func TestWhatIsToldToGetReady(t *testing.T) {
	t.Parallel()
	o := &pairs{}
	needs := o.needs()
	var mu sync.Mutex
	var told []web.Message
	needs.Conversation.GetReady = func(m web.Message) { mu.Lock(); defer mu.Unlock(); told = append(told, m) }
	engines := needs.Conversation.Engines
	needs.Conversation.Engines = func(ctx context.Context) ([]web.Engine, error) {
		all, err := engines(ctx)
		all[0].Modes = []web.Mode{{ID: "ask", Name: "Ask", Start: true}, {ID: "plan", Name: "Plan"}}
		return all, err
	}
	needs.Conversation.Copy = func(string, string) (web.Copied, error) { return web.Copied{ID: "kept-2"}, nil }
	_, p := openWith(t, needs)
	p.shows("conversation.facts.can.two", true)
	count := 0
	// next is the one new thing that was told, and it is what m says.
	next := func(m web.Message) {
		t.Helper()
		count++
		p.waitFor("it to be told", func() bool { mu.Lock(); defer mu.Unlock(); return len(told) >= count })
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		got := told[len(told)-1]
		var second web.Voice
		if got.Second != nil {
			second = *got.Second
		}
		want := web.Voice{}
		if m.Second != nil {
			want = *m.Second
		}
		got.Second, m.Second = nil, nil
		if len(told) != count || got.Conversation != m.Conversation || got.Engine != m.Engine || got.Model != m.Model || got.Effort != m.Effort || got.Mode != m.Mode || second != want {
			t.Fatalf("told %d times, not %d, and last %+v with %+v, not %+v with %+v", len(told), count, got, second, m, want)
		}
	}
	time.Sleep(50 * time.Millisecond) // the usual one is not told: nobody chose it
	p.says(p.press(fields{"action": "mode", "provider": "claude", "value": "plan"}), "done")
	next(web.Message{Engine: "claude", Model: "opus", Effort: "low", Mode: "plan"})
	p.says(p.press(fields{"action": "level", "value": "high"}), "done")
	next(web.Message{Engine: "claude", Model: "opus", Effort: "high", Mode: "plan"})
	p.says(p.press(fields{"action": "model", "value": "nothing"}), "refused")

	// A pick during a reply is told after it. The message itself, and what the engine
	// tells of its mode, are no new choice.
	p.sendTo(o, "Look")
	o.say(words("I look.", false), web.Event{Kind: web.ModeChanged, Mode: "ask"})
	p.says(p.press(fields{"action": "model", "value": "sonnet"}), "done")
	time.Sleep(50 * time.Millisecond)
	o.say(finished(false))
	o.end()
	next(web.Message{Conversation: "kept-1", Engine: "claude", Model: "sonnet", Mode: "ask"})
	p.sendTo(o, "And more")
	o.say(finished(false))
	o.end()
	p.shows("console.run", "ready")

	// Two models of one engine, and the two of them the other way round.
	p.says(p.press(fields{"action": "second", "value": "add"}), "done")
	next(web.Message{Conversation: "kept-1", Engine: "claude", Model: "sonnet", Mode: "ask", Second: &web.Voice{Engine: "codex", Model: "gpt"}})
	p.says(p.press(fields{"action": "model", "provider": "claude", "value": "opus", "seat": "second"}), "done")
	next(web.Message{Conversation: "kept-1", Engine: "claude", Model: "sonnet", Mode: "ask", Second: &web.Voice{Engine: "claude", Model: "opus", Effort: "low"}})
	p.says(p.press(fields{"action": "swap"}), "done")
	swapped := web.Message{Conversation: "kept-1", Engine: "claude", Model: "opus", Effort: "low", Mode: "ask", Second: &web.Voice{Engine: "claude", Model: "sonnet"}}
	next(swapped)
	if o.mu.Lock(); o.lead.Model != "opus" || o.second == nil || o.second.Model != "sonnet" {
		t.Errorf("kept after the swap: %+v and %+v", o.lead, o.second)
	}
	o.mu.Unlock()
	if m := p.sendTo(o, "Who leads?"); m.Model != "opus" || m.Second == nil || m.Second.Model != "sonnet" {
		t.Errorf("sent after the swap: %+v with %+v", m, m.Second)
	}
	o.say(finished(false), finished(true))
	o.end()
	p.shows("console.run", "ready")

	// A copy is told once, with the models that it goes on with.
	p.says(p.json("POST", "/api/conversation", fields{"action": "copy", "target": at(p.json("GET", "/api/board", nil), "conversation.id")}), "done")
	swapped.Conversation = "kept-2"
	next(swapped)
	p.says(p.json("POST", "/api/conversation", fields{"action": "new"}), "done")
	p.waitFor("a new one", func() bool { mu.Lock(); defer mu.Unlock(); return told[len(told)-1].Conversation == "" })
}

// Models that are told while more is still being read are not the last word: the page asks
// on, and does not say that they have no thinking levels.
func TestMoreModelsCome(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Conversation.Start = func() (engine, model, effort string) { return "claude", "opus", "high" }
	var told []web.Message
	more := make(chan bool)
	needs.Conversation.GetReady = func(m web.Message) { told = append(told, m) }
	needs.Conversation.Engines = func(context.Context) ([]web.Engine, error) {
		select {
		case <-more:
			levels := []web.Effort{{ID: "low"}, {ID: "high"}}
			return []web.Engine{{ID: "claude", Models: []web.Model{{ID: "opus", Efforts: levels}, {ID: "haiku", Effort: "low", Efforts: levels}}}}, nil
		default:
			return []web.Engine{{ID: "claude", Models: []web.Model{{ID: "opus"}, {ID: "haiku"}}, Coming: "Reading its models."}}, nil
		}
	}
	w, p := openWith(t, needs)
	p.shows("conversation.facts.model.options.1.id", "haiku")
	p.says(p.press(fields{"action": "model", "value": "haiku"}), "done")
	p.shows("conversation.facts.model.current", "haiku")
	facts := p.json("GET", "/api/board", nil)
	if options := at(facts, "conversation.facts.level.options"); options != nil {
		t.Errorf("it knows the levels already: %v", options)
	}
	close(more)
	p.shows("conversation.facts.level.options.1.id", "high")
	p.shows("conversation.facts.level.current", "high") // chosen before it was known
	w.Close()
	if len(told) == 0 || told[len(told)-1].Model != "haiku" || told[len(told)-1].Effort != "high" {
		t.Errorf("told %+v", told)
	}
}
