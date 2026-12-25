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
	needs.Told = func(context.Context) <-chan string { t.Error("asked for the sentences too"); return nil }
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
	s.show("THE BRANCH")
	s.tap("  hours.txt")
	s.sees("nine to five")
	s.tap("[ Take it in ]")
	s.sees("Taken in.")
	s.show("ITS WORK")
	s.tap("[ Close ]", "[ Look at it ]") // it is in already, so its work comes at once
	s.sees("Taken in.")
}

// What an earlier Marshal has left is shown, and no click here removes it.
func TestOlderLeftoversStay(t *testing.T) {
	_, needs := joined()
	needs.Work.Functions = func(context.Context) []Function { return nil }
	needs.Work.Leftovers = func(context.Context) ([]Leftover, error) {
		return []Leftover{{ID: "o", Title: "Hours", Folder: true, Size: 2048, Branch: "old/hours", Older: true}}, nil
	}
	needs.Work.RemoveLeftovers = func(context.Context, []string, bool, bool) (Removed, error) {
		t.Error("removed")
		return Removed{}, nil
	}
	s := sit(t, needs)
	s.tap("[ Functions ]", "  What old work has left")
	s.sees("belongs to the earlier Marshal, so it stays as it is")
	s.tap("  Hours")
	s.sees("old/hours")
	s.show("LEFT BY AN EARLIER ONE")
	if strings.Contains(s.glass.text(), "Remove") {
		t.Error("it can be removed")
	}
}
