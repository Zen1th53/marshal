package terminal

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// says is a window that is told things.
func says(t *testing.T, change func(*Needs)) (*seat, chan Said) {
	_, needs := joined()
	told := make(chan Said)
	needs.Says = func(context.Context) <-chan Said { return told }
	if change != nil {
		change(&needs)
	}
	t.Cleanup(func() { close(told) })
	return sit(t, needs), told
}

// A card is put right and taken back; what the user has put away comes back only after it
// was gone.
func TestSaidChanges(t *testing.T) {
	s, told := says(t, nil)
	held := Said{ID: "held", Text: "An older Marshal still has this folder open."}
	told <- held
	told <- Said{ID: "memories", Text: "1 kept, 1 waiting for your word."}
	s.sees("Good to know · 1 of 2")
	told <- Said{ID: "memories", Text: "2 kept."}
	told <- Said{ID: "held", Gone: true}
	s.sees("2 kept.")
	s.loses("1 of 2")
	s.tap("[ All right ]")
	s.loses("Good to know")
	told <- Said{ID: "memories", Text: "3 kept."}
	told <- held
	s.sees("still has this folder open")
	if strings.Contains(s.glass.text(), "1 of 2") {
		t.Error("what was put away is there again")
	}
	s.tap("[ All right ]")
	s.loses("Good to know")
	told <- Said{ID: "held", Gone: true}
	told <- held
	s.sees("still has this folder open")
}

// A long list on a card can be read with its buttons, and one click leads to the settings.
func TestSaidLeadsToSettings(t *testing.T) {
	var lines []string
	for _, one := range strings.Fields("Updates Notices Movement Memory Engines Workers Limits Minutes Silence Effort Look Page Reports") {
		lines = append(lines, one+": taken over")
	}
	s, told := says(t, func(n *Needs) {
		n.Settings.List = func(context.Context) ([]SettingGroup, error) {
			return []SettingGroup{{Heading: "Marshal", Settings: []Setting{{ID: "u", Title: "Look for a newer Marshal", Words: "No"}}}}, nil
		}
	})
	told <- Said{ID: "settings", Text: "Your settings of the earlier Marshal are here.", More: strings.Join(lines, "\n"), Opens: SaidSettings}
	s.sees("Your settings of the earlier Marshal are here.")
	s.sees("Reports: taken over")
	s.show("A LONG CARD")
	s.tap("[ Open the settings ]")
	s.sees("Look for a newer Marshal")
	s.tap("[ Close ]")
	s.sees("[ Open the settings ]") // looking settles nothing
}

// A page that this window does not have gets no button.
func TestSaidWithoutPage(t *testing.T) {
	s, told := says(t, func(n *Needs) { n.Work.Branches = nil })
	told <- Said{Text: "Work waits.", Opens: SaidBranch, Which: "old/hours"}
	s.sees("Work waits.")
	if strings.Contains(s.glass.text(), "Look at") {
		t.Error("a button leads nowhere")
	}
}

// Finished work of an earlier Marshal is looked at with one click, and taken in on that page.
func TestSaidLeadsToBranch(t *testing.T) {
	var mu sync.Mutex
	var runs []Run
	s, told := says(t, func(n *Needs) {
		n.Work.Runs = func() ([]Run, error) { mu.Lock(); defer mu.Unlock(); return slices.Clone(runs), nil }
		n.Work.Branches = func(context.Context) ([]Branch, error) {
			return []Branch{{Name: "old/hours", Title: "Make hours.txt", Ahead: 1, At: time.Date(2026, 1, 5, 8, 27, 0, 0, time.Local)}}, nil
		}
		n.Work.BranchChanges = func(_ context.Context, branch string) (Diff, error) {
			return Diff{Files: []Changed{{Path: "hours.txt", Change: "added", Added: 1, Lines: []DiffLine{{Kind: "added", New: 1, Text: "nine to five"}}}}}, nil
		}
		n.Work.Bring = func(_ context.Context, branch string) error {
			mu.Lock()
			defer mu.Unlock()
			runs = append(runs, Run{ID: "r", Task: Task{Title: "Make hours.txt"}, State: RunFinished, Branch: branch, Report: "Taken in."})
			return nil
		}
	})
	told <- Said{ID: "waits", Text: "“Make hours” was finished in the earlier Marshal and waits to be merged.", Opens: SaidBranch, Which: "old/hours"}
	s.tap("[ Look at it ]")
	s.sees("1 commit")
	s.sees("hours.txt  ")
	s.sees("New file")
	s.show("THE BRANCH")
	s.tap("  hours.txt")
	s.sees("nine to five")
	s.tap("[ Take it in ]")
	s.sees("Taken in.")
	s.show("ITS WORK")
	s.tap("[ Close ]", "[ Look at it ]") // it is in already, so its work comes at once
	s.sees("Taken in.")
}

