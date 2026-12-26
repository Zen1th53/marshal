package conversation

import (
	"context"
	"strings"
	"testing"
)

func TestWhatWasLeftOpenIsSettled(t *testing.T) {
	var opened []EngineChoice
	engine := scripted(Event{Kind: Finished})
	engine.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		opened = append(opened, c)
		return "s", nil
	}
	start := EngineChoice{Engine: "codex", Model: "luna", Effort: "low"}
	h := connected(Needs{Engine: engine, Store: memoryStore(), Start: func() EngineChoice { return start }})
	// say sends a message and returns its conversation and what is open for it now.
	say := func(m Message) (string, EngineChoice) {
		t.Helper()
		m.Text = "Go"
		all := rest(t, h.Take(context.Background(), m))
		if last := all[len(all)-1]; last.Kind != Finished {
			t.Fatalf("last event: %+v", last)
		}
		return all[0].Conversation, opened[len(opened)-1]
	}

	id, got := say(Message{})
	want := EngineChoice{Engine: "codex", Model: "luna", Effort: "low", Conversation: id}
	if got != want {
		t.Fatalf("a new conversation: %+v", got)
	}
	// Another start does not move a conversation that exists.
	start = EngineChoice{Engine: "claude", Model: "opus", Effort: "high"}
	if _, got = say(Message{Conversation: id}); got != want || len(opened) != 1 {
		t.Fatalf("the conversation was moved: %+v", opened)
	}
	// A model is not carried to another engine, nor an effort to another model.
	want = EngineChoice{Engine: "claude", Conversation: id}
	if _, got = say(Message{Conversation: id, Engine: "claude"}); got != want {
		t.Fatalf("another engine: %+v", got)
	}
	other, got := say(Message{Model: "sonnet"})
	if want = (EngineChoice{Engine: "claude", Model: "sonnet", Conversation: other}); got != want {
		t.Fatalf("another model: %+v", got)
	}
}

func TestEngineIsToldWhatIsKnownAndWhatTheMessageIsAbout(t *testing.T) {
	var received []string
	engine := scripted()
	engine.Send = func(_ context.Context, _ Session, m EngineMessage) <-chan Event {
		received = append(received, m.Text)
		out := make(chan Event, 1)
		out <- Event{Kind: Finished}
		close(out)
		return out
	}
	store := memoryStore()
	needs := Needs{Engine: engine, Store: store, KnownFor: func(_, _ string) string { return "Known: deploys are on Mondays." }}
	h := connected(needs)
	id := ""
	say := func(m Message) string {
		t.Helper()
		m.Conversation = id
		id = rest(t, h.Take(context.Background(), m))[0].Conversation
		return received[len(received)-1]
	}
	inOrder := func(text string, parts ...string) {
		t.Helper()
		left := text
		for _, part := range parts {
			_, after, found := strings.Cut(left, part)
			if !found {
				t.Fatalf("%q is missing or in the wrong place in:\n%s", part, text)
			}
			left = after
		}
	}

	inOrder(say(Message{Text: "First", About: "Part: parser"}),
		"You are the Marshal", "Known: deploys", "Part: parser", "The user's message:\n\nFirst")
	if got := say(Message{Text: "Second", About: "Part: lexer"}); !strings.HasPrefix(got, "Part: lexer\n\n") || !strings.HasSuffix(got, "\n\nThe user's message:\n\nSecond") {
		t.Fatalf("a later message:\n%s", got)
	}
	if got := say(Message{Text: "Third"}); !strings.HasSuffix(got, "\n\nThe user's message:\n\nThird") || strings.Contains(got, "Second") {
		t.Fatalf("a plain message:\n%s", got)
	}
	h.Close()
	h = connected(needs) // Marshal is started again
	inOrder(say(Message{Text: "Fourth"}),
		"You are the Marshal", "Known: deploys", "Part: parser", "First", "Part: lexer", "Second", "Third", "The user's message:\n\nFourth")

	c, err := h.Open(id)
	if err != nil || c.Title != "First" || c.Turns[0].Text != "First" || c.Turns[0].About != "Part: parser" {
		t.Fatalf("saved: %+v %v", c, err)
	}
	if found, _ := h.Find("Mondays"); len(found) != 0 {
		t.Fatalf("found what the user never saw: %+v", found)
	}
}

// GoesOn says the same as the whole conversation, also where the last turn is damaged.
func TestGoesOnIsThatOfTheConversation(t *testing.T) {
	store := memoryStore()
	h := connected(Needs{Engine: scripted(Event{Kind: Finished}), Store: store,
		Titles:    func(string, string) (string, string) { return "asked", "asked" },
		TitlesFor: func(engine, account, model string) (string, string) { return "", account + "'s " + model }})
	defer h.Close()
	id := rest(t, h.Take(context.Background(), Message{Text: "one", Engine: "a", Account: "work", Model: "a1"}))[0].Conversation
	rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "two", Model: "a2"}))
	if f := last(t, h, id).Facts; f.Engine != "a" || f.Model != "work's a2" {
		t.Errorf("named by another account: %+v", f)
	}
	same := func(model string) {
		t.Helper()
		c, err := h.Open(id)
		must(t, err)
		now, err := h.GoesOn(id)
		must(t, err)
		if now != c.GoesOn || now.Model != model {
			t.Errorf("%+v, and the conversation says %+v", now, c.GoesOn)
		}
	}
	same("a2")
	must(t, h.SetVoices(id, Voice{Engine: "a", Model: "a3"}, nil))
	same("a3")
	rest(t, h.Take(context.Background(), Message{Conversation: id, Text: "three"}))
	must(t, store.Save(Record{Kind: "turn", Key: id + "." + last(t, h, id).ID, Data: []byte("{")}))
	same("a2")
	copied, err := h.Copy(id, "")
	must(t, err)
	if now, err := h.GoesOn(copied.ID); err != nil || now != copied.GoesOn {
		t.Errorf("a copy: %+v %v", now, err)
	}
	if _, err := h.GoesOn("none"); err == nil {
		t.Error("a conversation that is not there goes on")
	}
}
