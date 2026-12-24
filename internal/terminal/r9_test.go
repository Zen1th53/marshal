package terminal

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

func (s *seat) post(do func(*window)) {
	w := s.head.window.Load()
	w.post(func() { do(w) })
}

// A limit that is free again goes from the last line without a reply here.
func TestOldLimitGoes(t *testing.T) {
	_, needs := joined()
	var mu sync.Mutex
	left := "Engine One 5h 0% left"
	needs.Limits = func(context.Context) string { mu.Lock(); defer mu.Unlock(); return left }
	needs.Settings.Look = func(context.Context) <-chan Look {
		looks := make(chan Look, 1)
		looks <- Look{StatusLine: []string{"engine", "turn", "limits"}}
		return looks
	}
	s := sit(t, needs)
	s.lastHas("5h 0% left")
	mu.Lock()
	left = ""
	mu.Unlock()
	s.post(func(w *window) { w.watchLimits(5 * time.Millisecond) })
	s.until("lose the old limit", func() bool { return !strings.Contains(s.last(), "0% left") })
}

// A memory that was kept in another window does not ask here any more, with the signal
// and without it.
func TestMemoryKeptElsewhere(t *testing.T) {
	for _, signals := range []bool{true, false} {
		_, needs := joined()
		var mu sync.Mutex
		waiting := []Candidate{{ID: "1", Title: "We ship on Mondays", Choices: []QuestionChoice{{ID: "keep", Label: "Keep"}}}}
		needs.Memory.Waiting = func() ([]Candidate, error) { mu.Lock(); defer mu.Unlock(); return waiting, nil }
		needs.Memory.Choose = func(string, string) error { return nil }
		changed := make(chan struct{})
		if signals {
			needs.Memory.WaitingChanged = func(context.Context) <-chan struct{} { return changed }
		}
		s := sit(t, needs)
		s.sees("[ Keep ]")
		mu.Lock()
		waiting = nil
		mu.Unlock()
		if signals {
			changed <- struct{}{}
		} else {
			s.post(func(w *window) { w.followMemories(5 * time.Millisecond) })
		}
		s.loses("We ship on Mondays")
		close(changed)
	}
}

// What goes is red and what comes is green, on the card of a change and on no other one.
func TestChangeHasItsColours(t *testing.T) {
	_, needs := joined()
	const red, green = "\x1b[31m", "\x1b[32m"
	ask := func(text string) func(*window) {
		return func(w *window) {
			w.main.turn = &turn{began: true, cancel: func() {}}
			w.question(w.main, w.main.turn, Event{QuestionID: "q", Text: text, Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}})
		}
	}
	long := strings.Repeat("a long line ", 12) + "its end"
	frame(needs, 100, 40, func(w *window) {
		ask("Codex wants to change a.md, b.md:\na.md\n  same\n- - old rule\n+ " + long + "\nb.md\n+")(w)
		for text, want := range map[string]string{"- - old rule": red, "+ a long line": green, "its end": green} {
			if row := painted(w, 0, text); !strings.Contains(row, want) {
				t.Errorf("%q: %q", text, row)
			}
		}
		if row := painted(w, 0, "  same"); strings.Contains(row, red) || strings.Contains(row, green) {
			t.Errorf("%q", row)
		}
	})
	frame(needs, 100, 40, func(w *window) {
		ask("Codex wants to run this command:\nprintf '\n- a\n+ b'")(w)
		if row := painted(w, 0, "- a"); strings.Contains(row, red) {
			t.Errorf("a command: %q", row)
		}
	})
}

// A step shows what it changed after a click, also in an earlier reply.
func TestStepShowsItsChange(t *testing.T) {
	_, needs := joined()
	frame(needs, 100, 40, func(w *window) {
		w.show("c2", []Past{{FromUser: true, Text: "Before"}, {Pieces: []PastPiece{{Activity: &PastActivity{Title: "Change a.md", State: ActivityDone, Change: "- old\n+ new\n+ more"}}}}})
		w.paint()
		if text := words8(w); !strings.Contains(text, "[ Show the change, +2 −1 ]") || strings.Contains(text, "+ new") {
			t.Fatal(text)
		}
		e := &w.main.entries[1]
		e.Whole, e.Rev = true, e.Rev+1
		if row := painted(w, 0, " new"); !strings.Contains(row, "\x1b[32m") {
			t.Errorf("%q", row)
		}
		if !strings.Contains(words8(w), "[ Hide the change ]") {
			t.Error(words8(w))
		}
	})
}

