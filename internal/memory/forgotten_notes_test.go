package memory

import (
	"strings"
	"testing"
	"time"
)

// sourced is a head where each proposal comes from the turn with the name of its conversation;
// one without a conversation has no known source.
func sourced() *Head {
	h := New()
	h.Connect(Needs{Store: inMemory(), SourceTurns: func(conversation string) ([]string, time.Time) {
		if conversation == "" {
			return nil, time.Time{}
		}
		return []string{conversation}, time.Now()
	}})
	return h
}

// keptBy proposes a note and keeps it as one click does.
func keptBy(t *testing.T, h *Head, by Proposer, source, title, body string) Memory {
	t.Helper()
	m := must[Memory](t)(h.Propose(Text{title, body, Fact}, by, source))
	if err := h.ChooseSeen(m.ID, keep, m.Changed); err != nil {
		t.Fatal(err)
	}
	return shownNow(t, h, m.ID)
}

func shownNow(t *testing.T, h *Head, id string) Memory {
	t.Helper()
	for _, m := range must[[]Memory](t)(h.Search("")) {
		if m.ID == id {
			return m
		}
	}
	t.Fatal("the note is not shown as kept")
	return Memory{}
}

func forget(t *testing.T, h *Head, m Memory) {
	t.Helper()
	if err := h.Forget(m.ID, "", m.Changed); err != nil {
		t.Fatal(err)
	}
}

// engineViews is every text in which an engine gets the kept notes.
func engineViews(t *testing.T, h *Head, task string) map[string]string {
	t.Helper()
	news, _, err := h.Since(Told{}, "c1", 6000)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"introduction": must[string](t)(h.ForNewSession(6000)),
		"second":       must[string](t)(h.ForSecond(6000)),
		"news":         news,
		"worker":       must[Found](t)(h.Recall(task, 6000)).Text,
		"tool":         asked(t, h, "tools/call", `{"name":"memory_recall","arguments":{"question":""}}`),
	}
}

func TestForgettingATypedNoteLeavesTheOtherNotes(t *testing.T) {
	h := sourced()
	keptBy(t, h, Agent, "one", "Harbour", "Opens at noon.")
	keptBy(t, h, User, "", "Lighthouse", "Painted white.")
	forget(t, h, keptBy(t, h, User, "", "Prices", "Whole sums only."))
	for view, text := range engineViews(t, h, "Harbour Lighthouse Prices") {
		if !strings.Contains(text, "Opens at noon.") || !strings.Contains(text, "Painted white.") || strings.Contains(text, "Whole sums") {
			t.Errorf("%s: %s", view, text)
		}
	}
}

func TestAWithheldNoteIsNotCalledNothing(t *testing.T) {
	h := sourced()
	keptBy(t, h, Agent, "one", "Amounts", "No fractions.")
	forget(t, h, keptBy(t, h, Agent, "one", "Prices", "Whole sums only."))
	views := engineViews(t, h, "Amounts Prices")
	views["question"] = asked(t, h, "tools/call", `{"name":"memory_recall","arguments":{"question":"amounts"}}`)
	for view, text := range views {
		for _, untrue := range []string{"Nothing is kept", "Nothing that is kept", "All notes that are kept"} {
			if strings.Contains(text, untrue) {
				t.Errorf("%s says %q while a note is kept: %s", view, untrue, text)
			}
		}
		if strings.Contains(text, "fractions") {
			t.Errorf("%s: %s", view, text)
		}
	}
}

func TestANoteThatSharesWordsWithAForgottenOneIsTold(t *testing.T) {
	h := sourced()
	const tea = "Choy narxini faqat butun so'mda, tiyinsiz yozing"
	keptBy(t, h, Agent, "one", "Choy narxi", tea)
	forget(t, h, keptBy(t, h, Agent, "two", "Tuxum narxi", "Tuxum narxini butun so'mda yozing"))
	for view, text := range engineViews(t, h, "Choy narxi") {
		if !strings.Contains(text, tea) || strings.Contains(text, "Tuxum") {
			t.Errorf("%s: %s", view, text)
		}
	}
	policy := must[Replay](t)(h.Replay())
	if !policy.Allow([]string{"three"}, time.Now(), "Choy narxini qayerga yozay?") {
		t.Error("a turn is withheld for a word that a kept note says too")
	}
	if policy.Allow([]string{"three"}, time.Now(), "Tuxum narxini butun so'mda yozing") {
		t.Error("the forgotten sentence is told")
	}
}

