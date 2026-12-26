package terminal

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// kept is what another window changes while this one is open.
type kept[T any] struct {
	mu  sync.Mutex
	now T
}

func (k *kept[T]) set(v T) { k.mu.Lock(); defer k.mu.Unlock(); k.now = v }
func (k *kept[T]) get() T  { k.mu.Lock(); defer k.mu.Unlock(); return k.now }

// What the other window decides, saves and proposes is heard here, with the signal and
// without it, also on a page that is open.
func TestTheOtherWindowIsHeard(t *testing.T) {
	for _, signals := range []bool{true, false} {
		_, needs := joined()
		var runs kept[[]Run]
		var copies kept[[]SavedCopy]
		done := Run{ID: "a", Task: Task{Title: "Dig a pond"}, State: RunFinished, Branch: "b"}
		needs.Work.Runs = func() ([]Run, error) { return runs.get(), nil }
		needs.Copies = Copies{List: func() ([]SavedCopy, int, error) { return copies.get(), 0, nil }, Save: func() error { return nil }}
		changed := make(chan struct{})
		if signals {
			needs.Changed = func(context.Context) <-chan struct{} { return changed }
		}
		s := sit(t, needs)
		if !signals {
			s.post(func(w *window) { w.followChanges(5 * time.Millisecond) })
		}
		tell := func() {
			if signals {
				changed <- struct{}{}
			}
		}
		s.sees("Ready")
		runs.set([]Run{done})
		tell()
		s.sees("[ A result waits for you ]")
		s.post(func(w *window) { w.openCopies() })
		s.until("read the copies", func() bool { return s.within(func(w *window) bool { return w.page != nil && !w.page.waiting }) })
		copies.set([]SavedCopy{{ID: "c", Name: "orchard", Made: time.Date(2026, 1, 2, 9, 0, 0, 0, time.Local)}})
		tell()
		s.sees("orchard")
		s.post(func(w *window) { w.openRuns("All workers", nil) })
		s.sees("Dig a pond")
		done.State = RunAccepted
		runs.set([]Run{done})
		tell()
		s.loses("[ A result waits for you ]")
		s.loses("ready for you")
		if signals {
			close(changed)
		}
	}
}

// A worker that met a limit waits for the user, until another one goes on from it.
func TestLimitedWorkerWaits(t *testing.T) {
	_, needs := joined()
	limited := Run{ID: "a", Task: Task{Title: "Dig a pond"}, State: RunFailed, Branch: "b", Empty: true, Limit: &UsedUp{Engine: "one"}}
	var runs kept[[]Run]
	runs.set([]Run{limited})
	needs.Work.Runs = func() ([]Run, error) { return runs.get(), nil }
	did := make(chan string, 1)
	needs.Work.Accept = func(context.Context, string) (Delivery, error) { return Delivery{}, nil }
	needs.Work.Decline = func(_ context.Context, id string) (Delivery, error) {
		declined := limited
		declined.State = RunDeclined
		runs.set([]Run{declined})
		did <- id
		return Delivery{Branch: "marshal/raw-name"}, nil
	}
	s := sit(t, needs)
	s.tap("[ A worker met a limit ]")
	s.sees("A limit of Engine One is used up.")
	runs.set([]Run{limited, {ID: "n", From: "a", State: RunRunning, Task: limited.Task}})
	s.post((*window).lookAround)
	s.loses("[ A worker met a limit ]")
	s.sees("A worker goes on with it now.")
	s.loses("[ Put it aside ]")
	runs.set([]Run{limited})
	s.post((*window).lookAround)
	s.tap("[ Put it aside ]")
	s.did(did, "a")
	s.sees("The work is put aside.")
	s.loses("[ A worker met a limit ]")
	if text := s.glass.text(); strings.Contains(text, "raw-name") {
		t.Fatal(text)
	}
}

func TestWhatWaitsIsCounted(t *testing.T) {
	if !(Run{State: RunFailed, Branch: "b", Limit: &UsedUp{}}).met() || (Run{State: RunFailed, Branch: "b", Limit: &UsedUp{}, Settled: true}).met() {
		t.Error("who waits")
	}
	met, done := Run{State: RunFailed, Branch: "b", Limit: &UsedUp{}}, Run{State: RunFinished, Branch: "b"}
	for want, all := range map[string][]Run{"": nil, "A worker met a limit": {met}, "2 pieces of work wait for you": {met, done}, "2 workers met a limit": {met, met},
		"2 results wait for you": {done, done}} {
		if got := (&window{results: all}).resultsButton().Label; got != want {
			t.Errorf("%q, not %q", got, want)
		}
	}
}

// The last line asks again as soon as the list knows better than it does.
func TestUsedUpLimitIsAskedAgain(t *testing.T) {
	_, needs := joined()
	var asked kept[int]
	needs.Limits = func(context.Context) string {
		asked.set(asked.get() + 1)
		if asked.get() == 1 {
			return "Engine One 5h 0% left"
		}
		return "Engine One 5h 58% left"
	}
	needs.LimitList = func(context.Context) ([]Limit, error) {
		return []Limit{{Engine: "Engine One", Name: "5h limit", Used: 42}}, nil
	}
	needs.Settings.Look = func(context.Context) <-chan Look {
		looks := make(chan Look, 1)
		looks <- Look{StatusLine: []string{"engine", "turn", "limits"}}
		return looks
	}
	s := sit(t, needs)
	s.lastHas("5h 0% left")
	s.lastHas("5h 58% left")
}

