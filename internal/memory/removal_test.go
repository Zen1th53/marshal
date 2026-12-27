package memory

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRemovedNotesStayOutOfConversations(t *testing.T) {
	needs := Needs{Store: inMemory(), Conversations: func(int) ([]Talk, error) {
		return []Talk{
			{ID: "source", Title: "Warehouse", Turns: []TalkTurn{{"first", "Where is it?", "In the west district."}}},
			{ID: "copy", Title: "TOSH-7781", Turns: []TalkTurn{{"second", "Where?", "See the title."}}},
			{ID: "earlier", Turns: []TalkTurn{{"first", "Call 5528", "Previously 4417."}}},
			{ID: "later", Turns: []TalkTurn{{"second", "Which extension?", "6641"}}},
			{ID: "safe", Turns: []TalkTurn{{"first", "Build", "Tests passed."}}},
		}, nil
	}}
	h := New()
	h.Connect(needs)
	p := must[Memory](t)(h.Propose(Text{"Warehouse TOSH-7781", "Use TOSH-7781 in documents.", Fact}, Agent, "source"))
	if err := h.ChooseSeen(p.ID, drop, p.Changed); err != nil {
		t.Fatal(err)
	}
	m := kept(t, h, "Guard", "Extension 4417")
	if err := h.EditSeen(m.ID, Text{"Guard", "Extension 5528", Fact}, m.Changed); err != nil {
		t.Fatal(err)
	}
	if err := h.EditSeen(m.ID, Text{"Guard", "Extension 6641", Fact}, one(t, h).Changed); err != nil {
		t.Fatal(err)
	}
	if err := h.BringBack(m.ID, one(t, h).Changed); err != nil {
		t.Fatal(err)
	}
	if err := h.Forget(m.ID, "", one(t, h).Changed); err != nil {
		t.Fatal(err)
	}
	reopened := New()
	reopened.Connect(needs)
	for _, reader := range []string{"first", "second", ""} {
		text := must[string](t)(reopened.LastConversations("new", reader, 4000))
		if !strings.Contains(text, "Tests passed.") || strings.Contains(text, "west district") || strings.Contains(text, "7781") || strings.Contains(text, "4417") || strings.Contains(text, "5528") || strings.Contains(text, "6641") {
			t.Errorf("%q heard %s", reader, text)
		}
	}
}

func TestRemovedNotesStayOutOfEngineViews(t *testing.T) {
	h := connected()
	kept(t, h, "Build", "Use the stable release.")
	p := must[Memory](t)(h.Propose(Text{"Warehouse TOSH-7781", "West district", Fact}, Agent, "source"))
	m := kept(t, h, "Guard 4417", "North gate")
	_, cursor, err := h.Since(Told{}, "source", 6000)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ChooseSeen(p.ID, drop, p.Changed); err != nil {
		t.Fatal(err)
	}
	if err := h.Forget(m.ID, "", m.Changed); err != nil {
		t.Fatal(err)
	}
	if got := one(t, h); got.Title != "Build" {
		t.Fatal(got)
	}
	news, _, err := h.Since(cursor, "source", 6000)
	if err != nil {
		t.Fatal(err)
	}
	intro, titles, err := h.Introduction(6000)
	if err != nil || len(titles) != 1 || titles[0] != "Build" {
		t.Fatal(titles, err)
	}
	for path, text := range map[string]string{
		"introduction": intro,
		"updates":      news,
		"second":       must[string](t)(h.ForSecond(6000)),
		"worker":       must[Found](t)(h.Recall("Warehouse Guard Build", 6000)).Text,
		"tool":         asked(t, h, "tools/call", `{"name":"memory_recall","arguments":{"question":""}}`),
		"export":       string(must[[]byte](t)(h.WriteFile())),
	} {
		if text == "" || path != "updates" && !strings.Contains(text, "stable release") {
			t.Errorf("%s missing result: %s", path, text)
		}
		for _, word := range []string{"Warehouse", "7781", "West district", "Guard", "4417", "North gate"} {
			if strings.Contains(text, word) {
				t.Errorf("%s repeated %q", path, word)
			}
		}
	}
}

func TestRemovedWordingsOutlastHistory(t *testing.T) {
	h := connected()
	m := kept(t, h, "Delivery", "The depot is in Chilonzor.")
	for i := range 22 {
		if err := h.EditSeen(m.ID, Text{"Delivery", fmt.Sprintf("Location %d", i), Fact}, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Forget(m.ID, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	h.needs.Conversations = func(int) ([]Talk, error) {
		return []Talk{{ID: "other", Turns: []TalkTurn{{"first", "Where?", "Chilonzor"}}}}, nil
	}
	check := func() {
		t.Helper()
		if got := must[string](t)(h.LastConversations("new", "second", 4000)); got != "" {
			t.Error(got)
		}
	}
	check()
	for range 201 {
		p := must[Memory](t)(h.Propose(Text{"Mode", "Night", Fact}, Agent, ""))
		if err := h.ChooseSeen(p.ID, drop, p.Changed); err != nil {
			t.Fatal(err)
		}
	}
	check()
}

func TestFilterForConversationReplay(t *testing.T) {
	h := connected()
	h.needs.CopiedFrom = func(id string) string {
		if id == "copy" {
			return "source"
		}
		return ""
	}
	p := must[Memory](t)(h.Propose(Text{"Warehouse", "Use west depot.", Fact}, Agent, "source"))
	if err := h.ChooseSeen(p.ID, drop, p.Changed); err != nil {
		t.Fatal(err)
	}
	allow, err := h.ConversationFilter()
	if err != nil {
		t.Fatal(err)
	}
	if allow("copy", "Unrelated reply") || allow("another", "Use WEST depot!") || !allow("another", "Build passed") {
		t.Fatal("unsafe replay filter")
	}
}

func TestRemovedValuesInShortReplies(t *testing.T) {
	h := connected()
	m := kept(t, h, "Paint", "Use blue for the trim. Code 4417.")
	if err := h.Forget(m.ID, "", m.Changed); err != nil {
		t.Fatal(err)
	}
	allow, err := h.ConversationFilter()
	if err != nil {
		t.Fatal(err)
	}
	for _, answer := range []string{"Blue.", "Code=4417", "**4417**"} {
		if allow("other", answer) {
			t.Error("repeated", answer)
		}
	}
	if !allow("other", "Run the tests") {
		t.Error("unrelated answer hidden")
	}
}
