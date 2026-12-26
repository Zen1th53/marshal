package conversation

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAModelChosenInOneWindowCountsInAll(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	ends := func(place string, n int) string {
		text, s := d.got(t, place, n)
		s.reply("Yes.")
		return text
	}
	events := h.Take(context.Background(), Message{Text: "one", Engine: "a", Account: "work", Model: "a1", PermissionMode: "ask"})
	ends("lead a", 1)
	id := rest(t, events)[0].Conversation

	news := h.Watch(context.Background())
	must(t, h.SetVoices(id, Voice{Engine: "a", Model: "a2", Effort: "low"}, nil))
	must(t, h.SetVoices(id, Voice{Engine: "a", Model: "a2", Effort: "low"}, nil)) // a window that repeats what it heard
	must(t, h.SetVoices(id, Voice{Engine: "a", Model: "a3"}, nil))
	for n := range 2 {
		select {
		case got := <-news:
			if got.Kind != NewsVoices || got.Conversation != id {
				t.Fatalf("news: %+v", got)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no news number %d", n)
		}
	}
	select {
	case got := <-news:
		t.Fatalf("news of no change: %+v", got)
	case <-time.After(20 * time.Millisecond):
	}
	// The engine goes into another mode meanwhile, and that one stays.
	if !h.ModeMoved(id, "auto") {
		t.Fatal("the mode was not taken")
	}
	c, err := h.Open(id)
	must(t, err)
	if g := c.GoesOn; g.Model != "a3" || g.Effort != "" || g.Account != "work" || g.PermissionMode != "auto" || g.Second != nil {
		t.Fatalf("goes on with %+v", g)
	}
	events = h.Take(context.Background(), Message{Conversation: id, Text: "two"})
	ends("lead a", 2)
	rest(t, events)
	if c, err = h.Open(id); err != nil || c.Turns[1].Model != "a3" || c.Turns[1].Account != "work" || c.Turns[1].PermissionMode != "auto" {
		t.Fatalf("sent with %+v %v", c.Turns[1], err)
	}

	// Two of them, then the roles change: what a window calls for both.
	must(t, h.SetVoices(id, Voice{Engine: "a", Model: "a3"}, &Voice{Engine: "b", Model: "b1"}))
	must(t, h.SetVoices(id, Voice{Engine: "b", Model: "b1"}, &Voice{Engine: "a", Model: "a3"}))
	c, err = h.Open(id)
	must(t, err)
	if g := c.GoesOn; g.Engine != "b" || g.Account != "" || !g.ModeUnknown || g.Second == nil || g.Second.Account != "work" || g.Second.Model != "a3" {
		t.Fatalf("after the change of roles: %+v %+v", g, g.Second)
	}
	if h.SetVoices(id, Voice{Engine: "b", Model: "b1"}, &Voice{Engine: "b", Model: "b1"}) == nil || h.SetVoices(id, Voice{}, nil) == nil {
		t.Fatal("a choice that is none was taken")
	}
	h.Close()
}

func TestAnotherEngineAnswersWhereOneIsNotThere(t *testing.T) {
	s := newStage()
	var opened []string
	s.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		opened = append(opened, c.Engine+"/"+c.Model)
		if c.Engine == "gone" {
			return nil, &Failure{Text: "Gone is not installed.", Missing: true}
		}
		return c.Engine, nil
	}
	others := []OtherEngine{{ID: "gone", Title: "Gone, another account", Account: "x"}, {ID: "b", Title: "Engine B"}}
	h := connected(Needs{Engine: s.Engine, Store: memoryStore(), TakeOver: func(string, string) []OtherEngine { return slices.Clone(others) }})
	events := h.Take(context.Background(), Message{Text: "one", Engine: "b", Model: "b2"})
	s.ends <- Event{Kind: Finished}
	id := rest(t, events)[0].Conversation

	events = h.Take(context.Background(), Message{Conversation: id, Text: "two", Engine: "gone"})
	all := until(t, events, Asked)
	q := all[len(all)-1].Question
	if len(q.Choices) != 2 || q.Choices[0].Label != "Go on with Engine B" || !q.Choices[1].No || !strings.HasPrefix(q.Text, "Gone is not installed.\n") {
		t.Fatalf("question: %+v", q)
	}
	must(t, h.Answer(id, q.ID, q.Choices[0].ID))
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	c, err := h.Open(id)
	must(t, err)
	if len(c.Turns[1].Notes) != 0 { // Engine B answered before, so nobody took over
		t.Fatalf("notes: %q", c.Turns[1].Notes)
	}
	if last := c.Turns[1]; last.State != TurnFinished || last.Engine != "b" || last.Model != "b2" || !slices.Equal(opened, []string{"b/b2", "gone/", "b/b2"}) {
		t.Fatalf("opened %v, saved %+v", opened, last)
	}

	// None of them, and nobody else there: it fails, and says that sending again does not help.
	for _, there := range [][]OtherEngine{others, nil} {
		others = there
		events = h.Take(context.Background(), Message{Conversation: id, Text: "three", Engine: "gone"})
		if there != nil {
			all = until(t, events, Asked)
			q = all[len(all)-1].Question
			must(t, h.Answer(id, q.ID, q.Choices[1].ID))
		}
		all = rest(t, events)
		if last := all[len(all)-1]; last.Kind != Failed || !last.Missing || last.Text != "Gone is not installed." {
			t.Fatalf("the end: %+v", last)
		}
	}
	if c, err = h.Open(id); err != nil || !c.Turns[3].Missing {
		t.Fatalf("saved: %+v %v", c.Turns, err)
	}
	h.Close()
}

