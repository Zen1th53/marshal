package terminal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Whatever list of settings comes is shown; one click opens a setting, one sets
// it; the look follows.
func TestSettings(t *testing.T) {
	_, needs := joined()
	done := make(chan string, 8)
	looks := make(chan Look, 2)
	looks <- Look{StatusLine: []string{"engine", "turn"}}
	appearance, files := "Dark", "Free"
	option := func(name, now string) SettingOption {
		return SettingOption{ID: strings.ToLower(name), Name: name, Chosen: name == now}
	}
	needs.Settings = Settings{
		List: func(context.Context) ([]SettingGroup, error) {
			return []SettingGroup{{"Look", []Setting{
				{ID: "appearance", Title: "Appearance", Why: "Change it at night.", Kind: SettingChoice, Words: appearance,
					Parts: []SettingPart{{Options: []SettingOption{option("Dark", appearance), option("Light", appearance)}}}},
				{ID: "line", Title: "Status line", Kind: SettingItems, Words: "2 of 6", PerProject: true, Default: true,
					Items: []SettingItem{{ID: "project", Name: "Project"}, {ID: "clock", Name: "Clock", On: true, Earlier: true}}},
			}}, {"A seventh", []Setting{{ID: "files", Title: "File changes", Kind: SettingOnOff, Words: files, Default: true,
				Parts: []SettingPart{{Options: []SettingOption{option("Free", files), option("Ask", files)}}}}}}}, nil
		},
		Set: func(_ context.Context, id, o string) error {
			if id == "files" {
				files = "Ask"
			} else {
				appearance = "Light"
				looks <- Look{Appearance: o, StatusLine: []string{"engine", "turn"}}
			}
			done <- id + "=" + o
			return nil
		},
		ShowItem: func(i string, on bool) error { done <- i; return nil },
		MoveItem: func(i string, earlier bool) error { done <- "move " + i; return nil },
		OnlyHere: func(id string, own bool) error { done <- "here " + id; return nil },
		Reset:    func(id string) error { done <- "reset " + id; return nil },
		Look:     func(context.Context) <-chan Look { return looks },
	}
	s := sit(t, needs)
	s.until("follow the status line", func() bool { return !strings.Contains(s.glass.text(), "garden · ") })
	s.menu("Settings")
	s.sees("File changes")
	s.pass(time.Second)
	click := func(label, want string) {
		t.Helper()
		s.pass(time.Second)
		s.click(label)
		if got := <-done; got != want {
			t.Fatalf("a click on %s did %q", label, got)
		}
	}
	click("File changes", "files=ask") // two options: no opening
	s.until("show it", func() bool { return !strings.Contains(s.glass.text(), "Free") })
	s.pass(time.Second)
	s.click("Appearance")
	s.sees("● Dark")
	s.sees("Change it at night.")
	click("  Light", "appearance=light")
	s.sees("● Light")
	s.show("SETTINGS")
	s.until("turn light", func() bool {
		s.glass.mu.Lock()
		defer s.glass.mu.Unlock()
		return strings.Contains(s.glass.all.String(), "48;5;255")
	})
	s.pass(time.Second)
	s.click("Status line")
	s.sees("● Clock")
	s.loses("● Light") // one is open at a time
	click("● Clock", "clock")
	click("[ ↑ Clock ]", "move clock")
	click("[ Only in this project ]", "here line")
	click("[ Everything back to the default ]", "reset ")
}

// What is not connected says so on its page, and nothing breaks.
func TestNothingConnected(t *testing.T) {
	_, needs := joined()
	s := sit(t, needs)
	for entry, says := range map[string]string{"Settings": "The settings cannot be reached", "Functions": "The functions cannot be reached",
		"Help and updates": "Checks, updates and reports cannot be"} {
		s.menu(entry)
		s.sees(says)
		s.press("\x1b")
		s.loses(says)
	}
}

