package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Which memory goes is said before the click. A sentence of Marshal that comes while
// the window is open waits behind the first one.
func TestReplacesAndTold(t *testing.T) {
	_, needs := joined()
	told := make(chan Said)
	needs.Says = func(context.Context) <-chan Said { return told }
	needs.Memory.Waiting = func() ([]Candidate, error) {
		return []Candidate{{ID: "n", Title: "Water at dawn", Body: "It is cooler.", Choices: []QuestionChoice{{ID: "keep", Label: "Keep"}},
			Replaces: &Remembered{Title: "Water at dusk", Body: "Never at noon."}}}, nil
	}
	s := sit(t, needs)
	s.sees("It takes the place of “Water at dusk”, which says: Never at noon.")
	s.show("REPLACES")
	told <- Said{Text: "Old text was removed."}
	s.sees("Old text was removed.")
	told <- Said{Text: "The disk is full."}
	s.sees("Good to know · 1 of 2")
	s.tap("[ All right ]")
	s.sees("The disk is full.")
	s.tap("[ All right ]")
	s.sees("[ Keep ]")
	close(told)
}

func TestMemoriesOneByOne(t *testing.T) {
	_, needs := joined()
	chosen := make(chan string, 2)
	choices := []QuestionChoice{{ID: "keep", Label: "Keep it"}, {ID: "drop", Label: "Forget it"}}
	needs.Memory = Memory{
		Waiting: func() ([]Candidate, error) {
			return []Candidate{{ID: "1", Title: "Deploy on Mondays", Body: "The team said so.", Kind: "decision", Choices: choices},
				{ID: "2", Title: "Tabs, not spaces", Choices: choices}}, nil
		},
		ChooseSeen: func(id, choice string, _ time.Time, _ string, _ time.Time) error { chosen <- id + choice; return nil },
	}
	s := sit(t, needs)
	s.sees("Remember this decision? 1 of 2")
	s.show("A MEMORY WAITS")
	s.pass(time.Second)
	s.click("[ Keep it ]")
	s.sees("Tabs, not spaces")
	s.loses("Deploy on Mondays")
	s.pass(time.Second)
	s.click("[ Forget it ]")
	s.loses("Remember this")
	if a, b := <-chosen, <-chosen; a+b != "1keep2drop" && a+b != "2drop1keep" {
		t.Fatalf("chose %s %s", a, b)
	}
}