func TestNobodyThinksWhileTheLimitIsWaitedFor(t *testing.T) {
	s := newStage()
	h := quick(Needs{Engine: s.Engine, Store: memoryStore()})
	h.spare = -time.Hour // waiting is offered, however slow this computer is, and is over at once
	events := h.Take(context.Background(), Message{Text: "one"})
	s.ends <- Event{Kind: Failed, Text: "Limit.", Limit: &Limit{Until: time.Now().Add(time.Hour)}}
	read := func(end EventKind) (last Event) {
		for last.Kind != end {
			if last, _ = next(t, events); last.Kind == Thinking {
				t.Fatal("it is said to think, but the engine said nothing of that")
			}
		}
		return last
	}
	asked := read(Asked)
	must(t, h.Answer(asked.Conversation, asked.Question.ID, "wait"))
	if line := read(Progress); !strings.HasPrefix(line.Text, "Waiting for the limit") {
		t.Fatalf("told: %q", line.Text)
	}
	if line := read(Progress); strings.HasPrefix(line.Text, "Waiting") {
		t.Fatalf("told: %q", line.Text)
	}
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	h.Close()
}

// The engine that takes over comes in the mode that new conversations begin in, not in the
// one that the user had left with it.
func TestAnEngineThatTakesOverGetsNoOldPermissions(t *testing.T) {
	d := newDuo()
	d.StartMode = func(string) (string, error) { return "ask", nil }
	d.TakeOver = func(_, _ string) []OtherEngine { return []OtherEngine{{ID: "b", Title: "B"}} }
	h := connected(d.Needs)
	events := h.Take(context.Background(), Message{Text: "one", Engine: "b", Model: "b2", PermissionMode: "auto"})
	_, s := d.got(t, "lead b", 1)
	s.reply("Yes.")
	id := rest(t, events)[0].Conversation
	events = h.Take(context.Background(), Message{Conversation: id, Text: "two", Engine: "a", PermissionMode: "ask"})
	_, s = d.got(t, "lead a", 1)
	s.says <- Event{Kind: Failed, Text: "Limit.", Limit: &Limit{}}
	all := until(t, events, Asked)
	must(t, h.Answer(id, all[len(all)-1].Question.ID, "engine:b"))
	text, s := d.got(t, "lead b", 2)
	s.reply("Yes.")
	rest(t, events)
	if c, err := h.Open(id); err != nil || !strings.HasPrefix(text, "lead b in ask:") || c.Turns[1].Model != "b2" || c.Turns[1].PermissionMode != "ask" {
		t.Fatalf("it was sent %.40q, saved %+v %v", text, c.Turns[1], err)
	}
	h.Close()
}

func TestAWaitingMessageKeepsItsPermissions(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	events := h.Take(context.Background(), Message{Text: "one", Engine: "a", Model: "a1", PermissionMode: "auto"})
	first, _ := next(t, events)
	_, s := d.got(t, "lead a", 1)
	_, err := h.Queue(Message{Conversation: first.Conversation, Text: "two", Engine: "a", Model: "a1", PermissionMode: "ask"})
	must(t, err)
	must(t, h.SetVoices(first.Conversation, Voice{Engine: "a", Model: "a2", Effort: "low"}, nil))
	s.reply("Yes.")
	rest(t, events)
	text, s := d.got(t, "lead a", 2)
	s.reply("Yes.")
	if !strings.HasPrefix(text, "lead a in ask:") || s.Model != "a2" {
		t.Fatalf("it was sent to %s: %.40q", s.Model, text)
	}
	h.Close()
}