func TestAForgottenFactThatIsKeptAgainIsTold(t *testing.T) {
	const body = "Tuxum narxini butun so'mda yozing"
	for _, way := range []string{"proposed again", "taken from a file"} {
		t.Run(way, func(t *testing.T) {
			h := sourced()
			first := keptBy(t, h, Agent, "one", "Tuxum narxi", body)
			file := must[[]byte](t)(h.WriteFile())
			forget(t, h, first)
			if way == "proposed again" {
				keptBy(t, h, Agent, "two", "Tuxum narxi", body)
			} else if n := must[int](t)(h.TakeFromFile(file, []string{must[[]InFile](t)(h.LookInFile(file))[0].ID})); n != 1 {
				t.Fatal("taken:", n)
			}
			check := func() {
				t.Helper()
				for view, text := range engineViews(t, h, "Tuxum narxi") {
					if !strings.Contains(text, body) {
						t.Errorf("%s: %s", view, text)
					}
				}
				policy := must[Replay](t)(h.Replay())
				if !policy.Allow([]string{"three"}, time.Now(), body) || policy.Allow([]string{"one"}, time.Now(), "Yes") {
					t.Error("the repeated sentence is withheld, or the forgotten turn is told")
				}
			}
			check()
			pruneDeletions(t, h)
			check()
			forget(t, h, one(t, h))
			if must[Replay](t)(h.Replay()).Allow([]string{"three"}, time.Now(), body) {
				t.Error("the second Forget does not count")
			}
		})
	}
}

func TestNotesFromElsewhereAreToldAfterAForget(t *testing.T) {
	other := connected()
	kept(t, other, "Lighthouse", "Painted white.")
	file := must[[]byte](t)(other.WriteFile())
	ids := []string{must[[]InFile](t)(other.LookInFile(file))[0].ID}
	for _, before := range []bool{true, false} {
		h := sourced()
		take := func() {
			must[int](t)(h.TakeFromFile(file, ids))
			must[OlderTaken](t)(h.TakeOlder([]Older{{ID: "MEM-1", Title: "Pier", Body: "Built of oak.", Confirmed: true}}))
		}
		m := keptBy(t, h, Agent, "one", "Prices", "Whole sums only.")
		if before {
			take()
		}
		forget(t, h, m)
		if !before {
			take()
		}
		for view, text := range engineViews(t, h, "Lighthouse Pier") {
			if !strings.Contains(text, "Painted white.") || !strings.Contains(text, "Built of oak.") {
				t.Errorf("taken before the Forget: %v, %s: %s", before, view, text)
			}
		}
	}
}

// The window shows which kept notes engines are not told, and one click tells them again.
func TestAWithheldNoteIsMarkedAndToldAgainWithOneClick(t *testing.T) {
	h := sourced()
	free := keptBy(t, h, Agent, "two", "Harbour", "Opens at noon.")
	note := keptBy(t, h, Agent, "one", "Amounts", "No fractions.")
	first := keptBy(t, h, Agent, "one", "Prices", "Whole sums only.")
	if note.Withheld {
		t.Fatal("marked before anything was forgotten")
	}
	_, told, err := h.Since(Told{}, "c1", 6000)
	if err != nil {
		t.Fatal(err)
	}
	forget(t, h, first)
	note = shownNow(t, h, note.ID)
	if !note.Withheld || shownNow(t, h, free.ID).Withheld {
		t.Fatal("the window does not say which note is withheld")
	}
	if _, told, err = h.Since(told, "c1", 6000); err != nil {
		t.Fatal(err)
	}
	if h.TellAgain(note.ID, note.Changed.Add(-time.Second)) == nil {
		t.Fatal("answered for a text that the user did not see")
	}
	if err := h.TellAgain(note.ID, note.Changed); err != nil {
		t.Fatal(err)
	}
	if shownNow(t, h, note.ID).Withheld {
		t.Fatal("still marked")
	}
	for view, text := range engineViews(t, h, "Amounts") {
		if !strings.Contains(text, "No fractions.") || strings.Contains(text, "Whole sums") {
			t.Errorf("%s: %s", view, text)
		}
	}
	if text, _, err := h.Since(told, "c1", 6000); err != nil || !strings.Contains(text, "No fractions.") {
		t.Error("an open session does not hear of it:", text, err)
	}
	waiting := must[Memory](t)(h.Propose(Text{"Pier", "Built of oak.", Fact}, Agent, "three"))
	if h.TellAgain(waiting.ID, waiting.Changed) == nil {
		t.Error("a proposal was kept without its own click")
	}
}