// The engine's list is there after a restart too. A long one opens by a click.
func TestListStays(t *testing.T) {
	_, needs := joined()
	steps := []ToDoStep{{"Read", ActivityDone}, {"Write", ActivityDone}, {"Check", ActivityStarted}}
	past := func(steps []ToDoStep) []Past {
		return []Past{{FromUser: true, Text: "todo"}, {Text: "All done.", Steps: steps, Facts: Facts{Engine: "one", Model: "large"}}}
	}
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return past(append(slices.Clone(steps), ToDoStep{"Four", 0}, ToDoStep{"Five", 0}, ToDoStep{"Six", 0}, ToDoStep{"Seven", 0})), nil
	}
	text := frame(needs, 100, 30, func(w *window) { w.show("c2", past(steps)) })
	if !strings.Contains(text, "To do: 2 of 3 done") || !strings.Contains(text, "✓ Write") || !strings.Contains(text, "◦ Check") {
		t.Fatal(text)
	}
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("To do: 2 of 7 done")
	s.loses("◦ Seven")
	s.tap("[ Show the list ]")
	s.sees("◦ Seven")
	s.tap("[ Hide the list ]")
	s.loses("◦ Seven")
}

// A worker takes words with a no. They are a message to it, right after the no.
func TestWorkerIsToldWhy(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 8)
	stream, fails := make(chan Event), make(chan error, 1)
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
		Build:     func(context.Context, Task, Choice) <-chan Event { return stream },
		AnswerJob: func(job, question, choice string) error { did <- job + question + choice; return nil },
		Tell: func(_ context.Context, run, words string) error {
			did <- run + ": " + words
			select {
			case err := <-fails:
				return err
			default:
				return nil
			}
		},
	}
	ask := func(id string) Event {
		return Event{Kind: Question, Job: "r1", QuestionID: id, Text: "May I " + id + "?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}
	}
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	s.press("water")
	s.tap("[ Give it to a worker ]")
	stream <- ask("q")
	s.tap("[ No, and say why ]")
	s.press("It rains.")
	s.sees("It rains.")
	s.tap("[ Say no ]")
	s.did(did, "r1qn")
	s.did(did, "r1: It rains.")
	s.sees("▌ It rains.")
	s.sees("[ Write to the worker ]")
	s.post(func(w *window) { // the next question was faster than the words
		k := w.at
		w.question(k, k.turn, ask("early"))
		w.add(k, screen.Entry{Kind: screen.You, Text: "And then"})
	})
	s.lastHas("Waiting for your answer")
	s.tap("[ Yes ]")
	s.did(did, "r1earlyy")
	s.sees("→ No")
	fails <- errors.New("this worker has ended")
	stream <- ask("p")
	s.sees("May I p?")
	s.tap("[ No, and say why ]")
	s.press("Too deep.")
	s.sees("Too deep.")
	s.tap("[ Say no ]")
	s.did(did, "r1pn")
	s.did(did, "r1: Too deep.")
	s.sees("The worker has your answer, but not your words.")
	s.sees("[ + ] Too deep.")
	close(stream)

	// Where nobody takes them there is no such button.
	needs.Work.Tell = nil
	text := frame(needs, 100, 30, func(w *window) {
		k := &talk{job: &job{what: "build"}, turn: &turn{began: true, cancel: func() {}}}
		w.at = k
		w.question(k, k.turn, ask("q"))
	})
	if strings.Contains(text, "say why") {
		t.Fatal(text)
	}
}

const usedUp = "The usage limit of your account is reached. It is free again at 18:34."

