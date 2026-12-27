package memory

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestCopyIsNotToldWhatItLeft(t *testing.T) {
	h := connected()
	day := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	h.needs.Conversations = func(most int) ([]Talk, error) {
		var all []Talk
		for i, id := range []string{"third", "second", "first", "other"} { // the newest first
			all = append(all, Talk{ID: id, Last: day.Add(-time.Duration(i) * time.Hour), Turns: []TalkTurn{{Engine: "claude", Asked: "Ask", Answered: "the " + id + " way"}}})
		}
		return all[:min(most, len(all))], nil
	}
	from := map[string]string{"third": "second", "second": "first"}
	told := func(conversation string) (ways string) {
		t.Helper()
		text := must[string](t)(h.LastConversations(conversation, "claude", 4000))
		for _, id := range []string{"third", "second", "first", "other"} {
			if strings.Contains(text, "the "+id+" way") {
				ways += id + " "
			}
		}
		return ways
	}
	if got := told("third"); got != "second first other " {
		t.Fatal("without CopiedFrom:", got)
	}
	h.needs.CopiedFrom = func(id string) string { return from[id] }
	for conversation, want := range map[string]string{
		"third":  "other ", // a copy of a copy
		"second": "third other ",
		"first":  "third second other ",
		"new":    "third second first other ",
		"":       "third second first other ",
	} {
		if got := told(conversation); got != want {
			t.Errorf("%q is told %q, not %q", conversation, got, want)
		}
	}
	from["first"] = "third" // damaged records must not hang a message
	if got := told("third"); got != "other " {
		t.Error("in a circle:", got)
	}
}

func TestLastConversationsAreTold(t *testing.T) {
	h := connected()
	if text := must[string](t)(h.LastConversations("", "codex", 4000)); text != "" {
		t.Fatal("nobody tells conversations, and still:", text)
	}
	day := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	h.needs.Conversations = func(int) ([]Talk, error) {
		return []Talk{
			{"c1", "Login form", day, []TalkTurn{{Engine: "claude", Asked: "Build the login form", Answered: "Done: login.go"}, {Engine: "codex", Asked: "Test it", Answered: strings.Repeat("log ", 900) + "all green"}}},
			{"c2", "Parser", day.Add(time.Hour), []TalkTurn{{Engine: "codex", Asked: "Fix the parser", Answered: "Fixed in parse.go"}}},
			{"c3", "Now", day.Add(2 * time.Hour), []TalkTurn{{Engine: "claude", Asked: "No answer yet", Answered: ""}}},
		}, nil
	}
	told := func(conversation, engine string) string {
		t.Helper()
		return must[string](t)(h.LastConversations(conversation, engine, 4000))
	}
	text := told("", "claude")
	if !strings.Contains(text, "all green") || strings.Contains(text, "No answer yet") || strings.Index(text, "Parser") > strings.Index(text, "Login form") {
		t.Fatal(text)
	}
	if text := told("c2", "claude"); strings.Contains(text, "Parser") {
		t.Fatal("a conversation is told about itself:", text)
	}
	for limit := range 1500 {
		if text := must[string](t)(h.LastConversations("", "claude", limit)); utf8.RuneCountInString(text) > limit {
			t.Fatalf("limit %d is passed", limit)
		}
	}

	if err := h.Tell("codex", "claude", false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(told("", "codex"), "login") || !strings.Contains(told("", "claude"), "login") || strings.Contains(told("", ""), "login") {
		t.Fatal("the choice for one engine does not hold")
	}
	if err := h.Tell("", "codex", false); err != nil {
		t.Fatal(err)
	}
	if text := told("", "claude"); strings.Contains(text, "arse") || !strings.Contains(text, "login.go") {
		t.Fatal(text)
	}
	if len(must[[]Hidden](t)(h.NotTold())) != 2 {
		t.Fatal("two choices were made")
	}
	for _, author := range []string{"claude", "codex"} {
		if err := h.Tell("", author, true); err != nil {
			t.Fatal(err)
		}
	}
	if len(must[[]Hidden](t)(h.NotTold())) != 0 || told("", "codex") != text {
		t.Fatal("not told again")
	}
}