// A branch that an open older Marshal still holds is not said to be gone. The page says why it
// waits, and looks again with one click.
func TestBranchIsHeld(t *testing.T) {
	const why = "Hours wait. The older Marshal still has this folder open."
	var held kept[string]
	held.set(why)
	hours := []Branch{{Name: "old/hours", Title: "Make hours.txt", Ahead: 1}}
	s, told := says(t, func(n *Needs) {
		n.Work.Branches = func(context.Context) ([]Branch, error) {
			if held.get() != "" {
				return nil, nil
			}
			return hours, nil
		}
		n.Work.BranchesHeld = func(context.Context) (string, error) { return held.get(), nil }
	})
	told <- Said{ID: "waits", Text: "Work waits.", Opens: SaidBranch, Which: "old/hours"}
	s.tap("[ Look at it ]")
	s.sees(why)
	if text := s.glass.text(); strings.Contains(text, "not there any more") {
		t.Fatal(text)
	}
	held.set("")
	s.tap("[ Look again ]")
	s.sees("Make hours.txt")
	s.loses(why)

	held.set(why)
	s.post((*window).openBranches)
	s.sees(why)
	if text := s.glass.text(); strings.Contains(text, "There is no other branch") {
		t.Fatal(text)
	}
	held.set("")
	s.tap("[ Look again ]")
	s.sees("old/hours")
	s.loses(why)

	held.set(why)
	s.post((*window).openBranches)
	s.sees(why)
	held.set("")
	told <- Said{ID: "ready", Text: "Hours can be taken in.", Opens: SaidBranch, Which: "old/hours"}
	s.sees("old/hours")
	s.loses(why)
}

// What is put away here is told, so that it can go in the other windows too.
func TestPutAwayIsTold(t *testing.T) {
	away := make(chan string, 2)
	s, told := says(t, func(n *Needs) { n.PutAway = func(_ context.Context, id string) { away <- id } })
	told <- Said{ID: "held", Text: "An older Marshal has this folder open too."}
	s.tap("[ All right ]")
	s.did(away, "held")
	s.loses("Good to know")
}

// What comes of a Forget stands right behind the card that promises it, before all that was
// said earlier. Said again with the same words after it was put away, it is there again.
func TestResultOfForgetComesNext(t *testing.T) {
	s, told := says(t, nil)
	for _, branch := range []string{"Catalog", "Shop", "Basket"} {
		told <- Said{ID: branch, Text: branch + " is connected."}
	}
	const id, result = "copies", "One saved copy could not be cleaned."
	told <- Said{ID: id, Text: "The start has cleaned one."}
	for range 2 {
		told <- Said{Forgotten: true, Text: "Marshal names the copies that it cannot clean."}
		told <- Said{ID: id, Gone: true}
		told <- Said{ID: id, Text: "Marshal is taking it out of the copies."}
		told <- Said{ID: id, Gone: true}
		told <- Said{ID: id, Text: result, More: "The copy of Monday"}
		s.sees("1 of 5")
		s.sees("Marshal names the copies")
		s.tap("[ All right ]")
		s.sees("1 of 4")
		s.sees(result)
		s.sees("The copy of Monday")
		s.tap("[ All right ]")
		s.sees("Catalog is connected.")
		s.loses(result)
	}
}

// One that is taken back only to be said anew keeps its place, also when the card before it was
// put away meanwhile.
func TestSaidAnewKeepsItsPlace(t *testing.T) {
	s, told := says(t, nil)
	told <- Said{ID: "Catalog", Text: "Catalog is connected."}
	told <- Said{Forgotten: true, Text: "Marshal names the copies that it cannot clean."}
	told <- Said{ID: "copies", Text: "Marshal is taking it out of the copies."}
	s.sees("1 of 3")
	s.tap("[ All right ]")
	s.sees("Marshal is taking it out")
	told <- Said{ID: "copies", Gone: true}
	told <- Said{ID: "copies", Text: "One saved copy could not be cleaned."}
	s.sees("One saved copy could not be cleaned.")
	s.sees("1 of 2")
}
