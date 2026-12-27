package terminal

import (
	"context"
	"testing"
	"time"
)

// What can wait does not stand before the first message. A report can be kept, and
// still be sent; the earlier ones and what Marshal uses have pages.
func TestInstallPages(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	needs.Install = Install{
		FirstUse: func(context.Context) []Check {
			return []Check{{Name: "Your name in Git", Sentence: "Git does not know it.", CanWait: true}}
		},
		Inventory: func(context.Context) []InventoryLine {
			return []InventoryLine{{Name: "Git", Value: "2.50", From: "git --version"},
				{Name: "Node.js", Value: "18", Problem: "It is too old.", Button: &CheckButton{Label: "Get Node.js", Web: "https://example.org"}}}
		},
		PrepareReport: func(string, string) (Report, error) { return Report{ID: "r", Button: "Send it"}, nil },
		KeepReport: func(id string) Outcome {
			did <- "keep " + id
			return Outcome{Sentence: "Nothing was sent.", File: "/tmp/r.txt"}
		},
		SendReport: func(_ context.Context, id string) Outcome {
			did <- "send " + id
			return Outcome{Sentence: "It was sent.", Sent: true}
		},
		EarlierReports: func() []EarlierReport {
			return []EarlierReport{{About: "It broke", Sentence: "It arrived.", Sent: true}}
		},
	}
	s := sit(t, needs)
	s.sees("Ready")
	s.tap("[ Actions ]", "  Help and updates", "  Is everything ready here")
	s.sees("– Your name in Git, which can wait")
	s.tap("[ Close ]")
	s.loses("Your name in Git") // there is no card about it
	s.tap("[ Actions ]", "  Help and updates", "  What Marshal uses here")
	s.sees("Git: 2.50")
	s.sees("It is too old.")
	s.sees("[ Get Node.js ]")
	s.show("WHAT MARSHAL USES")
	s.tap("[ Close ]", "[ Actions ]", "  Help and updates", "  Earlier reports")
	s.sees("It arrived.")
	s.tap("[ Close ]", "[ Actions ]", "  Help and updates", "  Report a problem", "[ Next ]", "[ Keep it in a file and send nothing ]")
	s.did(did, "keep r")
	s.sees("It is kept in /tmp/r.txt")
	s.tap("[ Send it ]")
	s.did(did, "send r")
	s.sees("It was sent.")
	s.loses("[ Send it ]")
}

// A crash question that was answered in another window goes, one that was answered here does
// not come back by an older answer, and the same one again holds no click back.
func TestCrashAnsweredElsewhere(t *testing.T) {
	_, needs := joined()
	frame(needs, 100, 30, func(w *window) {
		answers := make(chan *CrashQuestion)
		w.needs.Install.Crashed = func(context.Context) (*CrashQuestion, *Outcome) { return <-answers, nil }
		ask := func(q *CrashQuestion) {
			w.askCrashed()
			answers <- q
			(<-w.posts)()
		}
		q := &CrashQuestion{ID: "x", Sentence: "May it go?", Choices: []QuestionChoice{{ID: "y", Label: "Send"}}}
		ask(q)
		w.moved = time.Time{}
		if ask(q); w.crash == nil || !w.moved.IsZero() {
			t.Error("the same question is taken for another one")
		}
		if ask(nil); w.crash != nil || w.moved.IsZero() {
			t.Error("the card stays")
		}
		ask(q)
		w.askCrashed()
		w.crashNote(*w.crash).do[0]() // the click comes before the answer
		answers <- q
		if (<-w.posts)(); w.crash != nil {
			t.Error("the answered card is back")
		}
	})
}

// A newer Marshal is not offered any more once it is installed.
func TestNewerIsTakenBack(t *testing.T) {
	_, needs := joined()
	found := make(chan Update, 1)
	found <- Update{Newer: true, Version: "9.9"}
	needs.Install.NewVersion = func(context.Context) Update { u := <-found; found <- u; return u }
	s := sit(t, needs)
	s.sees("Marshal 9.9 is out")
	<-found
	found <- Update{}
	s.post(func(w *window) { w.lookAround() })
	s.loses("Marshal 9.9 is out")
}

func TestGitName(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	needs.Install = Install{
		FirstUse: func(context.Context) []Check {
			return []Check{{Name: "Your name in Git", Sentence: "Git does not know it.", CanWait: true, Button: &CheckButton{Label: "Tell Git your name", Step: StepGitName}}}
		},
		SaveGitName: func(_ context.Context, name, email string) error { did <- name + "|" + email; return nil },
	}
	s := sit(t, needs)
	s.menu("Help and updates")
	s.tap("  Is everything ready here", "[ Tell Git your name ]")
	s.press("Ada Gardener")
	s.tap("[ Save it ]")
	s.sees("your email in the line under it")
	s.press("\rada@example.org")
	s.tap("[ Save it ]")
	s.did(did, "Ada Gardener|ada@example.org")
	s.sees("Git knows your name now.")
}

func TestFirstUseShowsEveryWay(t *testing.T) {
	w, needs := joined()
	needs.Install.FirstUse = func(context.Context) []Check {
		return []Check{{Name: "Git", Sentence: "Git is missing.", Button: &CheckButton{Label: "Get Git", Web: "https://example.org/git"}},
			{Name: "An engine", Sentence: "One of these is enough.", Ways: []Check{
				{Name: "One", Button: &CheckButton{Label: "Get One", Web: "https://example.org/one"}},
				{Name: "Two", Button: &CheckButton{Label: "Sign in to Two", Web: "https://example.org/two"}}}}}
	}
	s := sit(t, needs)
	s.sees("[ Get Git ]")
	s.sees("[ Get One ]")
	s.show("FIRST USE")
	s.tap("[ Sign in to Two ]")
	s.did(w.browser, "https://example.org/two")
}

func TestReportFromTheError(t *testing.T) {
	w, needs := joined()
	reported := make(chan string, 1)
	needs.Install.PrepareReport = func(words, contact string) (Report, error) {
		if contact != "desk" {
			t.Error("missing contact")
		}
		reported <- words
		return Report{}, nil
	}
	needs.Install.SendReport = func(context.Context, string) Outcome { return Outcome{} }
	s := sit(t, needs)
	s.say(w, "hello")
	w.stream <- Event{Kind: Failed, Text: "The engine broke off."}
	close(w.stream)
	s.tap("[ Report this ]")
	s.sees("▌ The engine broke off.")
	s.tap("How to reach you")
	s.press("desk")
	s.sees("desk")
	s.tap("[ Done ]")
	s.sees("desk")
	s.tap("[ Next ]")
	s.did(reported, "The engine broke off.")
}

func TestRemoveMarshal(t *testing.T) {
	_, n := joined()
	n.Settings.List = func(context.Context) ([]SettingGroup, error) { return nil, nil }
	did := make(chan string, 3)
	n.Install.Uninstall = func() error { did <- "removed"; return nil }
	s := sit(t, n)
	s.menu("Settings")
	const remove = "Remove Marshal from this computer"
	s.tap(remove)
	s.sees("local reports")
	s.tap("[ Cancel ]", remove)
	s.sees("[ Yes, remove Marshal ]")
	select {
	case <-did:
		t.Fatal("removed before confirmation")
	default:
	}
	s.tap("[ Yes, remove Marshal ]")
	s.did(did, "removed")
	s.sees("Marshal was removed.")
	s.loses("Yes, remove Marshal")
}
