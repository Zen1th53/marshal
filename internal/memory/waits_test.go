package memory

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// An engine cannot see which buttons a window has, so nothing that it reads may
// lead it to describe one.
func TestEnginesAreNotToldOfButtons(t *testing.T) {
	h := connected()
	kept(t, h, "Port", "It is 8080.")
	answer := func(method, params string) string {
		t.Helper()
		return asked(t, h, method, params)
	}
	propose := func(title, replaces string) string {
		return answer("tools/call", fmt.Sprintf(`{"name":"memory_remember","arguments":{"title":%q,"body":"On Mondays.","kind":"fact","replaces":%q}}`, title, replaces))
	}
	for _, said := range []string{
		answer("initialize", "{}"), answer("tools/list", "{}"), must[string](t)(h.ForNewSession(3000)),
		propose("Shipping day", ""), propose("Shipping", "Port"), propose("Ships", "No such note"),
	} {
		for _, word := range []string{"click", " card", "Keep", "Drop"} {
			if strings.Contains(said, word) {
				t.Errorf("%q in: %s", word, said)
			}
		}
	}
	if said := propose("Day", ""); !strings.Contains(said, "not remembered yet") || !strings.Contains(said, "do not name a button") {
		t.Error(said)
	}
}

// The card of another window can still stand there after the answer.
func TestALateAnswerToAProposalThatReplacedOne(t *testing.T) {
	h := connected()
	old := kept(t, h, "Port", "It is 8080.")
	c, err := h.book.Propose("Port", "It is 9090.", "fact", "agent", "c1", old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ChooseSeen(c.ID, "keep", c.Changed); err != nil {
		t.Fatal(err)
	}
	for _, choice := range []string{"drop", "keep"} {
		if err := h.ChooseSeen(c.ID, choice, c.Changed); err == nil || !strings.Contains(err.Error(), "already answered") {
			t.Errorf("%s: %v", choice, err)
		}
	}
	if now := one(t, h); now.Body != "It is 9090." {
		t.Error(now)
	}

	c2 := must[Memory](t)(h.Propose(Text{"Ships", "On Mondays.", Fact}, Agent, "c1"))
	if h.ChooseSeen(c2.ID, drop, time.Time{}) != nil || h.ChooseSeen(c2.ID, drop, time.Time{}) != nil {
		t.Error("dropping twice is an error")
	}
}

func TestAWindowHearsWhatChangedElsewhere(t *testing.T) {
	h := connected()
	// A damaged memory must not make it deaf.
	if err := h.needs.Store.Put(Record{Kind: "memory", Key: "bad", Bytes: []byte("{")}); err != nil {
		t.Fatal(err)
	}
	elsewhere := New()
	elsewhere.Connect(h.needs)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changed := h.signals(ctx, time.Millisecond, h.waitingNow)
	hears := func(what string) {
		t.Helper()
		select {
		case <-changed:
		case <-time.After(5 * time.Second):
			t.Fatal("not heard:", what)
		}
	}
	m := must[Memory](t)(elsewhere.Propose(Text{"Ships", "On Mondays.", Fact}, Agent, "c1"))
	hears("a proposal")
	if err := elsewhere.ChooseSeen(m.ID, "keep", time.Time{}); err != nil {
		t.Fatal(err)
	}
	hears("the answer")
	select {
	case <-changed:
		t.Fatal("a signal without a change")
	case <-time.After(30 * time.Millisecond):
	}
	cancel()
	select {
	case _, open := <-changed:
		if open {
			t.Fatal("a signal without a change")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not closed")
	}
}

// What was done in one window must show in the other, not only what waits.
func TestAWindowHearsOfEveryChange(t *testing.T) {
	h := connected()
	elsewhere := New()
	elsewhere.Connect(h.needs)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changed := h.signals(ctx, time.Millisecond, h.allNow)

	var m Memory
	for _, step := range []struct {
		what string
		do   func() error
	}{
		{"one written down in the terminal, proposed and kept at once", func() (err error) {
			if m, err = elsewhere.Propose(Text{"Ships", "On Mondays.", Fact}, User, ""); err != nil {
				return err
			}
			return elsewhere.ChooseSeen(m.ID, "keep", time.Time{})
		}},
		{"another text", func() error { return elsewhere.EditSeen(m.ID, Text{"Ships", "On Fridays.", Fact}, time.Time{}) }},
		{"what engines tell each other", func() error { return elsewhere.Tell("", "played", false) }},
		{"a forgotten one", func() error { return elsewhere.Forget(m.ID, "", time.Time{}) }},
	} {
		before := h.allNow()
		if err := step.do(); err != nil {
			t.Fatal(step.what, err)
		}
		if slices.Equal(before, h.allNow()) { // also when nothing looked in between
			t.Error("looks the same as before:", step.what)
		}
		select {
		case <-changed:
		case <-time.After(5 * time.Second):
			t.Fatal("not heard:", step.what)
		}
		for quiet := false; !quiet; { // the first step can be heard twice
			select {
			case <-changed:
			case <-time.After(30 * time.Millisecond):
				quiet = true
			}
		}
	}
}

// The second of two models can save nothing, so it must not be told to. It may have the
// tool to look with, or none.
func TestTheSecondIsToldThatItSavesNothing(t *testing.T) {
	h := connected()
	check := func(limit int) string {
		t.Helper()
		text := must[string](t)(h.ForSecond(limit))
		if strings.Contains(strings.ReplaceAll(text, "If you have the tool memory_recall, it", ""), "memory_re") {
			t.Errorf("a tool is named as if it were there: %s", text)
		}
		if n := utf8.RuneCountInString(text); n > limit {
			t.Errorf("%d characters, but %d are allowed", n, limit)
		}
		return text
	}
	if text := check(3000); !strings.Contains(text, "You cannot save anything in it") || !strings.Contains(text, "nothing to look up yet") {
		t.Error(text)
	}
	for i := range 20 {
		kept(t, h, fmt.Sprint("Rule ", i), strings.Repeat("Prices are kept in cents. ", 10))
	}
	if text := check(3000); !strings.Contains(text, "The user confirmed each note") || !strings.Contains(text, "More notes are kept than fit here.") {
		t.Error(text)
	}
	for limit := 200; limit < 1200; limit += 50 {
		check(limit)
	}
}

// The second of two models looks in the memory with a server that saves nothing.
func TestToolsThatOnlyRead(t *testing.T) {
	h := connected()
	kept(t, h, "Port", "It is 8080.")
	start := must[Start](t)(h.ToolsStartReading("/a project"))
	folder, conversation, ok := ToolsStarted(start.Args)
	if usual := must[Start](t)(h.ToolsStart("/a project", "c1")); !ok || folder != "/a project" || start.Name != usual.Name {
		t.Fatal(start)
	}
	ask := func(conversation, method, params string) string {
		t.Helper()
		var out strings.Builder
		message := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params)
		if err := h.ServeTools(t.Context(), conversation, strings.NewReader(message), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	const remember = `{"name":"memory_remember","arguments":{"title":"Day","body":"On Mondays.","kind":"fact"}}`
	if said := ask(conversation, "initialize", "{}") + ask(conversation, "tools/list", "{}"); !strings.Contains(said, `"name":"memory_recall"`) || strings.Contains(said, "memory_remember") {
		t.Error(said)
	}
	if found := ask(conversation, "tools/call", `{"name":"memory_recall","arguments":{"question":"Which port?"}}`); !strings.Contains(found, "8080") {
		t.Error(found)
	}
	if said := ask(conversation, "tools/call", remember); !strings.Contains(said, `"error"`) || len(must[[]Candidate](t)(h.Waiting())) != 0 {
		t.Error("it saved something:", said)
	}
	if said := ask("", "tools/call", remember); len(must[[]Candidate](t)(h.Waiting())) != 1 {
		t.Error("a worker cannot propose any more:", said)
	}
}