// The button at a used-up limit says Stop, and its sentence stands there once, also when
// the conversation is opened again.
func TestLimitIsSaidOnce(t *testing.T) {
	w, needs := joined()
	needs.AnswerWith = func(context.Context, string, string, string, string) error { return nil }
	card := usedUp + "\nWhat should happen with your message?"
	s := sit(t, needs)
	s.say(w, "dig")
	w.stream <- Event{Kind: Question, Conversation: "c", QuestionID: "q", Text: card, Choices: []QuestionChoice{{ID: "now", Label: "Try again now"}, {ID: "stop", Label: "Stop", No: true}}}
	s.sees("[ Stop, and say why ]")
	w.stream <- Event{Kind: Answered, QuestionID: "q", Answer: "stop"}
	s.sees("→ Stop")
	w.stream <- Event{Kind: Failed, Text: usedUp}
	close(w.stream)
	s.lastHas("Ready")
	if text := s.glass.text(); strings.Count(text, "is reached") != 1 {
		t.Fatal(text)
	}
	text := frame(needs, 100, 30, func(w *window) {
		w.show("c2", []Past{{FromUser: true, Text: "dig"}, {Pieces: []PastPiece{{Question: &PastQuestion{Text: card, Answer: "Stop", No: true}}}, Failure: usedUp}})
	})
	if strings.Count(text, "is reached") != 1 {
		t.Fatal(text)
	}
	text = frame(needs, 100, 30, func(w *window) {
		w.show("c2", []Past{{FromUser: true, Text: "dig"}, {Pieces: []PastPiece{{Question: &PastQuestion{Text: "May I?", Answer: "No", No: true}}}, Failure: usedUp}})
	})
	if strings.Count(text, "is reached") != 1 {
		t.Fatalf("another sentence is lost:\n%s", text)
	}
}

// The model of one conversation is the same in all windows: what is chosen here is told,
// without a mode that nobody chose, and what is chosen elsewhere is taken over.
func TestOneModelInAllWindows(t *testing.T) {
	w, needs, chosen, _ := two()
	news := make(chan News)
	defer close(news)
	needs.News = func(context.Context) <-chan News { return news }
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return []Past{{FromUser: true, Text: "first"}, {Text: "Yes."}}, nil
	}
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.say(w, "first")
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
	s.menu("Model and effort")
	s.tap("  Small", "[ Close ]")
	if c := <-chosen; c.conversation != "c1" || c.lead != (Choice{EngineID: "one", ModelID: "small"}) || c.second != (Choice{}) {
		t.Fatalf("told %+v", c)
	}
	news <- News{Conversation: "c1", Kind: PairChanged, Lead: Choice{EngineID: "two", ModelID: "swift", Effort: "low", Permission: "ask"}}
	s.lastHas("Engine Two Swift")
	w.stream = make(chan Event)
	if m := s.say(w, "next"); m.Engine != "two" || m.Model != "swift" || m.Permission != "ask" {
		t.Fatalf("sent %+v", m)
	}
	s.ends(w, Event{Kind: Finished})
}

// A message that another window has sent moves the choice here too, once the one that was
// made here has been used.
func TestModelOfTheLastMessage(t *testing.T) {
	_, needs := joined()
	for _, unsent := range []bool{false, true} {
		var s *seat
		past := []Past{{FromUser: true, Text: "Before", Choice: Choice{EngineID: "one", ModelID: "large"}}, {Text: "Yes."}}
		var mu sync.Mutex
		news := make(chan News)
		needs.News = func(context.Context) <-chan News { return news }
		needs.Follow = func(context.Context, string) (<-chan Event, bool) { return nil, false }
		needs.OpenConversation = func(context.Context, string) ([]Past, error) { mu.Lock(); defer mu.Unlock(); return past, nil }
		s = sit(t, needs)
		s.tap("[ Go on with: Name the project's parts ]")
		s.sees("Yes.")
		s.post(func(w *window) { w.choose(Choice{EngineID: "one", ModelID: "small"}) })
		s.lastHas("Engine One Small")
		s.post(func(w *window) { w.unsent = unsent })
		mu.Lock()
		past = append(slices.Clone(past), Past{FromUser: true, Text: "From there", Choice: Choice{EngineID: "two", ModelID: "swift"}}, Past{Text: "Done."})
		mu.Unlock()
		news <- News{Conversation: "c1", Kind: ReplyEnded}
		s.sees("Done.")
		if unsent {
			s.lastHas("Engine One Small")
		} else {
			s.lastHas("Engine Two Swift")
		}
		close(news)
	}
}

// A message that was refused because another window was first keeps the model that was
// chosen for it.
func TestRefusedMessageKeepsItsModel(t *testing.T) {
	b, w, s := together(t)
	s.open("Fix the date")
	s.sees("First words.")
	s.post(func(w *window) { w.choose(Choice{EngineID: "one", ModelID: "small"}) })
	s.lastHas("Engine One Small")
	s.say(w, "mine")
	b.set(nil, Past{FromUser: true, Text: "Before"}, Past{Text: "First words."},
		Past{FromUser: true, Text: "theirs", Choice: Choice{EngineID: "two", ModelID: "swift"}}, Past{Text: "Theirs is done."})
	b.news <- News{Conversation: "c2", Kind: ReplyBegan}
	b.news <- News{Conversation: "c2", Kind: ReplyEnded}
	w.stream <- Event{Kind: Failed, Text: "A reply is coming already."}
	close(w.stream)
	s.sees("Your message is in the box again.")
	s.sees("Theirs is done.")
	s.lastHas("Engine One Small")
	w.stream = make(chan Event)
	s.pass(time.Second)
	s.click("[ Send ]")
	if m := <-w.sent; m.Text != "mine" || m.Engine != "one" || m.Model != "small" {
		t.Fatalf("sent %+v", m)
	}
	<-w.turn
	close(w.stream)
}

