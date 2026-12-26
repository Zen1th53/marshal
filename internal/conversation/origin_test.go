package conversation

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// opening is a stage that notes what is opened, and resumes what is not gone.
func opening(gone *bool) (*stage, *[]EngineChoice) {
	s, opened := newStage(), &[]EngineChoice{}
	s.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		*opened = append(*opened, c)
		return c, nil
	}
	s.Resumed = func(s Session) bool { return s.(EngineChoice).Resume != "" && !*gone }
	s.Key = func(s Session) string { return "own" }
	return s, opened
}

// A conversation that the user had with an engine itself goes on in a copy of the
// engine's session, and whoever cannot know it is told so, and the user too.
func TestGoesOnFromWhatOnlyTheEngineKnows(t *testing.T) {
	gone := true
	s, opened := opening(&gone)
	needs := Needs{Engine: s.Engine, Store: memoryStore(),
		TitlesFor: func(engine, _, _ string) (string, string) { return map[string]string{"a": "Engine A"}[engine], "" }}
	h := connected(needs)
	origin := &Origin{Engine: "a", Account: "2", Session: "theirs", Title: "The garden"}

	// It is not there: nothing is sent.
	all := rest(t, h.Take(context.Background(), Message{Text: "Go on", Engine: "b", Model: "of b", Origin: origin}))
	id, end := all[0].Conversation, all[len(all)-1]
	if end.Kind != Failed || end.Text != `Engine A could not open "The garden" again, so your message was not sent. It may not be there any more.` || len(s.received()) != 0 {
		t.Fatalf("told %+v, sent %q", end, s.received())
	}
	gone = false
	say := func(m Message) (note string) {
		t.Helper()
		m.Conversation = id
		events := h.Take(context.Background(), m)
		s.ends <- Event{Kind: Finished}
		id = rest(t, events)[0].Conversation
		return strings.Join(last(t, h, id).Notes, "|")
	}
	const goesOn = `This goes on from "The garden", which you had with Engine A itself. Only the engine knows what was said there.`
	if note := say(Message{Text: "Again"}); note != goesOn {
		t.Fatalf("note: %q", note)
	}
	if got := s.full[0]; !strings.HasPrefix(got, "You are the Marshal") || !strings.Contains(got, "The user said:\nGo on") || strings.Contains(got, "not known here") {
		t.Fatalf("the engine was told: %s", got)
	}
	if note := say(Message{Text: "More"}); note != "" || strings.Contains(s.full[1], "You are the Marshal") {
		t.Fatalf("told again: %q %s", note, s.full[1])
	}
	first := id

	// After a restart it goes on in its own session.
	h.Close()
	h = connected(needs)
	say(Message{Text: "Later"})
	// Another engine knows nothing of it.
	if note := say(Message{Text: "You?", Engine: "b"}); !strings.HasSuffix(note, " The engine does not know what you said with Engine A itself before this conversation.") {
		t.Fatalf("note: %q", note)
	}
	if got := s.full[3]; !strings.Contains(got, `[Before this, the user talked with Engine A itself, in "The garden". What was said there is not known here.]`+"\nGo on") {
		t.Fatalf("the other engine was told: %s", got)
	}
	// Going back to the first message keeps where it began.
	c, err := h.Open(first)
	must(t, err)
	made, err := h.Copy(first, c.Turns[0].ID)
	must(t, err)
	id = made.ID
	if note := say(Message{Text: "Anew", Engine: "a", Account: "2"}); note != goesOn {
		t.Fatalf("note of the copy: %q", note)
	}
	if got := last(t, h, id); got.Origin == nil || *got.Origin != *origin {
		t.Fatalf("saved in the copy: %+v", got.Origin)
	}

	var got []string
	for _, c := range *opened {
		one := c.Engine + "/" + c.Account + "/" + c.Model + "/" + c.Resume
		if c.ResumeCopy {
			one += " copy"
		}
		got = append(got, one)
	}
	want := []string{"a/2//theirs copy", "a/2//theirs copy", "a/2//own", "b///", "a/2//theirs copy"}
	if !slices.Equal(got, want) {
		t.Fatalf("opened:\n%q\nwant:\n%q", got, want)
	}
}

// Going back to the first message keeps what was said before the conversation.
func TestEmptyCopyKeepsWhatWasBefore(t *testing.T) {
	s := newStage()
	h := connected(Needs{Engine: s.Engine, Store: memoryStore()})
	events := h.Take(context.Background(), Message{Text: "First try", Before: []Said{{User: "Old question", Reply: "Old answer"}}})
	s.ends <- Event{Kind: Finished}
	all := rest(t, events)
	made, err := h.Copy(all[0].Conversation, all[0].Turn)
	must(t, err)
	if c, err := h.Open(made.ID); err != nil || len(c.Turns) != 0 || len(c.Before) != 1 {
		t.Fatalf("the copy: %+v %v", c, err)
	}
	events = h.Take(context.Background(), Message{Conversation: made.ID, Text: "two"})
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	if got := s.full[1]; !strings.Contains(got, "Old answer") || strings.Contains(got, "First try") {
		t.Fatalf("the engine was told: %s", got)
	}
}

// After an older copy of the records was brought back, no session from before is opened
// again.
func TestBroughtBackOpensNoSessionThatKnowsMore(t *testing.T) {
	gone := false
	s, opened := opening(&gone)
	store, unreadable := memoryStore(), false
	load := store.Load
	store.Load = func(kind, key string) (Record, bool, error) {
		if unreadable && kind == broughtBackKind {
			return Record{}, false, errors.New("broken")
		}
		return load(kind, key)
	}
	id := ""
	say := func(text string) {
		t.Helper()
		h := connected(Needs{Engine: s.Engine, Store: store}) // Marshal is started again
		events := h.Take(context.Background(), Message{Conversation: id, Text: text, Engine: "a"})
		s.ends <- Event{Kind: Finished}
		id = rest(t, events)[0].Conversation
		h.Close()
		if text == "two" {
			must(t, h.BroughtBack())
		}
	}
	for _, text := range []string{"one", "two", "three", "four"} {
		say(text)
	}
	unreadable = true
	say("five")
	var got []string
	for _, c := range *opened {
		got = append(got, c.Resume)
	}
	if want := []string{"", "own", "", "own", ""}; !slices.Equal(got, want) {
		t.Fatalf("opened %q, want %q", got, want)
	}
	if !strings.Contains(s.full[2], "The user said:\none") || strings.Contains(s.full[3], "The user said") {
		t.Fatalf("the engine was told:\n%s\n\n%s", s.full[2], s.full[3])
	}
}