func TestNotesAreMarkedWhileTheForgottenOnesCannotBeRead(t *testing.T) {
	h := sourced()
	note := keptBy(t, h, Agent, "one", "Harbour", "Opens at noon.")
	if err := h.needs.Store.Put(Record{Kind: "memory-excluded", Key: "old", Bytes: []byte("{")}); err != nil {
		t.Fatal(err)
	}
	if !shownNow(t, h, note.ID).Withheld {
		t.Fatal("engines are told nothing, and the window does not say so")
	}
	if err := h.TellAgain(note.ID, note.Changed); err == nil {
		t.Fatal("a click that changes nothing gives no sentence")
	}
}

func TestImportedReplacementSurvivesUnrelatedForget(t *testing.T) {
	from := connected()
	kept(t, from, "Port", "8080")
	file := must[[]byte](t)(from.WriteFile())
	for _, origin := range []string{"file", "older Marshal"} {
		t.Run(origin, func(t *testing.T) {
			h := sourced()
			if origin == "file" {
				id := must[[]InFile](t)(h.LookInFile(file))[0].ID
				must[int](t)(h.TakeFromFile(file, []string{id}))
			} else {
				must[OlderTaken](t)(h.TakeOlder([]Older{{ID: "MEM-1", Title: "Port", Body: "8080", Confirmed: true}}))
			}
			old := one(t, h)
			asked(t, h, "tools/call", `{"name":"memory_remember","arguments":{"title":"Port","body":"9090","kind":"fact","replaces":"Port"}}`)
			c := must[[]Candidate](t)(h.Waiting())[0]
			if err := h.KeepSeen(c.ID, c.Changed, old.ID, old.Changed); err != nil {
				t.Fatal(err)
			}
			forget(t, h, keptBy(t, h, Agent, "other", "Prices", "Whole sums only."))
			if one(t, h).Withheld {
				t.Error("the confirmed correction is marked as withheld")
			}
			for view, text := range engineViews(t, h, "Port") {
				if !strings.Contains(text, "9090") || strings.Contains(text, "8080") {
					t.Errorf("%s: %s", view, text)
				}
			}
			// The correction can age out of the visible history.
			for i := range 20 {
				note := one(t, h)
				body := []string{"9091", "9090"}[i%2]
				if err := h.EditSeen(note.ID, Text{"Port", body, Fact}, note.Changed); err != nil {
					t.Fatal(err)
				}
			}
			forget(t, h, keptBy(t, h, Agent, "third", "Colour", "Blue"))
			if one(t, h).Withheld {
				t.Error("edits made the correction disappear")
			}
			forget(t, h, keptBy(t, h, Agent, "c1", "Hours", "Open at noon."))
			if !one(t, h).Withheld {
				t.Error("the correction shares a forgotten turn")
			}
		})
	}
}

