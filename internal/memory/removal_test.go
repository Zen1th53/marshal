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
			{ID: "source", Title: "Warehouse", Turns: []TalkTurn{{Engine: "first", Asked: "Where is it?", Answered: "In the west district."}}},
			{ID: "copy", Title: "TOSH-7781", Turns: []TalkTurn{{Engine: "second", Asked: "Where?", Answered: "See the title."}}},
			{ID: "earlier", Turns: []TalkTurn{{Engine: "first", Asked: "Call 5528", Answered: "Previously 4417."}}},
			{ID: "later", Turns: []TalkTurn{{Engine: "second", Asked: "Which extension?", Answered: "6641"}}},
			{ID: "safe", Turns: []TalkTurn{{Engine: "first", Asked: "Build", Answered: "Tests passed."}}},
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
		if text != "" {
			t.Errorf("%q heard %s", reader, text)
		}
	}
}

func TestRemovedNotesStayOutOfEngineViews(t *testing.T) {
	h := New()
	source := "build"
	h.Connect(Needs{Store: inMemory(), SourceTurns: func(string) ([]string, time.Time) { return []string{source}, time.Time{} }})
	kept(t, h, "Build", "Use the stable release.")
	p := must[Memory](t)(h.Propose(Text{"Warehouse TOSH-77K1", "West district", Fact}, Agent, "source"))
	source = "guard"
	m := kept(t, h, "Guard 44K7", "North gate")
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
		// No number alone: the sum and the times in the file can hold any digits.
		for _, word := range []string{"Warehouse", "77K1", "West district", "Guard", "44K7", "North gate"} {
			if strings.Contains(text, word) {
				t.Errorf("%s repeated %q", path, word)
			}
		}
	}
}

func TestRemovedWordingsOutlastHistory(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: inMemory(), SourceTurns: func(string) ([]string, time.Time) { return []string{"delivery"}, time.Time{} }})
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
		return []Talk{{ID: "other", Turns: []TalkTurn{{Engine: "first", Asked: "Where?", Answered: "Chilonzor", Sources: []string{"other"}, Oldest: time.Now()}}}}, nil
	}
	check := func() {
		t.Helper()
		policy := must[Replay](t)(h.Replay())
		if policy.Allow([]string{"delivery"}, time.Now(), "Translated") || !policy.Allow([]string{"other"}, time.Now(), "Independent") {
			t.Error("lost source permissions")
		}
		if got := must[string](t)(h.LastConversations("new", "second", 4000)); got != "" {
			t.Error(got)
		}
	}
	check()
	pruneDeletions(t, h)
	check()
}

func TestDropPreservesConversationReplay(t *testing.T) {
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
	h.needs.Conversations = func(int) ([]Talk, error) {
		return []Talk{{ID: "source", Title: "Warehouse", Turns: []TalkTurn{{Engine: "first", Asked: "Use west depot.", Answered: "Use west depot. The warehouse moved."}}}}, nil
	}
	check := func() {
		if text := must[string](t)(h.LastConversations("new", "second", 4000)); strings.Count(text, "Use west depot.") != 2 {
			t.Error("dropped proposal hid history", text)
		}
	}
	check()
	pruneDeletions(t, h)
	check()
	allow, err := h.ConversationFilter()
	if err != nil {
		t.Fatal(err)
	}
	if !allow("copy", "Unrelated reply") || !allow("another", "Use WEST depot!") || !allow("another", "Build passed") {
		t.Fatal("unsafe replay filter")
	}
}

func TestRemovedValuesInShortReplies(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: inMemory(), SourceTurns: func(string) ([]string, time.Time) { return []string{"paint"}, time.Time{} }})
	m := kept(t, h, "Paint", "Use blue for the trim. Code 4417.")
	if err := h.Forget(m.ID, "", m.Changed); err != nil {
		t.Fatal(err)
	}
	allow, err := h.ConversationFilter()
	if err != nil {
		t.Fatal(err)
	}
	policy := must[Replay](t)(h.Replay())
	for _, answer := range []string{m.Body, "Blue.", "Code=4417", "**4417**"} {
		if policy.Allow([]string{"other"}, time.Now(), answer) {
			t.Error("repeated", answer)
		}
	}
	if allow("other", "A translation with no shared words") {
		t.Error("unclassified answer sent")
	}
}

