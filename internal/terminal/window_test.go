package terminal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// How the engines stand, what is left, this computer, a sign-in, and the journal.
func TestStatesAndActivity(t *testing.T) {
	_, needs := joined()
	needs.EngineStates = func(context.Context) ([]EngineState, error) {
		return []EngineState{{ID: "one", Name: "Engine One", Usable: true, Sentence: "Ready.", Account: "a…@example.org, Pro"},
			{ID: "two", Name: "Engine Two", Sentence: "Nobody is signed in.", SignedOut: true}}, nil
	}
	needs.LimitList = func(context.Context) ([]Limit, error) {
		return []Limit{{Engine: "Engine One", Name: "5h limit", Used: 42, Resets: time.Date(2026, 1, 5, 16, 30, 0, 0, time.Local)}}, nil
	}
	needs.Computer = func(context.Context) ([]Reading, error) {
		return []Reading{{Name: "Memory", Value: "1 of 16 GB free", Warning: "This computer is short of memory."}}, nil
	}
	needs.SignIn = func(_ context.Context, engine string) <-chan StepLine {
		out := make(chan StepLine, 2)
		out <- StepLine{Line: "Open the page for " + engine + ".", Web: "https://example.org"}
		out <- StepLine{Line: "You are signed in.", Done: true}
		close(out)
		return out
	}
	needs.Journal = func(context.Context, int) ([]JournalLine, error) {
		return []JournalLine{{Text: "A turn started."}, {Text: "The turn finished."}}, nil
	}
	s := sit(t, needs)
	s.tap("[ Actions ]", "  Engines and limits")
	s.sees("██████░░░░  58% left of the 5h limit, full again in 2 h 27 min")
	s.sees("This computer is short of memory.")
	s.show("ENGINES AND LIMITS")
	s.tap("[ Sign in to Engine Two ]")
	s.sees("You are signed in.")
	s.tap("[ Close ]", "[ Actions ]", "  Activity")
	s.sees("The turn finished.")
	s.show("ACTIVITY")
}

// The box: a file after an @, a long paste, a picture, a text set aside, what the
// engine offers.
func TestMessageBox(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"deep/er/garden.go", "other.txt", "node_modules/garden.js", "a b.png"} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o700), os.WriteFile(filepath.Join(folder, name), nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	w, needs := joined()
	needs.Project = func(context.Context) Project { return Project{"garden", folder} }
	needs.EngineFunctions = func(context.Context, string) ([]EngineFunction, error) {
		return []EngineFunction{{Name: "Shorten its memory", Text: "/compact"}}, nil
	}
	s := sit(t, needs)
	s.sees("Engine One")
	s.sees(filepath.Base(folder))
	s.press("mail a@b and @")
	s.sees("A file of this project")
	s.press("garden")
	s.sees("deep/er/garden.go")
	s.loses("node_modules")
	s.tap("  deep/er/garden.go")
	s.sees("mail a@b and @deep/er/garden.go")
	s.sees("[ garden.go × ]")
	s.press("@no such") // no file: it was only text
	s.sees("@no such")
	s.loses("A file of this project")
	s.press("\x1b[200~" + strings.ReplaceAll(filepath.Join(folder, "a b.png"), " ", "\\ ") + "\x1b[201~")
	s.sees("[ a b.png × ]")
	s.press("\x1b[200~" + strings.Repeat("a line\r", 40) + "\x1b[201~")
	s.sees("[ Pasted, 40 lines ]")
	s.show("THE BOX")
	s.tap("[ + ]", "Set this text aside")
	s.loses("Pasted")
	s.tap("[ + ]", "What Engine One can do", "  Shorten its memory")
	if m := <-w.sent; m.Text != "/compact" {
		t.Fatalf("sent %q", m.Text)
	}
	<-w.turn
	close(w.stream)
	s.sees("Ready")
	w.stream = make(chan Event)
	s.tap("[ + ]", "Take back: mail")
	s.sees("[ Pasted, 40 lines ]")
	s.tap("[ Send ]")
	m := <-w.sent
	<-w.turn
	if len(m.Files) != 2 || !strings.HasPrefix(m.Text, "mail a@b and @deep/er/garden.go @no such\n\na line\n") {
		t.Fatalf("sent %q with %v", m.Text, m.Files)
	}
	close(w.stream)
	s.sees("Ready")
	s.tap("[ + ]", "An earlier message")
	s.tap("  /compact")
	s.sees("[ + ] /compact")
	s.press(" @garden")
	s.sees("Find: garden")
	s.tap("[ Send ]") // the list lies over everything, so this only closes it
	s.loses("Find: garden")
	s.sees("[ + ] /compact @garden")
	s.glass.mu.Lock()
	s.glass.cells = newGlass(160, 40).cells
	s.glass.mu.Unlock()
	s.device.Resize(160, 40)
	s.press(" @other")
	s.sees("Find: other")
	s.tap("[ Beside ]")
	s.sees("[ Below ]")
	w.stream = make(chan Event)
	s.tap("[ Send ]") // here it sends, with what was typed after the @
	if m := <-w.sent; m.Text != "/compact @garden @other" {
		t.Fatalf("sent %q", m.Text)
	}
	<-w.turn
	close(w.stream)
}

