package terminal

import (
	"context"
	"testing"
)

// levelled is a user with two models whose usual efforts are not the same.
func levelled() (*world, Needs, chan Next) {
	w, needs := joined()
	levels := []Effort{{"medium", "Medium"}, {"high", "High"}}
	needs.Engines = func(context.Context) ([]Engine, Choice, error) {
		return []Engine{{ID: "one", Name: "Engine One", Usual: "big", Models: []Model{
			{ID: "big", Name: "Big", Levels: levels, UsualEffort: "high"},
			{ID: "middle", Name: "Middle", Levels: levels, UsualEffort: "medium"},
			{ID: "little", Name: "Little"}}}}, Choice{}, nil
	}
	ready := make(chan Next, 8)
	needs.GetReady = func(_ context.Context, n Next) { ready <- n }
	return w, needs, ready
}

// The effort in the last line is the one that is got ready and sent, also when only the
// model was chosen.
func TestShownEffortIsSent(t *testing.T) {
	w, needs, ready := levelled()
	s := sit(t, needs)
	s.sees("Engine One Big High")
	s.menu("Model and effort")
	s.tap("Middle")
	s.lastHas("Engine One Middle Medium")
	if n := <-ready; n.Lead != (Choice{EngineID: "one", ModelID: "middle", Effort: "medium"}) {
		t.Errorf("got ready %+v", n)
	}
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.sent(s.say(w, "build it"), "", "one", "middle", "medium")
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
}

// A conversation in which nobody chose anything goes on with what it began with when the
// usual changes, and the last line says the same.
func TestUsualIsHeld(t *testing.T) {
	w, needs, _ := levelled()
	engines, usual := needs.Engines, make(chan string, 1)
	usual <- "big"
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		all, _, _ := engines(ctx)
		all[0].Usual = <-usual
		usual <- all[0].Usual
		return all, Choice{}, nil
	}
	s := sit(t, needs)
	s.sees("Engine One Big High")
	s.sent(s.say(w, "first"), "", "one", "big", "high")
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
	<-usual
	usual <- "middle"
	s.menu("Model and effort") // asks for the engines again
	s.until("know the new usual", func() bool {
		return s.within(func(w *window) bool { return w.engines[0].Usual == "middle" })
	})
	s.sees("● Big")
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.lastHas("Engine One Big High")
	w.stream = make(chan Event)
	s.sent(s.say(w, "second"), "c1", "one", "big", "high")
	s.ends(w, Event{Kind: Finished})
	s.menu("Model and effort")
	s.tap("  Middle") // it does not take over an effort that nobody chose
	s.lastHas("Engine One Middle Medium")
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.sent(s.say(w, "third"), "c1", "one", "middle", "medium")
	s.ends(w, Event{Kind: Finished})
}

// A new conversation begins with what is usual then, not with what the last one was held with.
func TestNewConversationTakesTheUsual(t *testing.T) {
	w, needs, _ := levelled()
	s := sit(t, needs)
	s.sees("Engine One Big High")
	s.say(w, "first")
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
	s.post(func(w *window) { w.newConversation() })
	s.until("begin anew", func() bool {
		return s.within(func(w *window) bool { return w.main.conversation == "" && w.picks == 0 && w.choice == Choice{} })
	})
}

// An effort that a model does not have is neither shown nor sent; while it is not known
// which ones there are, it stays.
func TestEffortOfAnotherModel(t *testing.T) {
	_, needs, _ := levelled()
	engines, _, _ := needs.Engines(context.Background())
	w := &window{engines: engines}
	for model, want := range map[string]string{"middle": "medium", "little": "", "unknown": "max"} {
		if c := w.whole(Choice{EngineID: "one", ModelID: model, Effort: "max"}); c.Effort != want {
			t.Errorf("%s has %q", model, c.Effort)
		}
	}
	w.engines[0].Coming = true
	if c := w.whole(Choice{EngineID: "one", ModelID: "little", Effort: "max"}); c.Effort != "max" {
		t.Errorf("it is lost before the efforts are known: %+v", c)
	}
}

func TestNewConversationKeepsChosenModel(t *testing.T) {
	w, needs, _ := levelled()
	s := sit(t, needs)
	s.sees("Engine One Big High")
	s.say(w, "first")
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
	s.menu("Model and effort")
	s.tap("Middle", "[ Close ]")
	s.lastHas("Engine One Middle Medium")
	s.sent(s.say(w, "use it"), "c1", "one", "middle", "medium")
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
	s.tap("[ New conversation ]")
	s.sees("A new conversation")
	s.lastHas("Engine One Middle Medium")
	s.sent(s.say(w, "next"), "", "one", "middle", "medium")
	s.ends(w, Event{Kind: Finished, Conversation: "c2"})
}

func TestNewConversationAfterPageChoice(t *testing.T) {
	w, needs, _ := levelled()
	engines := needs.Engines
	var saved kept[Choice]
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		all, _, err := engines(ctx)
		return all, saved.get(), err
	}
	s := sit(t, needs)
	s.sees("Engine One Big High")
	s.menu("Model and effort")
	s.tap("Middle", "[ Close ]")
	s.sent(s.say(w, "first"), "", "one", "middle", "medium")
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
	saved.set(Choice{EngineID: "one", ModelID: "little"})
	s.tap("[ New conversation ]")
	s.sees("A new conversation")
	s.sees("Engine One Little")
	s.sent(s.say(w, "next"), "", "one", "little", "")
	s.ends(w, Event{Kind: Finished, Conversation: "c2"})
}