// An answer that begins with "No" is none where another one is the no, whose words name it.
func TestSkipIsTheNo(t *testing.T) {
	choices := []QuestionChoice{{Label: "Yes — New words"}, {Label: "No — The same words"}, {Label: "Skip this question", No: true}}
	var labels []string
	for _, b := range answerButtons(1, choices, true) {
		labels = append(labels, b.Label)
	}
	if got := strings.Join(labels, "|"); got != "Yes — New words|No — The same words|Skip this question|Skip this question, and say why" {
		t.Error(got)
	}
	if saysNo(choices, 1) || saysNo([]QuestionChoice{{Label: "No — The same words"}}, 0) || !saysNo([]QuestionChoice{{Label: "No, never"}}, 0) {
		t.Error("the wrong one says no")
	}
}

// Why an engine asks stands above what it wants to change, so it is seen while the card is
// folded.
func TestReasonIsNotFolded(t *testing.T) {
	_, needs := joined()
	text := frame(needs, 100, 40, func(w *window) {
		w.main.turn = &turn{began: true}
		w.question(w.main, w.main.turn, Event{Kind: Question, QuestionID: "q", Reason: "The date is wrong.",
			Text: "Engine One wants to change a.go:\n" + strings.Repeat("+ line\n", 30), Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}})
	})
	if at := strings.Index(text, "The date is wrong."); at < 0 || at > strings.Index(text, "+ line") || !strings.Contains(text, "more lines ]") {
		t.Fatal(text)
	}
}

// What Marshal has declined for the second is not shown as an error.
func TestDeclinedStep(t *testing.T) {
	_, needs := joined()
	text := frame(needs, 100, 30, func(w *window) {
		w.show("c2", []Past{{FromUser: true, Text: "dig"}, {Pieces: []PastPiece{{Activity: &PastActivity{Title: "Change a.go", State: ActivityRefused, Took: 2 * time.Second}}, {Text: "I may not."}}}})
	})
	if !strings.Contains(text, "– Change a.go  declined") {
		t.Fatal(text)
	}
}

// A reply of the second that broke off is no advice to act on, and can be sent again.
func TestBrokenAdvice(t *testing.T) {
	_, needs, _, _ := two()
	needs.SendAgain = func(context.Context, string, string) error { return nil }
	needs.Leave = needs.SendAgain
	broken := map[string]Past{"cut off": {CutOff: true}, "ended": {EndedByMarshal: true}, "failed": {Failure: "It broke."}}
	for name, p := range broken {
		p.BySecond, p.By, p.Turn, p.Pieces, p.Facts = true, swift, "t", inOne("Half of it"), Facts{Engine: "two", Model: "swift"}
		past := pastOfTwo()[:1]
		past = append(past, p, Past{By: past[0].Choice, Pieces: inOne("Yes.")})
		text := frame(needs, 100, 40, func(w *window) {
			w.engines, _, _ = needs.Engines(context.Background())
			w.show("c2", past)
		})
		if strings.Contains(text, "Let the lead act") || strings.Contains(text, "[ Send it again ]") != p.CutOff {
			t.Errorf("%s:\n%s", name, text)
		}
		if strings.Contains(text, "Engine Two Swift fell silent. Engine One Large has answered.") != (p.Failure != "") {
			t.Errorf("%s:\n%s", name, text)
		}
	}
}

// The line about the one that fell silent says what the other one does.
func TestTheOtherGoesOn(t *testing.T) {
	w, needs, _, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.add()
	s.say(w, "first")
	w.stream <- Event{Kind: Failed, Second: true, Conversation: "c9", Text: "It broke."}
	s.sees("Engine Two Swift fell silent. Engine One Large goes on.")
	s.ends(w, Event{Kind: TextPiece, Text: "Yes."}, Event{Kind: Finished})
	s.sees("Engine Two Swift fell silent. Engine One Large has answered.")
}

// Before an engine that nothing keeps from changing files is added as the second, the list
// says so under its name.
func TestSecondThatCanWrite(t *testing.T) {
	_, needs, _, _ := two()
	list := needs.Engines
	const warning = "Nothing keeps this engine from changing files."
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		all, c, err := list(ctx)
		for i := range all {
			if all[i].ID == "two" {
				all[i].AsSecond = warning
			}
		}
		return all, c, err
	}
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.menu("Model and effort")
	s.sees("Swift")
	if text := s.glass.text(); strings.Contains(text, warning) {
		t.Fatalf("it is no matter of the lead:\n%s", text)
	}
	s.tap("[ Add a second model ]")
	s.sees(warning)
	if text := s.glass.text(); strings.Contains(text, "changes nothing") {
		t.Fatal(text)
	}
	s.tap("Swift")
	s.sees("The second: Engine Two Swift")
	s.sees(warning)
	s.post(func(w *window) {
		w.engines[0].NotSecond, w.engines[0].AsSecond = true, "Engine One cannot advise only."
	})
	s.tap("[ Swap ]") // the lead would become the second
	s.sees("Engine One cannot advise only.")
	s.sees("The lead: Engine One Large")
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
