package memory

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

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