// What another window has decided about a cut-off reply takes the buttons away here.
func TestCutOffSettledElsewhere(t *testing.T) {
	_, needs := joined()
	var mu sync.Mutex
	past := []Past{{FromUser: true, Text: "Dig", Turn: "t1"}, {Turn: "t1", CutOff: true, Text: "I began"}}
	news := make(chan News)
	defer close(news)
	needs.News = func(context.Context) <-chan News { return news }
	needs.Follow = func(context.Context, string) (<-chan Event, bool) { return nil, false }
	needs.OpenConversation = func(context.Context, string) ([]Past, error) { mu.Lock(); defer mu.Unlock(); return past, nil }
	needs.SendAgain = func(context.Context, string, string) error { return nil }
	needs.Leave = needs.SendAgain
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("[ Send it again ]")
	mu.Lock()
	past = []Past{past[0], {Turn: "t1", EndedByMarshal: true, Text: "I began"}}
	mu.Unlock()
	news <- News{Conversation: "c1", Kind: Settled}
	s.loses("[ Send it again ]")
	s.sees("I began")
}

// A question of a worker that is being stopped here was not answered.
func TestStoppedWorkerWasNotAnswered(t *testing.T) {
	_, needs := joined()
	stream, asked := make(chan Event), make(chan struct{})
	var once sync.Once
	var mu sync.Mutex
	asks := "q"
	needs.Work = Work{
		Functions: func(context.Context) []Function { return nil },
		Jobs: func() []WorkJob {
			mu.Lock()
			defer mu.Unlock()
			if asks == "" {
				defer once.Do(func() { close(asked) })
			}
			return []WorkJob{{ID: "r7", What: "build", Run: "r7", Title: "Dig a pond", Asks: asks}}
		},
		Watch:     func(context.Context, string) (<-chan Event, bool) { return stream, true },
		AnswerJob: func(string, string, string) error { return nil },
		StopJob:   func(string) { mu.Lock(); defer mu.Unlock(); asks = "" },
	}
	s := sit(t, needs)
	s.sees("[ 1 at work ]")
	stream <- Event{Kind: Question, Job: "r7", QuestionID: "q", Text: "Here?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}}
	s.tap("[ A worker asks ]", "[ Stop this work ]")
	<-asked // the question is gone before the work has ended
	stream <- Event{Kind: Finished, Job: "r7", Stopped: true}
	close(stream)
	s.sees("→ Not answered")
}

// No size breaks the new rows.
func TestSizesOfRound9(t *testing.T) {
	_, needs := joined()
	long := strings.Repeat("宽 words é ", 30)
	change := "- " + long + "\n+ " + long + "\n  " + long + "\n-\n+\n" + long
	var steps []ToDoStep
	for range 9 {
		steps = append(steps, ToDoStep{long, ActivityDone})
	}
	for _, cols := range []int{1, 9, 23, 30, 37, 51, 77, 100, 121} {
		t.Run(numbered("", cols), func(t *testing.T) {
			t.Parallel()
			for _, rows := range []int{1, 9, 30, 70} {
				for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}, {None: true}} {
					frame(needs, cols, rows, func(w *window) {
						w.able = able
						k := w.main
						k.turn = &turn{began: true, cancel: func() {}}
						w.step(k, k.turn, "a", PastActivity{Title: long, State: ActivityDone, Output: long, Change: change})
						k.turn.todo = steps
						w.keepToDo(k, k.turn)
						w.question(k, k.turn, Event{QuestionID: "q", Text: "X wants to change " + long + ":\n" + change, Choices: []QuestionChoice{{ID: "n", Label: "Stop", No: true}}})
						for i := range k.entries {
							w.paint()
							if e := &k.entries[i]; e.Kind != screen.Reply {
								e.Whole, e.Rev = true, e.Rev+1
							}
						}
						w.openDetails(k, k.entries[2].Key)
						w.paint()
					})
				}
			}
		})
	}
}