// A kept note that says a forgotten code among other words is not told, and one click tells it again.
func TestAForgottenCodeIsNotToldFromAnotherNote(t *testing.T) {
	h := sourced()
	entry := keptBy(t, h, Agent, "code", "Warehouse entry code", "The warehouse entry code is QARAQUM-5312.")
	door := keptBy(t, h, Agent, "door", "Warehouse entry door color", "The warehouse entry door is painted green.")
	keptBy(t, h, Agent, "language", "Всегда отвечать на русском языке", "В этом проекте всегда отвечайте пользователю по-русски, независимо от того, на каком языке он пишет.")
	forget(t, h, entry)
	card := keptBy(t, h, User, "", "Key card", "The key card shows QARAQUM-5312 on its back.")
	alarm := keptBy(t, h, User, "", "Alarm code", "The alarm code is LOLAZOR-7741.")
	desk := keptBy(t, h, User, "", "Desk note", "A paper with LOLAZOR-7741 is taped under the desk of the night guard.")
	forget(t, h, alarm)

	const question = "Where is a paper taped, and what does it show?"
	views := func() map[string]string {
		all := engineViews(t, h, question)
		all["question"] = asked(t, h, "tools/call", `{"name":"memory_recall","arguments":{"question":"`+question+`"}}`)
		return all
	}
	for view, text := range views() {
		if strings.Contains(text, "LOLAZOR") || strings.Contains(text, "7741") {
			t.Errorf("%s tells the forgotten code: %s", view, text)
		}
		if view == "worker" || view == "question" { // only what fits the question
			continue
		}
		// The user kept the key card after its code was forgotten.
		for _, free := range []string{"painted green", "по-русски", "QARAQUM-5312 on its back"} {
			if !strings.Contains(text, free) {
				t.Errorf("%s leaves out %q: %s", view, free, text)
			}
		}
	}
	if !shownNow(t, h, desk.ID).Withheld {
		t.Error("the note with the forgotten code is not marked")
	}
	if shownNow(t, h, door.ID).Withheld || shownNow(t, h, card.ID).Withheld {
		t.Error("a note without the forgotten code is marked")
	}
	answer := "It is taped under the desk. It shows LOLAZOR-7741."
	if must[Replay](t)(h.Replay()).Allow([]string{"later"}, time.Now(), question, answer) {
		t.Error("a later answer with the forgotten code is told")
	}

	if err := h.TellAgain(desk.ID, desk.Changed); err != nil {
		t.Fatal(err)
	}
	if shownNow(t, h, desk.ID).Withheld {
		t.Error("still marked after the click")
	}
	for view, text := range views() {
		if !strings.Contains(text, "LOLAZOR-7741") {
			t.Errorf("%s does not tell the note after the click: %s", view, text)
		}
	}
}

func TestWhichNotesAForgottenCodeWithholds(t *testing.T) {
	for _, c := range []struct {
		forgotten, title, body string
		withheld               bool
	}{
		{"The gate code is 4417.", "Guard room", "Behind the gate; say 4417 there.", true},
		{"The gate code is 4417.", "Ask for 4417", "The guard knows it.", true},
		{"The locker is KEY-12.", "Spare", "Boots lie in key-12 now.", true},
		{"Call +998 90 123 45 67.", "Plumber", "Has the number 90 123 45 67 too.", true},
		{"The word is HERONLAKE.", "Guard room", "Say HERONLAKE at the door.", true},

		{"The gate code is 4417.", "Guard room", "The gate code is 5528.", false},
		{"Delivery takes 3 days.", "Returns", "Accepted within 3 days.", false},
		{"Ofis 5-qavatda.", "Oshxona", "U ham 5-qavatda, chapda.", false},
		{"Send the export as JSON.", "Reports", "They are JSON files.", false},
		{"The warehouse is closed.", "Door", "The warehouse has a green door.", false},
	} {
		h := sourced()
		note := keptBy(t, h, User, "", c.title, c.body)
		forget(t, h, keptBy(t, h, User, "", "Private", c.forgotten))
		if got := shownNow(t, h, note.ID).Withheld; got != c.withheld {
			t.Errorf("forgotten %q, kept %q: %q: withheld is %v", c.forgotten, c.title, c.body, got)
		}
		if told := must[string](t)(h.ForNewSession(6000)); strings.Contains(told, c.body) == c.withheld {
			t.Errorf("forgotten %q: %s", c.forgotten, told)
		}
	}
}

// A code counts also when the forgotten note said it only earlier, and after many later deletions.
func TestAnEarlierForgottenCodeWithholdsANote(t *testing.T) {
	h := sourced()
	note := keptBy(t, h, User, "", "Desk note", "A paper with LOLAZOR-7741 is taped under the desk.")
	alarm := keptBy(t, h, User, "", "Alarm code", "The alarm code is LOLAZOR-7741.")
	if err := h.EditSeen(alarm.ID, Text{"Alarm code", "The alarm is out of order.", Fact}, alarm.Changed); err != nil {
		t.Fatal(err)
	}
	forget(t, h, shownNow(t, h, alarm.ID))
	if !shownNow(t, h, note.ID).Withheld {
		t.Error("the earlier code is told")
	}
	pruneDeletions(t, h)
	if !shownNow(t, h, note.ID).Withheld {
		t.Error("the code is told again after later deletions")
	}
}