// Actions is searched by plain words, also by others than those on the entry.
func TestActionsSearch(t *testing.T) {
	_, needs := joined()
	s := sit(t, needs)
	s.sees("Ready")
	s.tap("[ Actions ]")
	s.sees("  Settings")
	s.press("theme")
	s.loses("  New conversation")
	s.sees("  Settings")
	s.press("zz")
	s.sees("Nothing found. Try another word.")
}

// Who looks elsewhere is called once; who is here is not.
func TestCalled(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "dig")
	s.press("\x1b[I")
	w.stream <- Event{Kind: Question, QuestionID: "q", Text: "May I?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}}
	s.sees("[ Yes ]")
	s.press("\x1b[O")
	s.taken()                                                       // nothing on the screen tells that this has come
	w.stream <- Event{Kind: Answered, QuestionID: "q", Answer: "y"} // in another window
	w.stream <- Event{Kind: Finished}
	close(w.stream)
	s.wrote("\a") // this terminal has no notices of its own
	s.taken()
	s.glass.mu.Lock()
	defer s.glass.mu.Unlock()
	if n := strings.Count(s.glass.all.String(), "\a"); n != 1 {
		t.Fatalf("called %d times", n)
	}
}

// On a wide screen a page stands beside the conversation, and one can write on.
func TestPageBeside(t *testing.T) {
	_, needs := joined()
	s := sit(t, needs)
	s.sees("Ready")
	s.glass.mu.Lock()
	s.glass.cells = newGlass(160, 40).cells
	s.glass.mu.Unlock()
	s.device.Resize(160, 40)
	s.tap("[ Actions ]", "  Help and updates")
	s.tap("[ Beside ]")
	s.sees("[ Below ]")
	s.show("BESIDE")
	s.sees("A new conversation")
	s.tap("Write to the Marshal")
	s.press("still here")
	s.sees("[ + ] still here")
	s.sees("[ Close ]")
	s.tap("[ Below ]")
	s.sees("[ On top ]")
	s.show("BELOW")
	s.press("\x1b") // the keys are the page's or the box's: Escape closes it in both
	s.loses("[ On top ]")
	s.press("!")
	s.sees("still here!")
}

func TestNarrowStillAndPlain(t *testing.T) {
	_, needs := joined()
	engines, _, _ := needs.Engines(context.Background())
	text := frame(needs, 50, 20, func(w *window) {
		w.engines, w.web = engines, "x"
		w.project.Name = strings.Repeat("a-long-project-name", 4)
	})
	if !strings.Contains(text, "Engine One Large Thorough") || !strings.Contains(text, "Ready") || strings.Contains(text, "Open in browser") {
		t.Fatalf("the model gave way:\n%s", text)
	}
	text = frame(needs, 80, 24, func(w *window) {
		w.able = device.Ability{Plain: true, Few: true, Still: true}
		w.style = Look{Appearance: "dark"}
		w.main.turn = &turn{began: true, since: w.now().Add(-3 * time.Second)}
		w.add(w.main, screen.Entry{Kind: screen.Step, Text: "Read “é”", State: screen.Done})
	})
	if !strings.Contains(text, "* Working  3 s") || !strings.Contains(text, "+ Read “é”") || strings.ContainsAny(text, "─●✓·") {
		t.Fatalf("not plain or not still:\n%s", text)
	}
}

// Quiet things: a newer Marshal, items of the status line, changes in the folder.
func TestUpdateStatusAndChangesAreShown(t *testing.T) {
	_, needs := joined()
	looks := make(chan Look, 1)
	looks <- Look{StatusLine: []string{"branch", "turn"}}
	needs.Settings.Look = func(context.Context) <-chan Look { return looks }
	needs.StatusItem = func(_ context.Context, item string) string { return item + " main +2" }
	needs.Install.NewVersion = func(context.Context) Update { return Update{Newer: true, Version: "9.9"} }
	needs.Install.LookForUpdate = func(context.Context) Update { return Update{Newer: true, Version: "9.9", Sentence: "9.9 is out."} }
	needs.Work = Work{Functions: func(context.Context) []Function { return nil },
		Sources: func(context.Context) ([]Source, error) {
			return []Source{{ID: "folder", Name: "Not committed yet"}}, nil
		},
		Changes: func(_ context.Context, id string) (Diff, error) {
			return Diff{Files: []Changed{{Path: id + ".txt", Change: "added"}}}, nil
		}}
	s := sit(t, needs)
	s.sees("branch main +2 · Ready")
	s.tap("[ Marshal 9.9 is out ]")
	s.sees("9.9 is out.")
	s.tap("[ Close ]", "[ Actions ]", "  Functions")
	s.tap("  What has changed", "  Not committed yet")
	s.sees("folder.txt")
}

// On a light ground the words have dark colours, and the ground stays the terminal's.
func TestLightGround(t *testing.T) {
	v := screen.View{Cols: 100, Rows: 30, Colour: true, OnLight: true, Quit: screen.Button{ID: "q", Label: "Quit"}}
	for few, want := range map[bool]string{false: "1;38;5;24m", true: "1;34m"} {
		v.Few = few
		painted := strings.Join((&screen.Screen{}).Paint(v).Painted, "\n")
		if !strings.Contains(painted, want) || strings.Contains(painted, "36m") || strings.Contains(painted, "48;5") {
			t.Errorf("few %v: %q", few, painted)
		}
	}
}
