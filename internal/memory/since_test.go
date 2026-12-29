package memory

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// What a session was told at its start goes out of date when the user keeps, changes or
// forgets a note, so its next message brings the difference, and only once.
func TestAnOpenSessionIsToldWhatTheUserDecided(t *testing.T) {
	h := connected()
	engine := New() // the tools are another process
	engine.Connect(h.needs)
	propose := func(title, body, replaces string) Candidate {
		t.Helper()
		before := len(must[[]Candidate](t)(h.Waiting()))
		answer := asked(t, engine, "tools/call", fmt.Sprintf(`{"name":"memory_remember","arguments":{"title":%q,"body":%q,"kind":"fact","replaces":%q}}`, title, body, replaces))
		all := must[[]Candidate](t)(h.Waiting())
		if len(all) != before+1 || !strings.Contains(answer, "call memory_recall before you say later") {
			t.Fatal(answer)
		}
		return all[before]
	}
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var told, other Told // of the session of c1, and of one of another conversation
	next := func(to *Told, conversation string) string {
		t.Helper()
		text, now, err := h.Since(*to, conversation, 3000)
		do(err)
		*to = now
		for _, word := range []string{"memory_", "tool", "click", " card", "Keep", "Drop"} {
			if strings.Contains(text, word) {
				t.Errorf("%q in: %s", word, text)
			}
		}
		if again, _, _ := h.Since(now, conversation, 3000); again != "" {
			t.Error("told twice:", again)
		}
		return text
	}
	says := func(text string, want ...string) {
		t.Helper()
		for _, one := range want {
			if !strings.Contains(text, one) {
				t.Errorf("%q is not in: %s", one, text)
			}
		}
	}

	if text := next(&told, "c1") + next(&other, "c2"); text != "" {
		t.Error("news without any memory:", text)
	}
	cents := propose("Prices", "They are stored in cents.", "")
	if text := next(&told, "c1"); text != "" {
		t.Error("what waits is told as news:", text)
	}
	do(h.ChooseSeen(cents.ID, "keep", time.Time{}))
	for to, conversation := range map[*Told]string{&told: "c1", &other: "c2"} {
		says(next(to, conversation), "Kept now", "- [fact] Prices: They are stored in cents.", "still waits, is out of date")
	}

	// Proposed and answered between two messages.
	do(h.ChooseSeen(propose("Colour", "It is blue.", "").ID, "drop", time.Time{}))
	textAfterDrop := next(&told, "c1")
	says(textAfterDrop, "The user decided not to keep a proposal.")
	if strings.Contains(textAfterDrop, "Colour") || must[[]Gone](t)(h.Gone())[0].Title != "Colour" {
		t.Error("only the user should see the dropped title", textAfterDrop)
	}
	if text := next(&other, "c2"); text != "" {
		t.Error("a proposal of another conversation:", text)
	}

	do(h.ChooseSeen(propose("Money", "It is stored in euros.", "Prices").ID, "keep", time.Time{}))
	text := next(&told, "c1")
	says(text, "“Prices” is now called “Money”", "It is stored in euros.")
	if strings.Contains(text, "not to keep") || strings.Contains(text, "No longer") {
		t.Error("a replacement is told as a refusal:", text)
	}

	do(h.EditSeen(cents.ID, Text{"Money", "It is stored in dollars.", Fact}, time.Time{}))
	text = next(&told, "c1")
	says(text, "in dollars")
	if strings.Contains(text, "now called") {
		t.Error(text)
	}

	do(h.Forget(cents.ID, "", time.Time{}))
	afterForget := next(&told, "c1")
	says(afterForget, "No longer kept: a note was forgotten.")
	if strings.Contains(afterForget, "Money") || must[[]Gone](t)(h.Gone())[0].Title != "" {
		t.Error("nobody should see the forgotten title", afterForget)
	}
	says(next(&other, "c2"), "No longer kept")
}

// A session that goes on after a restart gets no introduction, so it is told everything.
func TestASessionOfWhichNothingIsKnownIsToldAll(t *testing.T) {
	h := connected()
	c := must[Memory](t)(h.Propose(Text{"Colour", "It is blue.", Fact}, Agent, "c1"))
	if err := h.ChooseSeen(c.ID, drop, time.Time{}); err != nil {
		t.Fatal(err)
	}
	text, _, err := h.Since(Told{}, "c1", 3000)
	if err != nil || strings.Contains(text, "Colour") || !strings.Contains(text, "The user decided not to keep a proposal.") || !strings.Contains(text, "Nothing is kept now.") {
		t.Error(text, err)
	}
	kept(t, h, "Port", "It is 8080.")
	text, _, err = h.Since(Told{}, "c2", 3000)
	if err != nil || !strings.Contains(text, "stands now") || !strings.Contains(text, "It is 8080.") ||
		!strings.Contains(text, "All notes that are kept so far stand here") || strings.Contains(text, "Colour") {
		t.Error(text, err)
	}
}

// Notes from elsewhere come with their own, old times.
func TestNotesFromAFileAreNewsToo(t *testing.T) {
	from, h := connected(), connected()
	kept(t, from, "Port", "It is 8080.")
	file := must[[]byte](t)(from.WriteFile())
	time.Sleep(time.Millisecond)
	kept(t, h, "Ships", "On Mondays.")
	_, told, _ := h.Since(Told{}, "c1", 3000)
	if n := must[int](t)(h.TakeFromFile(file, []string{must[[]InFile](t)(h.LookInFile(file))[0].ID})); n != 1 {
		t.Fatal("taken:", n)
	}
	text, _, err := h.Since(told, "c1", 3000)
	if err != nil || !strings.Contains(text, "It is 8080.") || strings.Contains(text, "On Mondays.") {
		t.Error(text, err)
	}
}