func TestAnEngineThatWasNeverThereIsNotGoneOnFrom(t *testing.T) {
	s := newStage()
	s.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		if c.Engine == "gone" {
			return nil, &Failure{Text: "Gone is not installed.", Missing: true}
		}
		return c.Engine, nil
	}
	h := connected(Needs{Engine: s.Engine, Store: memoryStore(), TakeOver: func(_, _ string) []OtherEngine { return []OtherEngine{{ID: "b", Title: "B"}} }})
	events := h.Take(context.Background(), Message{Text: "one", Engine: "gone"})
	all := until(t, events, Asked)
	must(t, h.Answer(all[0].Conversation, all[len(all)-1].Question.ID, "engine:b"))
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	if c, err := h.Open(all[0].Conversation); err != nil || len(c.Turns[0].Notes) != 0 || c.Turns[0].Engine != "b" {
		t.Fatalf("saved: %+v %v", c.Turns, err)
	}
	h.Close()
}

// A window that has not heard of the choice in another one names the models from before; its
// message goes to those that are chosen. What is chosen again counts.
func TestAWindowThatHasNotHeardOfAChoice(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	defer h.Close()
	n := map[string]int{}
	ends := func(place, words string) string {
		n[place]++
		text, s := d.got(t, place, n[place])
		contains(t, text, words)
		s.reply("Yes.")
		return s.Model
	}
	old := Message{Text: "one", Engine: "a", Model: "a1", Effort: "low", PermissionMode: "ask"}
	events := h.Take(context.Background(), old)
	ends("lead a", "one")
	id := rest(t, events)[0].Conversation
	old.Conversation = id

	must(t, h.SetVoices(id, Voice{Engine: "b", Model: "b1"}, nil))
	old.Text = "two"
	events = h.Take(context.Background(), old)
	_, err := h.Queue(Message{Conversation: id, Text: "three", Engine: "a", Model: "a1"}) // the choice is used up when it goes out
	must(t, err)
	for _, words := range []string{"two", "three"} {
		if model := ends("lead b", words); model != "b1" {
			t.Errorf("%s went to %s", words, model)
		}
	}
	rest(t, events)
	eventually(t, "it is over", func() bool { _, runs := h.Follow(context.Background(), id); return !runs })
	if now := last(t, h, id); now.PermissionMode != "auto" {
		t.Errorf("another engine got the mode %q", now.PermissionMode)
	}

	must(t, h.SetVoices(id, Voice{Engine: "a", Model: "a1", Effort: "low"}, nil))
	old.Text = "four"
	events = h.Take(context.Background(), old)
	ends("lead a", "four")
	rest(t, events)
	if now := last(t, h, id); now.Engine != "a" || now.Effort != "low" || now.PermissionMode != "ask" {
		t.Errorf("what was chosen again: %+v", now)
	}
}

func TestGoneAccountWaitsForAChoice(t *testing.T) {
	engine := scripted(Event{Kind: Finished})
	var opened []string
	engine.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		opened = append(opened, c.Account)
		if c.Account == "gone" {
			return nil, &Failure{Text: "That account is gone.", AccountGone: true}
		}
		return c.Account, nil
	}
	h := connected(Needs{Engine: engine, Store: memoryStore(), TakeOver: func(engine, account string) []OtherEngine {
		if engine != "a" || account != "gone" {
			return nil
		}
		return []OtherEngine{{ID: "a", Account: "work", Title: "Work"}}
	}})
	defer h.Close()
	events := h.Take(context.Background(), Message{Engine: "a", Account: "gone", Model: "small", Text: "one"})
	all := until(t, events, Asked)
	id, q := all[0].Conversation, all[len(all)-1].Question
	if len(opened) != 1 || q.Text != "That account is gone.\nWhich account or engine should answer your message instead?" ||
		len(q.Choices) != 2 || q.Choices[0].Label != "Go on with Work" || !q.Choices[1].No {
		t.Fatalf("opened %q, asked %+v", opened, q)
	}
	must(t, h.Answer(id, q.ID, q.Choices[0].ID))
	rest(t, events)
	if got := last(t, h, id); len(opened) != 2 || opened[1] != "work" || got.State != TurnFinished || got.Account != "work" || got.Model != "small" || got.AccountGone {
		t.Fatalf("opened %q, saved %+v", opened, got)
	}
}

func TestGoneAccountWithoutAnAlternative(t *testing.T) {
	h := connected(Needs{Engine: scripted(Event{Kind: Failed, Text: "That account is gone.", AccountGone: true}), Store: memoryStore()})
	defer h.Close()
	all := rest(t, h.Take(context.Background(), Message{Text: "one", Engine: "a", Account: "gone"}))
	if end := all[len(all)-1]; end.Kind != Failed || !end.AccountGone || !last(t, h, end.Conversation).AccountGone {
		t.Fatalf("events: %+v", all)
	}
}