func TestUnlinkedTranslationWithheld(t *testing.T) {
	h := connected()
	h.needs.Conversations = func(int) ([]Talk, error) {
		return []Talk{{ID: "other", Title: "Rates", Turns: []TalkTurn{{Engine: "first", Asked: "Local currency", Answered: "No fractions"}}}}, nil
	}
	m := kept(t, h, "Pricing", "Whole sums only.")
	if err := h.Forget(m.ID, "", m.Changed); err != nil {
		t.Fatal(err)
	}
	reopened := New()
	reopened.Connect(h.needs)
	if got := must[string](t)(reopened.LastConversations("new", "second", 4000)); got != "" {
		t.Fatal(got)
	}
}

func TestReplayKeepsIndependentTurnsAfterRestart(t *testing.T) {
	h := connected()
	n := h.needs
	n.SourceTurns = func(conversation string) ([]string, time.Time) {
		if conversation == "source" {
			return []string{"origin"}, time.Time{}
		}
		return nil, time.Time{}
	}
	safe := TalkTurn{Engine: "first", Asked: "Build", Answered: "Tests passed.", Sources: []string{"build"}}
	original := TalkTurn{Engine: "first", Asked: "Local currency", Answered: "No fractions", Sources: []string{"origin"}}
	copyTurn := TalkTurn{Engine: "second", Asked: "Echo", Answered: "A translation", Sources: []string{"copy", "origin"}}
	n.Conversations = func(int) ([]Talk, error) {
		return []Talk{
			{ID: "source", Title: "Private fragment", Turns: []TalkTurn{original, safe}},
			{ID: "other", Turns: []TalkTurn{copyTurn, {Engine: "first", Asked: "Uncertain", Answered: "Unknown"}}},
		}, nil
	}
	h.Connect(n)
	m := must[Memory](t)(h.Propose(Text{"Pricing", "Whole sums only.", Decision}, Agent, "source"))
	if err := h.ChooseSeen(m.ID, keep, m.Changed); err != nil {
		t.Fatal(err)
	}
	if err := h.EditSeen(m.ID, Text{"Amounts", "Never round up.", Decision}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := h.Forget(m.ID, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	// All three turns are recent. Only two share a forgotten source.
	safe.Oldest, original.Oldest, copyTurn.Oldest = time.Now(), time.Now(), time.Now()
	reopened := New()
	reopened.Connect(n)
	for _, reader := range []string{"first", "second", ""} {
		text := must[string](t)(reopened.LastConversations("new", reader, 4000))
		if !strings.Contains(text, "Tests passed.") || strings.Contains(text, "Private") || strings.Contains(text, "currency") || strings.Contains(text, "fractions") || strings.Contains(text, "translation") || strings.Contains(text, "Unknown") {
			t.Error(text)
		}
	}
	if err := h.Tell("second", "first", false); err != nil {
		t.Fatal(err)
	}
	if text := must[string](t)(reopened.LastConversations("new", "second", 4000)); text != "" {
		t.Fatal(text)
	}
}

func TestSessionRevisionOutlastsPruning(t *testing.T) {
	store := diskStore(t.TempDir(), nil)
	open := func() *Head { h := New(); h.Connect(Needs{Store: store}); return h }
	h := open()
	before := must[Replay](t)(h.Replay())
	m := must[Memory](t)(h.Propose(Text{"Pricing", "Whole sums only.", Fact}, User, ""))
	if err := h.Forget(m.ID, "", m.Changed); err != nil {
		t.Fatal(err)
	}
	live := must[Replay](t)(h.Replay())
	if live.Revision == before.Revision || live.Revision == "" {
		t.Fatal("live session still valid")
	}
	pruneDeletions(t, h)
	restarted := must[Replay](t)(open().Replay())
	if restarted.Revision != live.Revision {
		t.Fatal("revision changed during pruning")
	}
	if restarted.Allow([]string{"earlier"}, m.Made, "A translation") {
		t.Fatal("earlier translation allowed")
	}
	if !restarted.Allow([]string{"later"}, time.Now(), "Build succeeded") {
		t.Fatal("new turn blocked after pruning")
	}
}

func TestReplacedSourcesSurviveEdits(t *testing.T) {
	source := "original"
	h := New()
	h.Connect(Needs{Store: inMemory(), SourceTurns: func(string) ([]string, time.Time) { return []string{source}, time.Time{} }})
	m := kept(t, h, "Gate", "Extension 4417")
	source = "duplicate"
	must[Memory](t)(h.Propose(m.Text, Agent, "another"))
	source = "replacement"
	asked(t, h, "tools/call", `{"name":"memory_remember","arguments":{"title":"Office","body":"Call 5528","kind":"fact","replaces":"Gate"}}`)
	p := must[[]Candidate](t)(h.Waiting())[0]
	if err := h.ChooseSeen(p.ID, keep, p.Changed); err != nil {
		t.Fatal(err)
	}
	for i := range 22 {
		if err := h.EditSeen(m.ID, Text{"Desk", fmt.Sprint("Contact ", i), Fact}, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Forget(m.ID, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	policy := must[Replay](t)(h.Replay())
	for _, id := range []string{"original", "duplicate", "replacement"} {
		if policy.Allow([]string{id}, time.Now(), "Translated reply") {
			t.Error(id)
		}
	}
	for _, text := range []string{"4417", "5528", "Contact 1"} {
		if policy.Allow([]string{"other"}, time.Now(), text) {
			t.Error(text)
		}
	}
	if !policy.Allow([]string{"other"}, time.Now(), "Build succeeded") {
		t.Fatal("unrelated turn hidden")
	}
}

func TestOtherNotesFromForgottenTurnStayLocal(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: inMemory(), SourceTurns: func(id string) ([]string, time.Time) { return []string{id}, time.Now() }})
	save := func(source, title, body string) Memory {
		m := must[Memory](t)(h.Propose(Text{title, body, Fact}, Agent, source))
		if err := h.ChooseSeen(m.ID, keep, m.Changed); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := save("one", "Pricing", "Whole sums only")
	save("one", "Local", "No fractions")
	save("two", "Copy", "Whole sums only")
	save("", "Unknown", "Translated note")
	save("three", "Build", "Tests passed")
	if err := h.Forget(m.ID, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if len(must[[]Memory](t)(h.Search(""))) != 4 {
		t.Fatal("local notes lost")
	}
	news, _, err := h.Since(Told{}, "", 6000)
	if err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		"news":   news,
		"first":  must[string](t)(h.ForNewSession(6000)),
		"second": must[string](t)(h.ForSecond(6000)),
		"worker": must[Found](t)(h.Recall("Build Local Pricing Copy Unknown", 6000)).Text,
		"tool":   asked(t, h, "tools/call", `{"name":"memory_recall","arguments":{"question":""}}`),
	} {
		if !strings.Contains(text, "Tests passed") || strings.Contains(text, "No fractions") || strings.Contains(text, "Whole sums") || strings.Contains(text, "Translated note") {
			t.Error(path, text)
		}
	}
}

func TestLaterNotesAfterUnlinkedForget(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: inMemory(), SourceTurns: func(id string) ([]string, time.Time) { return []string{id}, time.Now() }})
	m := kept(t, h, "Pricing", "Whole sums only.")
	if err := h.Forget(m.ID, "", m.Changed); err != nil {
		t.Fatal(err)
	}
	next := must[Memory](t)(h.Propose(Text{"Build", "Tests passed", Fact}, Agent, "new"))
	if err := h.ChooseSeen(next.ID, keep, next.Changed); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(must[string](t)(h.ForNewSession(3000)), "Tests passed") {
		t.Fatal("new independent note hidden")
	}
}

func TestEarlierDeletionWithMissingActionIsUncertain(t *testing.T) {
	s := inMemory()
	h := openMemory(s)
	r := Record{Kind: "memory-gone", Key: "old", Bytes: []byte(`{"id":"old","title":"Port","kind":"fact","kept":false,"at":"2025-02-03T00:00:00Z","excluded":{"old":true}}`)}
	if err := s.Put(r); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(Record{Kind: "memory-excluded", Key: "old", Bytes: []byte(`{"old":true}`)}); err != nil {
		t.Fatal(err)
	}
	if !must[Replay](t)(h.Replay()).Allow(nil, time.Time{}, "Port") {
		t.Fatal("known drop blocked history")
	}
	r.Bytes = []byte(`{"id":"old","title":"Port","kind":"fact","at":"2025-02-03T00:00:00Z"}`)
	if err := s.Put(r); err != nil {
		t.Fatal(err)
	}
	if policy, err := h.Replay(); err == nil && policy.Allow(nil, time.Time{}, "Port") {
		t.Fatal("missing action treated as drop")
	}
	if err := s.Delete(r.Kind, r.Key); err != nil {
		t.Fatal(err)
	}
	if must[Replay](t)(h.Replay()).Allow([]string{"one"}, time.Time{}, "Translation") {
		t.Fatal("untyped archive ignored")
	}
}

func TestNewsSkipsEarlierTitleAfterForget(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: inMemory(), SourceTurns: func(id string) ([]string, time.Time) { return []string{id}, time.Time{} }})
	m := must[Memory](t)(h.Propose(Text{"Gate 4417", "Entry", Fact}, Agent, "first"))
	if err := h.ChooseSeen(m.ID, keep, m.Changed); err != nil {
		t.Fatal(err)
	}
	_, cursor, err := h.Since(Told{}, "", 6000)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.EditSeen(m.ID, Text{"Build", "Tested", Fact}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	forgotten := must[Memory](t)(h.Propose(Text{"Guard", "Call 4417", Fact}, Agent, "second"))
	if err := h.Forget(forgotten.ID, "", forgotten.Changed); err != nil {
		t.Fatal(err)
	}
	text, _, err := h.Since(cursor, "", 6000)
	if err != nil || strings.Contains(text, "4417") || !strings.Contains(text, "Tested") {
		t.Fatal(text, err)
	}
}

func TestForgetAndDropHaveDistinctReceipts(t *testing.T) {
	h := connected()
	m := must[Memory](t)(h.Propose(Text{"First", "One", Fact}, User, ""))
	if err := h.Forget(m.ID, "", m.Changed); err != nil {
		t.Fatal(err)
	}
	p := must[Memory](t)(h.Propose(Text{"Second", "Two", Fact}, Agent, ""))
	if err := h.ChooseSeen(p.ID, drop, p.Changed); err != nil {
		t.Fatal(err)
	}
	gone := must[[]Gone](t)(h.Gone())
	if gone[0].Forgotten || !gone[1].Forgotten || !strings.Contains(ForgetNotice, "cannot take back") || !strings.Contains(ForgetNotice, "will not send") {
		t.Fatal(gone)
	}
}

func TestPrunedForgetPreventsOlderImport(t *testing.T) {
	h := connected()
	list := []Older{{ID: "MEM-1", Title: "Location", Body: "West depot", Confirmed: true}}
	must[OlderTaken](t)(h.TakeOlder(list))
	m := one(t, h)
	if err := h.Forget(m.ID, "", m.Changed); err != nil {
		t.Fatal(err)
	}
	pruneDeletions(t, h)
	if err := h.needs.Store.Delete("memory-older", "taken"); err != nil {
		t.Fatal(err)
	}
	if got := must[OlderTaken](t)(h.TakeOlder(list)); got.Kept != 0 {
		t.Fatal("forgotten note returned")
	}
}

func pruneDeletions(t *testing.T, h *Head) {
	t.Helper()
	for range 201 {
		p := must[Memory](t)(h.Propose(Text{"Mode", "Night", Fact}, Agent, ""))
		if err := h.ChooseSeen(p.ID, drop, p.Changed); err != nil {
			t.Fatal(err)
		}
	}
}
