package terminal

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
)

var fourth = time.Date(2026, 1, 4, 9, 0, 0, 0, time.Local)

// forgottenOnes opens "What was forgotten" and returns its rows, one a line.
func forgottenOnes(t *testing.T, cols int, err error, all ...MemoryGone) (*handed, string) {
	h := byHand(t, cols)
	h.needs.Memory.Gone = func() ([]MemoryGone, error) { return all, err }
	h.openGone()
	h.settle()
	return h, h.lines()
}

// lines are the rows of the open page, also those that have to be scrolled to.
func (h *handed) lines() string {
	var all []string
	for _, r := range h.page.view(h.window, actions.Now{}).Rows {
		all = append(all, strings.TrimSpace(r.Label+"  "+r.Note))
	}
	return strings.Join(all, "\n")
}

func has(t *testing.T, shown string, wanted ...string) {
	t.Helper()
	for _, want := range wanted {
		if !strings.Contains(shown, want) {
			t.Errorf("no %q in:\n%s", want, shown)
		}
	}
}

// Records of earlier versions can still have the name of a forgotten memory. Only a proposal
// is dropped, and never with a reason: that one keeps its name.
func TestOldRecordsOfForgottenMemoriesShowNoName(t *testing.T) {
	stored := []MemoryGone{{Title: "Port", Kind: "fact", Kept: true, At: fourth}, {Title: "Hose", Kind: "warning", Why: "Wrong", At: fourth}, {Title: "Use tabs", Kind: "preference", At: fourth}}
	_, shown := forgottenOnes(t, 100, nil, stored...)
	has(t, shown, "\nA fact was forgotten\n4 Jan 09:00\n", "\nA warning was forgotten\nwas only proposed · 4 Jan 09:00\n“Wrong”\n", "\nUse tabs\nPreference · was only proposed, dropped 4 Jan 09:00")
	if strings.Contains(shown, "Port") || strings.Contains(shown, "Hose") {
		t.Errorf("a forgotten memory is named:\n%s", shown)
	}
}

// The page speaks of its list, not of what is in the files: Marshal can say below that names
// are still there.
func TestForgottenListBesideNamesThatAreLeft(t *testing.T) {
	left := errors.New("the names of some forgotten memories are still in Marshal's files")
	h, shown := forgottenOnes(t, 100, left, MemoryGone{Kind: "fact", Kept: true, At: fourth})
	has(t, strings.ReplaceAll(shown, "\n", " "), "A fact was forgotten",
		"Forgotten memories are listed without their names, only with their kind, the time and your reason. Saved copies that Marshal has not cleaned can still hold their words. "+
			"So can the files that the engines keep on this computer, which are not Marshal's to clean. A proposal that you dropped keeps its name.")
	has(t, h.glass.text(), "The names of some forgotten memories are still in Marshal's files.")
	if strings.Contains(shown, "stay") {
		t.Errorf("the page says that nothing else stays:\n%s", shown)
	}
}

// A kind that the window does not know is not shown as it was written.
func TestForgottenMemoryOfAnUnknownKind(t *testing.T) {
	_, shown := forgottenOnes(t, 100, nil, MemoryGone{Title: " \n", Kind: "rule_v2", Kept: true, At: fourth}, MemoryGone{Kept: true, At: fourth})
	if strings.Count(shown, "A memory was forgotten") != 2 || strings.Contains(shown, "rule_v2") {
		t.Error(shown)
	}
}

// Without a time nothing stands where it would be.
func TestForgottenMemoryWithoutATime(t *testing.T) {
	_, shown := forgottenOnes(t, 100, nil, MemoryGone{Kind: "fact"}, MemoryGone{Title: "Use tabs", Kind: "fact"})
	has(t, shown+"\n", "\nwas only proposed\n", "\nFact · was only proposed, dropped\n")
}

// In a narrow window every word is there.
func TestForgottenListWhenNarrow(t *testing.T) {
	why := strings.Repeat("abcdefghij", 9)
	for _, cols := range []int{30, 40, 60} {
		h, shown := forgottenOnes(t, cols, errors.New("the names of some forgotten memories are still in Marshal's files"), MemoryGone{Kind: "preference", Why: why, At: fourth}, MemoryGone{Title: "Use tabs", At: fourth})
		has(t, strings.ReplaceAll(shown, "\n", " "), "A preference was forgotten", "was only proposed · 4 Jan 09:00", "keeps its name.", "Use tabs")
		has(t, strings.ReplaceAll(shown, "\n", ""), "“"+why+"”")
		t.Logf("%d columns\n%s", cols, h.glass.text())
	}
}