// What a memory says now is changed or forgotten only as the user has seen it.
func TestMemoryAsSeen(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 8)
	seen := time.Date(2026, 1, 4, 9, 0, 0, 0, time.Local)
	hidden := make(chan []NotTold, 1)
	hidden <- nil
	home := t.TempDir()
	t.Setenv("HOME", home)
	stale, stays := true, make(chan string, 1)
	needs.Memory = Memory{
		Waiting: func() ([]Candidate, error) {
			return []Candidate{{ID: "w", Title: "Use the hose", Replaces: &Remembered{ID: "old", Title: "Use a bucket", Changed: seen.Add(-time.Hour)}, Changed: seen, Choices: []QuestionChoice{{ID: "keep", Label: "Keep"}}}}, nil
		},
		ChooseSeen: func(id, choice string, at time.Time, old string, changed time.Time) error {
			if old != "old" || !changed.Equal(seen.Add(-time.Hour)) {
				t.Error("missing replacement revision")
			}
			did <- id + choice + at.Format("15:04")
			if stale {
				stale = false
				return errors.New("this memory was changed in the meantime; look at it again first")
			}
			return nil
		},
		Search: func(string) ([]Remembered, error) {
			return []Remembered{{ID: "m1", Title: "Water at dusk", Body: "Never at noon.", Kind: "decision", Made: seen, Changed: seen}}, nil
		},
		EditSeen: func(id, title, body, kind string, at time.Time) error {
			did <- id + title + "|" + body + at.Format("15:04")
			return nil
		},
		Forget: func(id, why string, at time.Time) error { did <- id + why + at.Format("15:04"); return nil },
		Stays: func() string {
			select {
			case text := <-stays:
				return text
			default:
				return "" // nobody can say it
			}
		},
		History: func(string) ([]MemoryStep, error) {
			return []MemoryStep{{What: "kept", At: seen}, {What: "changed", At: seen.Add(time.Hour), By: "you", Before: &MemoryText{"Water at dawn", "Early.", "fact"}}}, nil
		},
		BringBack: func(id string, at time.Time) error { did <- "back " + id + at.Format("15:04"); return nil },
		Gone: func() ([]MemoryGone, error) {
			return []MemoryGone{{Kind: "fact", Kept: true, Why: "It leaked", At: seen}, {Kind: "warning", At: seen}, {Title: "Old rake", Kind: "fact", At: seen}}, nil
		},
		WriteFile: func() (string, []byte, error) { return "memories.json", []byte("all of it"), nil },
		LookInFile: func(content []byte) ([]MemoryInFile, error) {
			if string(content) != "all of it" {
				return nil, errors.New("another file")
			}
			return []MemoryInFile{{ID: "f1", Title: "Sow in May"}, {ID: "f2", Title: "Rake"}, {ID: "f3", Title: "Water", Known: true}}, nil
		},
		TakeFromFile: func(_ []byte, ids []string) (int, error) {
			did <- "take " + strings.Join(ids, ",")
			return len(ids), nil
		},
		NotTold: func() ([]NotTold, error) { h := <-hidden; hidden <- h; return h, nil },
		Tell: func(reader, author string, told bool) error {
			did <- fmt.Sprint(reader, "<", author, told)
			<-hidden
			hidden <- []NotTold{{reader, author}}
			return nil
		},
	}
	s := sit(t, needs)
	s.tap("[ Keep ]")
	s.did(did, "wkeep09:00")
	s.sees("This memory was changed in the meantime; look at it again first.")
	s.tap("[ Keep ]") // it waits again
	s.did(did, "wkeep09:00")
	s.menu("Memory")
	s.tap("  Water at dusk", "[ What happened to it ]")
	s.sees("Water at dawn")
	s.show("HISTORY")
	s.tap("[ Bring this text back ]")
	s.did(did, "back m110:00")
	s.tap("  Water at dusk", "[ Change it ]")
	s.press("!")
	s.tap("[ Remember it ]")
	s.did(did, "m1Water at dusk|Never at noon.!09:00")
	s.tap("  Water at dusk", "[ Forget it ]")
	s.sees("Marshal takes this memory out")
	s.sees("can still hold these words")
	s.tap("[ Keep it ]")
	stays <- "2 saved copies of this project still have it."
	s.tap("[ Forget it ]")
	s.sees("2 saved copies of this project")
	s.loses("can still hold these")
	s.press("Too wet")
	s.tap("[ Yes, forget it ]")
	s.did(did, "m1Too wet09:00")

	s.tap("[ Forgotten ones, files and engines ]", "  What was forgotten")
	s.sees("A fact was forgotten")
	s.sees("“It leaked”")
	s.sees("A warning was forgotten")
	s.sees("was only proposed · ")
	s.sees("Old rake")
	s.sees("was only proposed, dropped")
	s.sees("keeps its name.")
	s.show("FORGOTTEN")
	s.sees("Saved copies that Marshal has not cleaned")
	s.loses("themselves are gone")
	s.tap("[ Back ]", "  Save all memories in a file")
	s.tap("[ Save the memories in this folder ]")
	s.sees("It is saved in")
	if got, err := os.ReadFile(filepath.Join(home, "memories.json")); err != nil || string(got) != "all of it" {
		t.Fatalf("%q %v", got, err)
	}
	s.tap("[ Back ]", "  Take memories from a file", "  memories.json")
	s.sees("is here already")
	s.show("A FILE WITH MEMORIES")
	s.tap("● Rake", "[ Keep 1 memory ]") // the file is outside the message
	s.did(did, "take f1")
	s.sees("1 memory is new here.")
	s.tap("[ Forgotten ones, files and engines ]", "  Which engine is told of whose work")
	s.sees("What Engine Two did is told to")
	s.tap("● Engine Two")
	s.did(did, "two<onefalse")
	s.show("WHO IS TOLD")
}

func TestMemoryPage(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 8)
	all := make(chan []Remembered, 1)
	all <- []Remembered{{ID: "m1", Title: "Water at dusk", Body: "Never at noon.", Kind: "decision", By: "Claude"}}
	needs.Memory = Memory{
		Waiting: func() ([]Candidate, error) {
			return []Candidate{{ID: "w", Title: "Use the hose", Body: "It is long.", Kind: "fact", Choices: []QuestionChoice{{ID: "keep", Label: "Keep"}}}}, nil
		},
		ChooseSeen: func(id, choice string, _ time.Time, _ string, _ time.Time) error { did <- id + choice; return nil },
		Search: func(text string) ([]Remembered, error) {
			now := <-all
			all <- now
			if len(now) > 0 && strings.Contains(now[0].Title, text) {
				return now, nil
			}
			return nil, nil
		},
		Add: func(title, body, kind string) error { did <- title + "|" + body + "|" + kind; return nil },
		EditSeen: func(id, title, body, kind string, _ time.Time) error {
			did <- id + title + "|" + body + "|" + kind
			return nil
		},
		Forget: func(id, _ string, _ time.Time) error { <-all; all <- nil; did <- "forget " + id; return nil },
	}
	s := sit(t, needs)
	s.sees("Remember this fact?")
	s.tap("[ Actions ]", "  Memory")
	s.sees("Water at dusk")
	s.show("MEMORY")
	s.press("xyz")
	s.sees("Nothing found.")
	s.press("\x7f\x7f\x7f")
	s.tap("  Use the hose", "[ Keep ]")
	s.did(did, "wkeep")
	s.tap("[ Write one down ]", "Preference")
	s.press("Short words\rNo long ones.")
	s.tap("[ Remember it ]")
	s.did(did, "Short words|No long ones.|preference")
	s.tap("  Water at dusk")
	s.sees("Never at noon.")
	s.sees("from Claude")
	s.tap("[ Change it ]")
	s.press("!")
	s.tap("[ Remember it ]")
	s.did(did, "m1Water at dusk|Never at noon.!|decision")
	s.tap("  Water at dusk", "[ Forget it ]", "[ Yes, forget it ]")
	s.did(did, "forget m1")
	s.sees("Nothing is remembered yet.")
}