func TestNewsKeepToTheLimitAndAreNotLost(t *testing.T) {
	h := connected()
	_, told, _ := h.Since(Told{}, "c1", 3000)
	for i := range 20 {
		kept(t, h, fmt.Sprint("Rule ", i), strings.Repeat("Prices are kept in cents. ", 10))
		c := must[Memory](t)(h.Propose(Text{fmt.Sprint("Refused ", i), "No.", Fact}, Agent, "c1"))
		if err := h.ChooseSeen(c.ID, drop, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, from := range []Told{told, {}} {
		for limit := 0; limit < 9000; limit += 37 {
			text, now, err := h.Since(from, "c1", limit)
			if err != nil {
				t.Fatal(err)
			}
			if n := utf8.RuneCountInString(text); n > limit {
				t.Fatalf("%d characters, but %d are allowed", n, limit)
			}
			if text == "" && len(now.kept) != len(from.kept) {
				t.Fatal("not told, but taken as told, at", limit)
			}
			if limit > 3000 && (!strings.Contains(text, "- [fact] Rule") || strings.Contains(text, "Refused") || !strings.Contains(text, "The user decided not to keep a proposal.")) {
				t.Fatal(limit, text)
			}
		}
	}
}

// A store that cannot be read now and then neither says that something went nor hides
// what came.
func TestNewsWithAStoreThatFails(t *testing.T) {
	h := connected()
	kept(t, h, "Port", "It is 8080.")
	list, fails := h.needs.Store.List, false
	needs := h.needs
	needs.Store.List = func(kind string) ([]Record, error) {
		if fails {
			return nil, errors.New("the disk is gone")
		}
		return list(kind)
	}
	h.Connect(needs)
	_, told, _ := h.Since(Told{}, "c1", 3000)
	for _, from := range []Told{told, {}} {
		fails = true
		text, now, err := h.Since(from, "c1", 3000)
		if text != "" || err == nil {
			t.Error(text, err)
		}
		fails = false
		text, _, err = h.Since(now, "c1", 3000)
		if err != nil || strings.Contains(text, "It is 8080.") == from.known {
			t.Error(from.known, text, err)
		}
	}
}

func TestANoteForgottenBetweenTheTwoLooksIsToldLater(t *testing.T) {
	h := connected()
	port := kept(t, h, "Port", "It is 8080.")
	_, told, _ := h.Since(Told{}, "c1", 3000)
	list, forget := h.needs.Store.List, false
	needs := h.needs
	needs.Store.List = func(kind string) ([]Record, error) {
		found, err := list(kind)
		if kind == "memory-gone" && forget {
			forget = false
			err = h.Forget(port.ID, "", time.Time{})
		}
		return found, err
	}
	reader := New()
	reader.Connect(needs)
	forget = true
	first, told, _ := reader.Since(told, "c1", 3000)
	second, _, _ := reader.Since(told, "c1", 3000)
	if first != "" || strings.Contains(second, "Port") || !strings.Contains(second, "No longer kept: a note was forgotten.") {
		t.Errorf("%q, then %q", first, second)
	}
}

// A long note that finds no room beside other news comes with the next message.
func TestALongNoteIsNotLost(t *testing.T) {
	h := connected()
	_, told, _ := h.Since(Told{}, "c1", 3000)
	for i := range 20 {
		c := must[Memory](t)(h.Propose(Text{fmt.Sprint(strings.Repeat("Refused ", 12), i), "No.", Fact}, Agent, "c1"))
		if err := h.ChooseSeen(c.ID, drop, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, title := range []string{"One", "Two"} {
		kept(t, h, title, title+strings.Repeat(" long", 390))
	}
	came := map[string]int{}
	for range 5 {
		text, now, err := h.Since(told, "c1", 3000)
		if err != nil {
			t.Fatal(err)
		}
		for _, title := range []string{"One", "Two"} {
			came[title] += strings.Count(text, "- [fact] "+title+":")
		}
		told = now
	}
	if came["One"] != 1 || came["Two"] != 1 {
		t.Error(came)
	}
	if text, _, _ := h.Since(told, "c1", 3000); text != "" {
		t.Error("still told:", text)
	}

	// One that can never fit is not promised again and again.
	_, told, _ = h.Since(Told{}, "c1", 3000)
	kept(t, h, "Three", strings.Repeat("long ", 390))
	text, told, _ := h.Since(told, "c1", 1000)
	again, _, _ := h.Since(told, "c1", 1000)
	if !strings.Contains(text, "More notes are kept") || again != "" {
		t.Errorf("%q, then %q", text, again)
	}
}

func TestAfterARestartASessionHearsThatNothingIsKeptAnyMore(t *testing.T) {
	h := connected()
	port := kept(t, h, "Port", "It is 8080.")
	if err := h.Forget(port.ID, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	text, now, err := h.Since(Told{}, "c1", 3000)
	if again, _, _ := h.Since(now, "c1", 3000); err != nil || !strings.Contains(text, "Nothing is kept now.") || again != "" {
		t.Error(text, again, err)
	}
}