// From an order to merged work, by clicks: plan, build, a worker's question while
// the conversation is shown, its changes, the review, the merge.
func TestFunctions(t *testing.T) {
	_, needs := joined()
	streams := map[string]chan Event{"p": make(chan Event), "b": make(chan Event), "r": make(chan Event)}
	prepared := make(chan bool, 2)
	did, saving := make(chan string, 8), make(chan bool)
	run := Run{ID: "b", Task: Task{Title: "Water the beds"}, Engine: "one", Model: "large", State: RunRunning, Started: time.Date(2026, 1, 5, 14, 2, 0, 0, time.Local)}
	runs := make(chan Run, 1)
	runs <- run
	change := func(f func(*Run)) { r := <-runs; f(&r); runs <- r }
	needs.Work = Work{
		Functions: func(context.Context) []Function {
			return []Function{{ID: "plan", Name: "Plan", Does: "Splits an order into tasks.", Ready: true},
				{ID: "build", Name: "Build", Does: "Gives a task to a worker.", Ready: len(prepared) > 0, Why: "There is no Git repository.",
					Prepare: &Preparation{"Prepare this folder", "Makes a repository and a first commit."}},
				{ID: "review", Name: "Review", Why: "No worker has finished yet."},
				{ID: "deliver", Name: "Deliver", Does: "Merges.", Ready: true}}
		},
		Plan: func(_ context.Context, text string, _ []File, c Choice) <-chan Event {
			did <- text + c.EngineID
			return streams["p"]
		},
		Tasks:     func() ([]Task, error) { return []Task{{ID: "1", Title: "Water the beds", Do: "Every evening"}}, nil },
		TasksText: func() (string, string, error) { return "Water the beds\n", "one", nil },
		Prepare:   func(context.Context) error { prepared <- true; return nil },
		SaveTasks: func(text, revision string) ([]Task, error) { saving <- true; did <- text; return nil, nil },
		Build:     func(_ context.Context, t Task, _ Choice) <-chan Event { did <- t.ID; return streams["b"] },
		Review:    func(_ context.Context, run string, _ Choice) <-chan Event { did <- run; return streams["r"] },
		Runs:      func() ([]Run, error) { r := <-runs; runs <- r; return []Run{r}, nil },
		Diff: func(context.Context, string) (Diff, error) {
			return Diff{Files: []Changed{{Path: "beds.txt", Change: "changed", Added: 1, Removed: 1,
				Lines: []DiffLine{{"removed", 1, 0, "dry"}, {"added", 0, 1, "wet"}}}}}, nil
		},
		Accept: func(context.Context, string, string, string) (Delivery, error) {
			var err error
			change(func(r *Run) {
				if r.Why == "" {
					r.Why, err = "tried", errors.New("Your branch has changes that are not saved.")
				} else {
					r.State = RunAccepted
				}
			})
			if err != nil {
				return Delivery{}, err
			}
			return Delivery{Into: "main"}, nil
		},
		AnswerJob: func(job, question, choice string) error { did <- job + question + choice; return nil },
	}
	s := sit(t, needs)
	s.sees("Engine One Large Thorough")
	expect := func(want string) {
		t.Helper()
		if got := <-did; got != want {
			t.Fatalf("did %q, not %q", got, want)
		}
	}
	click := func(label string) { t.Helper(); s.sees(label); s.pass(time.Second); s.click(label) }

	s.press("Make the garden green")
	s.sees("Make the garden green")
	s.menu("Functions")
	s.sees("No worker has finished yet.")
	s.show("FUNCTIONS")
	click("[ Prepare this folder ]")
	s.loses("no Git repository")
	click("  Plan")
	s.sees("▌ Make the garden green") // what was written is taken over
	click("[ Split it into tasks ]")
	expect("Make the garden greenone")
	streams["p"] <- Event{Kind: TextPiece, Job: "p", Text: "One task."}
	s.sees("One task.")
	streams["p"] <- Event{Kind: Finished, Job: "p"}
	close(streams["p"])
	click("[ Show the tasks ]")
	click("[ Change the tasks ]")
	s.sees("▌ Water the beds")
	s.press("\rWeed")
	s.sees("▌ Weed")
	click("[ Save the tasks ]")
	s.press("!") // too late for this saving, and no harm to it
	s.sees("▌ Weed!")
	<-saving
	expect("Water the beds\nWeed")
	click("Water the beds – Every evening")
	expect("1")
	streams["b"] <- Event{Kind: Thinking, Job: "b", On: true}
	s.sees("Build: Water the beds")
	s.show("A WORKER")
	click("[ Back to the conversation ]")
	s.sees("[ 1 at work ]")
	streams["b"] <- Event{Kind: Question, Job: "b", QuestionID: "q", Text: "With the hose?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}}
	click("[ A worker asks ]")
	click("[ Yes ]")
	expect("bqy")
	streams["b"] <- Event{Kind: Finished, Job: "b"}
	change(func(r *Run) { r.State, r.Branch, r.Report = RunFinished, "worker-1", "The **beds** are wet." })
	close(streams["b"])
	click("[ Show the result ]")
	s.sees("The beds are wet.")
	s.sees("finished · Engine One · Large")
	click("[ Show the changes ]")
	s.sees("1 + wet")
	s.show("CHANGES")
	click("[ Back ]")
	click("[ Let fresh eyes look at it ]")
	expect("b")
	s.sees("[ Stop this work ]")
	change(func(r *Run) { r.Review = &Review{Findings: []Finding{{"beds.txt:1", "Too wet.", "low"}}} })
	streams["r"] <- Event{Kind: Finished, Job: "r"}
	close(streams["r"])
	click("[ Show the result ]")
	s.sees("Too wet.")
	s.show("A RUN")
	click("[ Merge it into your branch ]")
	s.sees("Your branch has changes that are not saved.")
	click("[ Merge it into your branch ]")
	s.sees("The work is now in main.")
	s.sees("merged · ")
	s.loses("[ Merge it")
}

// The first use, an update, a report and a crash.
func TestInstall(t *testing.T) {
	_, needs := joined()
	folder := t.TempDir()
	if err := os.Mkdir(filepath.Join(folder, "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	needs.Project = func(context.Context) Project { return Project{"garden", folder} }
	went, answered, words := make(chan string, 1), make(chan string, 1), make(chan string, 1)
	ready := make(chan bool, 1)
	ready <- false
	asked := make(chan int, 1)
	asked <- 0
	needs.Install = Install{
		Version: func() string { return "1.1.0" },
		FirstUse: func(context.Context) []Check {
			ok := <-ready
			ready <- ok
			return []Check{{Name: "Git", Ready: true}, {Name: "A project folder", Ready: ok, Sentence: "This is your home folder.",
				Button: &CheckButton{Label: "Choose a folder", Step: "choose-folder"}}}
		},
		OpenFolder: func(_ context.Context, f string) error { <-ready; ready <- true; went <- f; return nil },
		LookForUpdate: func(context.Context) Update {
			return Update{Newer: true, Version: "1.2.0", Sentence: "Marshal 1.2.0 is there."}
		},
		InstallUpdate: func(context.Context, string) <-chan UpdateLine {
			lines := make(chan UpdateLine, 2)
			lines <- UpdateLine{Line: "Downloading"}
			lines <- UpdateLine{Line: "It runs after a restart.", Done: true}
			close(lines)
			return lines
		},
		PrepareReport: func(w string, _ string) (Report, error) {
			return Report{"7", []ReportField{{"Your words", w}}, "Send this"}, nil
		},
		SendReport: func(_ context.Context, id string) Outcome {
			words <- id
			return Outcome{Sentence: "Thank you.", Sent: true}
		},
		Crashed: func(context.Context) (*CrashQuestion, *Outcome) {
			n := <-asked
			asked <- n + 1
			if n > 0 {
				return nil, nil
			}
			return &CrashQuestion{ID: "c", Sentence: "Marshal ended unexpectedly.", Fields: []ReportField{{"Place", "window"}},
				Choices: []QuestionChoice{{ID: "once", Label: "Send this one"}}}, nil
		},
		AnswerCrash: func(_ context.Context, q, c string) Outcome {
			answered <- q + c
			return Outcome{Sentence: "It was sent."}
		},
	}
	s := sit(t, needs)
	click := func(label string) { t.Helper(); s.sees(label); s.pass(time.Second); s.click(label) }
	click("[ What it holds ]")
	s.sees("window")
	click("[ Close ]")
	click("[ Send this one ]")
	if a := <-answered; a != "conce" {
		t.Fatal(a)
	}
	s.sees("It was sent.")
	s.sees("This is your home folder.")
	s.show("FIRST USE")
	click("[ Choose a folder ]")
	click("  inner")
	s.sees("Folder inner")
	click("[ Work in this folder ]")
	if f := <-went; f != filepath.Join(folder, "inner") {
		t.Fatal(f)
	}
	s.loses("home folder")
	s.menu("Help and updates")
	s.sees("Marshal 1.1.0")
	click("Look for a newer Marshal")
	click("[ Install 1.2.0 ]")
	s.sees("It runs after a restart.")
	s.loses("[ Install")
	click("[ Back ]")
	click("Report a problem")
	s.sees("What went wrong?")
	s.press("It fell over")
	s.sees("▌ It fell over")
	click("[ Next ]")
	s.sees("Your words")
	s.show("A REPORT")
	click("[ Send this ]")
	if id := <-words; id != "7" {
		t.Fatal(id)
	}
	s.sees("Thank you.")
}

func TestChangedTaskListKeepsEditor(t *testing.T) {
	w := newWindow(Needs{}, nil)
	w.ctx = context.Background()
	w.needs.Work.TasksText = func() (string, string, error) { return "Water\n", "first", nil }
	w.needs.Work.SaveTasks = func(text, revision string) ([]Task, error) {
		if text != "Water daily" || revision != "first" {
			t.Errorf("save %q from %q", text, revision)
		}
		return nil, errors.New("The tasks changed.")
	}
	w.openTasks()
	(<-w.posts)()
	p := w.page
	p.sheet.field.Insert(" daily")
	p.sheet.rows(80)[0].do()
	(<-w.posts)()
	if w.page != p || p.failed == "" || p.sheet.field.String() != "Water daily" {
		t.Fatal("lost a conflicting task edit")
	}
}
