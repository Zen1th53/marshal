package memory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// kept proposes a memory as the user and keeps it.
func kept(t *testing.T, h *Head, title, body string) Memory {
	t.Helper()
	m := must[Memory](t)(h.Propose(Text{title, body, Fact}, User, ""))
	if err := h.ChooseSeen(m.ID, keep, time.Time{}); err != nil {
		t.Fatal(err)
	}
	for _, k := range must[[]Memory](t)(h.Search("")) {
		if k.ID == m.ID {
			return k
		}
	}
	t.Fatal("not kept")
	return m
}

func one(t *testing.T, h *Head) Memory {
	t.Helper()
	all := must[[]Memory](t)(h.Search(""))
	if len(all) != 1 {
		t.Fatalf("%d memories, not one: %+v", len(all), all)
	}
	return all[0]
}

func TestHistoryAndBringingBack(t *testing.T) {
	h := connected()
	m := kept(t, h, "Port", "It is 8080.")
	if err := h.EditSeen(m.ID, Text{"Port", "It is 9090.", Fact}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	steps := must[[]Step](t)(h.History(m.ID))
	if len(steps) != 3 || steps[0].What != "proposed" || steps[1].What != "kept" || steps[2].What != "changed" || steps[2].Before == nil || steps[2].Before.Body != "It is 8080." {
		t.Fatalf("%+v", steps)
	}
	if err := h.BringBack(m.ID, steps[2].At); err != nil {
		t.Fatal(err)
	}
	if now := one(t, h); now.Body != "It is 8080." {
		t.Fatal(now)
	}
	for i := range 50 {
		if err := h.EditSeen(m.ID, Text{"Port", fmt.Sprint("It is ", i), Fact}, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if steps = must[[]Step](t)(h.History(m.ID)); len(steps) > 25 || steps[0].What != "proposed" || steps[len(steps)-1].Before.Body != "It is 48" {
		t.Fatal("the history grows without end, or lost its ends", len(steps))
	}

	if err := h.Forget(m.ID, "We use a socket now.", time.Time{}); err != nil {
		t.Fatal(err)
	}
	gone := must[[]Gone](t)(h.Gone())
	if len(gone) != 1 || gone[0].Title != "Port" || !gone[0].Kept || gone[0].Why != "We use a socket now." {
		t.Fatalf("%+v", gone)
	}
	for _, kind := range []string{"memory", "memory-gone"} { // forgotten is forgotten
		for _, r := range must[[]Record](t)(h.needs.Store.List(kind)) {
			if bytes.Contains(r.Bytes, []byte("It is")) {
				t.Fatal("the text is still kept:", string(r.Bytes))
			}
		}
	}
}

func TestWhatWasChangedElsewhereIsNotOverwritten(t *testing.T) {
	h := connected()
	seen := kept(t, h, "Port", "It is 8080.")
	if err := h.EditSeen(seen.ID, Text{"Port", "It is 1.", Fact}, seen.Changed); err != nil {
		t.Fatal(err)
	}
	if h.EditSeen(seen.ID, Text{"Port", "It is 2.", Fact}, seen.Changed) == nil || h.Forget(seen.ID, "", seen.Changed) == nil {
		t.Fatal("the other window's change is lost")
	}
	if now := one(t, h); now.Body != "It is 1." {
		t.Fatal(now)
	}

	c := must[Memory](t)(h.Propose(Text{"Deploys", "On Mondays.", Fact}, Agent, "c1"))
	if err := h.EditSeen(c.ID, Text{"Deploys", "On Fridays.", Fact}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if h.ChooseSeen(c.ID, "keep", c.Changed) == nil || h.ChooseSeen(c.ID, "drop", c.Changed) == nil {
		t.Fatal("answered for a text that the user did not see")
	}
	if err := h.ChooseSeen(c.ID, "keep", must[[]Candidate](t)(h.Waiting())[0].Changed); err != nil {
		t.Fatal(err)
	}
}

func TestAProposalTakesThePlaceOfAnOlderMemory(t *testing.T) {
	h := connected()
	old := kept(t, h, "Port of the server", "It is 8080.")
	remember := func(replaces, body string) string {
		t.Helper()
		return asked(t, h, "tools/call", fmt.Sprintf(`{"name":"memory_remember","arguments":{"title":"Port","body":%q,"kind":"fact","replaces":%q}}`, body, replaces))
	}
	if said := remember("port of  the server", "It is 9090."); !strings.Contains(said, "takes the place") {
		t.Fatal(said)
	}
	waiting := must[[]Candidate](t)(h.Waiting())
	if len(waiting) != 1 || waiting[0].Replaces == nil || waiting[0].Replaces.Body != "It is 8080." ||
		waiting[0].Choices[0] != (Choice{"keep", "Keep instead of “Port of the server”"}) {
		t.Fatalf("%+v", waiting)
	}
	if now := one(t, h); now.Body != "It is 8080." {
		t.Fatal("replaced before the user's word")
	}
	if err := h.ChooseSeen(waiting[0].ID, "keep", time.Time{}); err != nil {
		t.Fatal(err)
	}
	now := one(t, h)
	steps := must[[]Step](t)(h.History(now.ID))
	if now.ID != old.ID || now.Body != "It is 9090." || now.By != Agent || steps[len(steps)-1].What != "replaced" || len(must[[]Candidate](t)(h.Waiting())) != 0 {
		t.Fatalf("%+v %+v", now, steps)
	}

	if said := remember("No such note", "It is 1."); !strings.Contains(said, "Proposed") || !strings.Contains(said, "no kept note") {
		t.Fatal(said)
	}
	// The older one is forgotten before the answer: the proposal stands by itself.
	h.ChooseSeen(must[[]Candidate](t)(h.Waiting())[0].ID, drop, time.Time{})
	remember("Port", "It is 2.")
	if err := h.Forget(old.ID, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	waiting = must[[]Candidate](t)(h.Waiting())
	if waiting[0].Replaces != nil || h.ChooseSeen(waiting[0].ID, "keep", time.Time{}) != nil || one(t, h).Body != "It is 2." {
		t.Fatal("not kept by itself")
	}
}

func TestMemoriesOfAnOlderMarshalComeOnce(t *testing.T) {
	h := connected()
	long := strings.TrimSpace(strings.Repeat("Every word of this must arrive. ", 300))
	made := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	older := []Older{
		{ID: "MEM-1", Title: "Deploys", Body: "On Mondays.", Category: "requirement", Confirmed: true, Time: made},
		{ID: "MEM-2", Title: strings.Repeat("long ", 40), Body: long, Category: "note", Confirmed: true, Time: made},
		{ID: "MEM-3", Body: "Only a body\nand no title", Category: "preference", Time: made},
		{ID: "MEM-5", Title: "Damaged", Body: strings.Repeat("a\xff", 3000), Category: "note", Confirmed: true, Time: made},
		{ID: "MEM-4", Title: "\u202e", Body: "\x00", Category: "note", Time: made},
	}
	taken := must[OlderTaken](t)(h.TakeOlder(older))
	waiting := must[[]Candidate](t)(h.Waiting())
	if len(waiting) != 1 || waiting[0].Title != "Only a body" || taken.Waiting != 1 || taken.Kept < 5 || taken.Sentence == "" {
		t.Fatalf("%+v %+v", taken, waiting)
	}
	words := 0
	var first Memory
	for _, m := range must[[]Memory](t)(h.Search("")) {
		words += strings.Count(m.Body, "arrive.")
		if !m.Made.Equal(made) || utf8.RuneCountInString(m.Title) > 120 || utf8.RuneCountInString(m.Body) > 2000 {
			t.Fatalf("%+v", m)
		}
		if m.Title == "Deploys" {
			first = m
		}
	}
	if words != 300 || first.Kind != Decision || must[[]Step](t)(h.History(first.ID))[0].What != "taken over" {
		t.Fatal("something was lost on the way:", words, first)
	}

	if err := h.Forget(first.ID, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	before := len(must[[]Memory](t)(h.Search("")))
	if again := must[OlderTaken](t)(h.TakeOlder(older)); again != (OlderTaken{}) || len(must[[]Memory](t)(h.Search(""))) != before {
		t.Fatal("a forgotten memory came back", again)
	}
	if err := h.needs.Store.Delete("memory-older", "taken"); err != nil { // as after a crash
		t.Fatal(err)
	}
	if again := must[OlderTaken](t)(h.TakeOlder(older)); again != (OlderTaken{}) {
		t.Fatal("taken twice", again)
	}
}

func TestATextThatWaitsIsKeptByAYesFromElsewhere(t *testing.T) {
	text := Text{"Deploys", "On Mondays.", Fact}
	from, byFile, byOlder := connected(), connected(), connected()
	kept(t, from, text.Title, text.Body)
	file := must[[]byte](t)(from.WriteFile())
	must[Memory](t)(byFile.Propose(text, Agent, "c1"))
	must[Memory](t)(byOlder.Propose(text, Agent, "c1"))

	found := must[[]InFile](t)(byFile.LookInFile(file))
	if n := must[int](t)(byFile.TakeFromFile(file, []string{found[0].ID})); n != 1 {
		t.Fatal("taken:", n)
	}
	older := []Older{{ID: "MEM-1", Title: text.Title, Body: text.Body}, {ID: "MEM-2", Title: text.Title, Body: text.Body, Confirmed: true}}
	if taken := must[OlderTaken](t)(byOlder.TakeOlder(older)); taken.Kept != 1 || taken.Waiting != 0 {
		t.Fatalf("%+v", taken)
	}
	for _, h := range []*Head{byFile, byOlder} {
		if len(must[[]Candidate](t)(h.Waiting())) != 0 || one(t, h).Body != text.Body {
			t.Fatal("it still waits")
		}
	}
}

func TestMemoriesTravelInAFile(t *testing.T) {
	from, to := connected(), connected()
	kept(t, from, "Port <1>", "It is 8080 & no other.")
	kept(t, from, "Deploys", "On Mondays.")
	file := must[[]byte](t)(from.WriteFile())

	kept(t, to, "deploys", "on mondays.")
	found := must[[]InFile](t)(to.LookInFile(file))
	if len(found) != 2 || len(must[[]Memory](t)(to.Search(""))) != 1 {
		t.Fatalf("%+v", found)
	}
	var ids []string
	for _, m := range found {
		if m.Known != (m.Title == "Deploys") {
			t.Fatalf("%+v", m)
		}
		ids = append(ids, m.ID)
	}
	if n := must[int](t)(to.TakeFromFile(file, nil)); n != 0 {
		t.Fatal("taken without a choice")
	}
	if n := must[int](t)(to.TakeFromFile(file, ids)); n != 1 || len(must[[]Memory](t)(to.Search("no other"))) != 1 {
		t.Fatal("taken:", n)
	}

	altered := bytes.Replace(file, []byte("8080"), []byte("6666"), 1)
	var plain bytes.Buffer
	if err := json.Compact(&plain, file); err != nil {
		t.Fatal(err)
	}
	if _, err := to.LookInFile(altered); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatal("a changed file is taken", err)
	}
	if _, err := to.TakeFromFile(altered, ids); err == nil {
		t.Fatal("a changed file is taken")
	}
	if _, err := to.LookInFile(plain.Bytes()); err != nil {
		t.Fatal("only the white space is another:", err)
	}
	if _, err := to.LookInFile([]byte(`{"a":1}`)); err == nil {
		t.Fatal("any file is taken")
	}
	if _, err := connected().LookInFile(must[[]byte](t)(connected().WriteFile())); err != nil {
		t.Fatal("an empty file:", err)
	}
}

func TestCopyIsNotToldWhatItLeft(t *testing.T) {
	h := connected()
	day := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	h.needs.Conversations = func(most int) ([]Talk, error) {
		var all []Talk
		for i, id := range []string{"third", "second", "first", "other"} { // the newest first
			all = append(all, Talk{ID: id, Last: day.Add(-time.Duration(i) * time.Hour), Turns: []TalkTurn{{"claude", "Ask", "the " + id + " way"}}})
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
			{"c1", "Login form", day, []TalkTurn{{"claude", "Build the login form", "Done: login.go"}, {"codex", "Test it", strings.Repeat("log ", 900) + "all green"}}},
			{"c2", "Parser", day.Add(time.Hour), []TalkTurn{{"codex", "Fix the parser", "Fixed in parse.go"}}},
			{"c3", "Now", day.Add(2 * time.Hour), []TalkTurn{{"claude", "No answer yet", ""}}},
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