// forgetting is a window in which the user has said yes to forgetting "Water at dusk", and
// which has not heard yet that it is done. done ends that; lost says that no memory can be
// read from then on.
func forgetting(t *testing.T) (h *handed, done func(lost bool)) {
	h = byHand(t, 100)
	dusk, rake := Remembered{ID: "m", Title: "Water at dusk", Body: "Never at noon.", Kind: "decision"}, Remembered{ID: "n", Title: "Rake in May", Kind: "fact"}
	var all kept[[]Remembered]
	var trouble kept[error]
	all.set([]Remembered{dusk, rake})
	hold := make(chan struct{})
	h.needs.Memory = Memory{
		Search:   func(string) ([]Remembered, error) { return all.get(), trouble.get() },
		EditSeen: func(string, string, string, string, time.Time) error { return nil },
		History:  func(string) ([]MemoryStep, error) { return nil, nil },
		Forget:   func(string, string, time.Time) error { <-hold; return nil },
		Waiting: func() ([]Candidate, error) {
			c := Candidate{ID: "w", Title: "Use the hose", Kind: "fact"}
			if len(all.get()) == 2 {
				c.Replaces = &dusk
			}
			return []Candidate{c}, nil
		},
	}
	h.openMemories()
	h.settle()
	h.push("Water at dusk")
	h.push("Forget it")
	h.push("Yes, forget it")
	return h, func(lost bool) {
		all.set([]Remembered{rake})
		if lost {
			all.set(nil)
			trouble.set(errors.New("the disk is gone"))
		}
		close(hold)
		h.settle()
	}
}

// settle takes in all that comes until nothing has come for a while.
func (h *handed) settle() {
	for {
		select {
		case do := <-h.posts:
			do()
		case <-time.After(100 * time.Millisecond):
			h.paint()
			return
		}
	}
}

// push does what a click on the row does.
func (h *handed) push(label string) {
	h.t.Helper()
	h.paint()
	for i, r := range h.page.view(h.window, actions.Now{}).Rows {
		if r.Label == label && h.page.do[i] != nil {
			h.page.do[i]()
			h.paint()
			return
		}
	}
	h.t.Fatalf("no %q in:\n%s", label, h.lines())
}

// The user can look elsewhere while a memory is being forgotten. Wherever that is, its name
// goes when it is done.
func TestAForgottenNameLeavesThePageThatIsOpen(t *testing.T) {
	list := func(h *handed) { h.page.sheet.back(); h.settle() }
	again := func(h *handed) { list(h); h.push("Water at dusk") }
	for name, c := range map[string]struct {
		leave func(*handed)
		lost  bool
	}{
		"stayed":                   {func(*handed) {}, false},
		"stayed, no list":          {func(*handed) {}, true},
		"the list":                 {list, false},
		"the list, not read again": {list, true},
		"the list, being read": {func(h *handed) { // what was read before comes after it
			h.page.sheet.back()
			a, b := <-h.posts, <-h.posts
			go func() { time.Sleep(50 * time.Millisecond); h.posts <- a; h.posts <- b }()
		}, false},
		"the memory":                    {again, false},
		"the question":                  {func(h *handed) { again(h); h.push("Forget it") }, false},
		"its past":                      {func(h *handed) { again(h); h.push("What happened to it"); h.settle() }, false},
		"a change":                      {func(h *handed) { again(h); h.push("Change it") }, false},
		"what takes its place":          {func(h *handed) { list(h); h.push("Use the hose") }, false},
		"the card under a conversation": {func(h *handed) { h.page = nil }, false},
	} {
		t.Run(name, func(t *testing.T) {
			h, done := forgetting(t)
			c.leave(h)
			done(c.lost)
			if text := h.glass.text(); strings.Contains(text, "Water at dusk") {
				t.Errorf("the name still stands there:\n%s", text)
			}
			has(t, h.notice, "Forgotten.")
		})
	}
}

// Another memory that is open meanwhile is left alone.
func TestForgettingLeavesAnotherMemoryOpen(t *testing.T) {
	h, done := forgetting(t)
	h.page.sheet.back()
	h.settle()
	h.push("Rake in May")
	h.push("Change it")
	page := h.page
	page.sheet.field.Insert(" and June")
	done(false)
	if h.page != page || !strings.Contains(h.glass.text(), "and June") {
		t.Errorf("what was being written is gone:\n%s", h.glass.text())
	}
}