// A memory that was kept in another window does not ask here any more.
func TestMemoryKeptElsewhere(t *testing.T) {
	_, needs := joined()
	var mu sync.Mutex
	waiting := []Candidate{{ID: "1", Title: "We ship on Mondays", Choices: []QuestionChoice{{ID: "keep", Label: "Keep"}}}}
	needs.Memory.Waiting = func() ([]Candidate, error) { mu.Lock(); defer mu.Unlock(); return waiting, nil }
	changed := make(chan struct{})
	needs.Memory.WaitingChanged = func(context.Context) <-chan struct{} { return changed }
	s := sit(t, needs)
	s.sees("[ Keep ]")
	mu.Lock()
	waiting = nil
	mu.Unlock()
	changed <- struct{}{}
	s.loses("We ship on Mondays")
	close(changed)
}

func TestForgetWithOlderNotices(t *testing.T) {
	_, needs := joined()
	var forgotten atomic.Bool
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return []Past{{FromUser: true, Text: "When to water?", Withheld: forgotten.Load()}, {Pieces: inOne("In the evening.")}}, nil
	}
	notices := make(chan Said, 5)
	defer close(notices)
	for _, branch := range []string{"Catalog", "Shop", "Basket", "Discount"} {
		notices <- Said{ID: branch, Text: branch + " is connected. Look at the changes, then accept the work."}
	}
	needs.Says = func(context.Context) <-chan Said { return notices }
	kept := []Remembered{{ID: "m", Title: "Water at dusk", Kind: "decision"}}
	needs.Memory.Search = func(string) ([]Remembered, error) { return kept, nil }
	needs.Memory.Forget = func(string, string, time.Time) error {
		kept = nil
		forgotten.Store(true)
		notices <- Said{Forgotten: true, Text: "Marshal will not send this fact again."}
		return nil
	}
	s := sit(t, needs)
	s.sees("Good to know · 1 of 4")
	s.open("Fix the date")
	s.sees("In the evening.")
	s.gone("This part is no longer told to engines.")
	s.menu("Memory")
	s.tap("  Water at dusk", "[ Forget it ]")
	s.sees("Marshal will stop sending")
	s.sees("earlier messages")
	s.sees("already sent")
	s.sees("still see")
	s.sees("cannot undo")
	s.tap("[ Yes, forget it ]")
	s.sees("Nothing is remembered yet.")
	s.sees("Earlier messages in this project")
	s.tap("[ Close ]")
	s.sees("Marshal will not send this fact again.")
	s.sees("This part is no longer told to engines.")
	s.sees("When to water?")
	s.sees("In the evening.")
	s.tap("[ All right ]")
	s.sees("Catalog is connected.")
	notices <- Said{ID: "Catalog", Gone: true}
	s.sees("Shop is connected.")
	s.loses("Catalog is connected.")
}

func TestTellKeptMemoryAgain(t *testing.T) {
	_, n := joined()
	seen := time.Unix(100, 0)
	var told atomic.Bool
	n.Memory.Search = func(string) ([]Remembered, error) {
		return []Remembered{{ID: "one", Title: "Water at dusk", Changed: seen, Withheld: !told.Load()}}, nil
	}
	n.Memory.TellAgain = func(id string, changed time.Time) error {
		if id != "one" || !changed.Equal(seen) {
			return errors.New("This memory has changed.")
		}
		told.Store(true)
		return nil
	}
	s := sit(t, n)
	s.menu("Memory")
	const warning = "Engines are not told this, because it may repeat something you forgot."
	s.sees(warning)
	s.tap("  Water at dusk")
	s.sees(warning)
	s.tap("[ Tell engines again ]")
	s.until("tell engines the displayed memory", told.Load)
	s.loses(warning)
	s.tap("  Water at dusk")
	s.gone("Tell engines again")
}

func TestForgetInAnotherWindow(t *testing.T) {
	_, n := joined()
	notices := make(chan Said)
	defer close(notices)
	n.Says = func(context.Context) <-chan Said { return notices }
	var forgotten atomic.Bool
	n.OpenConversation = func(context.Context, string) ([]Past, error) {
		return []Past{{FromUser: true, Text: "Water at dusk", Withheld: forgotten.Load()}, {Pieces: inOne("All done.")}}, nil
	}
	s := sit(t, n)
	s.open("Fix the date")
	s.sees("All done.")
	s.press("Keep this draft")
	s.sees("Keep this draft")
	forgotten.Store(true)
	notices <- Said{Forgotten: true, Text: "Earlier messages will no longer go to engines."}
	s.sees("This part is no longer told to engines.")
	s.sees("Keep this draft")
}
