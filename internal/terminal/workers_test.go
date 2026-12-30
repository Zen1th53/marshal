package terminal

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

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

// A worker hears a no before the window knows that it was heard, above all when words go with
// it. The step that it leaves out because of that is declined and has not failed.
func TestAWorkersStepAfterANoIsDeclined(t *testing.T) {
	for name, words := range map[string]string{"a plain no": "", "a no with words": "It rains."} {
		t.Run(name, func(t *testing.T) {
			_, needs := joined()
			stream, heard, receipt := make(chan Event), make(chan bool, 1), make(chan bool, 1)
			wait := func() { heard <- true; <-receipt }
			needs.Work = Work{
				Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
				Build:     func(context.Context, Task, Choice) <-chan Event { return stream },
				AnswerJob: func(string, string, string) error {
					if words == "" {
						wait()
					}
					return nil
				},
				Tell: func(context.Context, string, string) error { wait(); return nil },
			}
			s := sit(t, needs)
			s.menu("Functions")
			s.tap("  Build")
			s.press("water")
			s.tap("[ Give it to a worker ]")
			step := func(id string, state ActivityState) {
				stream <- Event{Kind: Activity, Job: "r1", StepID: id, Title: "Change " + id + ".txt", State: state}
			}
			step("one", ActivityStarted)
			stream <- Event{Kind: Question, Job: "r1", QuestionID: "q", Text: "Change one.txt?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}
			if words == "" {
				s.tap("[ No ]")
			} else {
				s.tap("[ No, and say why ]")
				s.press(words)
				s.sees(words)
				s.tap("[ Say no ]")
			}
			<-heard
			step("one", ActivityFailed)
			step("two", ActivityStarted)
			step("two", ActivityFailed) // begun after the no, so this is a failure of its own
			s.sees("✗ Change two.txt")
			receipt <- true
			s.sees("→ No")
			s.sees("– Change one.txt  declined")
			s.sees("✗ Change two.txt")
			step("three", ActivityFailed) // it had gone on before the receipt, so this is no part of the no
			s.sees("✗ Change three.txt")
			close(stream)
		})
	}
}

// A step that is told only when it was left out, before the no is known to be heard, is declined.
func TestAStepToldOnlyAsLeftOut(t *testing.T) {
	_, needs := joined()
	stream, heard, receipt := make(chan Event), make(chan bool, 1), make(chan bool, 1)
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
		Build:     func(context.Context, Task, Choice) <-chan Event { return stream },
		AnswerJob: func(string, string, string) error { heard <- true; <-receipt; return nil },
	}
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	s.press("water")
	s.tap("[ Give it to a worker ]")
	stream <- Event{Kind: Question, Job: "r1", QuestionID: "q", Text: "Change one.txt?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}
	s.tap("[ No ]")
	<-heard
	stream <- Event{Kind: Activity, Job: "r1", StepID: "one", Title: "Change one.txt", State: ActivityFailed}
	s.sees("✗ Change one.txt")
	receipt <- true
	s.sees("– Change one.txt  declined")
	close(stream)
}

// The words with a first no can take longer than a second no to the same worker. The late
// receipt takes nothing from the second one.
func TestTwoNosToAWorker(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 2)
	stream, receipt := make(chan Event), make(chan bool, 1)
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
		Build:     func(context.Context, Task, Choice) <-chan Event { return stream },
		AnswerJob: func(string, string, string) error { return nil },
		Tell:      func(context.Context, string, string) error { did <- "told"; <-receipt; return nil },
	}
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	s.press("water")
	s.tap("[ Give it to a worker ]")
	step := func(id string, state ActivityState) {
		stream <- Event{Kind: Activity, Job: "r1", StepID: id, Title: "Change " + id + ".txt", State: state}
	}
	ask := func(id string) {
		stream <- Event{Kind: Question, Job: "r1", QuestionID: id, Text: "Change " + id + ".txt?", Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}
	}
	step("one", ActivityStarted)
	ask("one")
	s.tap("[ No, and say why ]")
	s.press("It rains.")
	s.sees("It rains.")
	s.tap("[ Say no ]")
	s.did(did, "told")
	step("one", ActivityFailed)
	step("two", ActivityStarted)
	ask("two")
	s.tap("[ No ]")
	s.sees("→ No")
	receipt <- true
	s.sees("– Change one.txt  declined")
	step("two", ActivityFailed)
	s.sees("– Change two.txt  declined")
	close(stream)
}

// slowJobs lets the window ask what is at work as slowly as a test wants. hold returns when an
// asking has begun that ends only after let, and let when the window has taken what it brought.
func slowJobs(s func() *seat, work *Work) (hold, let func()) {
	var gate sync.Mutex
	begun, jobs := make(chan bool, 1), work.Jobs
	work.Jobs = func() []WorkJob {
		if !gate.TryLock() {
			begun <- true
			gate.Lock()
		}
		defer gate.Unlock()
		return jobs()
	}
	return func() { gate.Lock(); <-begun }, func() {
		gate.Unlock()
		s().until("take what is at work", func() bool { return s().within(func(w *window) bool { return !w.asking }) })
	}
}

// change is a step of the worker that was ordered in the chat.
func (o *ordered) change(id string, state ActivityState) {
	o.stream <- Event{Kind: Activity, Job: "r7", StepID: id, Title: "Change " + id + ".txt", State: state}
}

// The window asks every two seconds what still waits, and can learn there that a question is
// closed before the event comes that says what was clicked on the page. The click still counts:
// the card shows it, and the step that the worker leaves out is declined, also when that is told
// first. After a yes a step that fails has failed. What is told after the first click changes nothing.
func TestAClickOnThePageAfterTheQuestionIsGone(t *testing.T) {
	for _, c := range []struct{ name, choice, other, card, step string }{
		{"no", "n", "y", "→ No", "– Change one.txt  declined"},
		{"yes", "y", "n", "✓ Yes", "✗ Change one.txt"},
	} {
		for _, late := range []bool{false, true} {
			t.Run(c.name+map[bool]string{true: " after the step"}[late], func(t *testing.T) {
				_, needs := joined()
				o := &ordered{asks: "q", stream: make(chan Event), did: make(chan string, 1)}
				needs.Work = o.work()
				s := sit(t, needs)
				s.sees("[ 1 at work ]")
				o.change("one", ActivityStarted)
				o.stream <- o.question("q", "Change one.txt?")
				s.tap("[ A worker asks ]")
				s.sees("[ No ]")
				o.set("") // answered on the page
				s.sees("✓ Answered")
				if late {
					o.change("one", ActivityFailed)
					o.change("two", ActivityStarted)
					s.sees("✗ Change one.txt")
				}
				o.stream <- Event{Kind: Answered, Job: "r7", QuestionID: "q", Answer: c.choice}
				s.sees(c.card)
				if !late {
					o.change("one", ActivityFailed)
				}
				s.sees(c.step)
				o.stream <- Event{Kind: Answered, Job: "r7", QuestionID: "q", Answer: c.other}
				if !late {
					o.change("two", ActivityStarted)
				}
				o.change("two", ActivityFailed) // begun after the answer, so this is a failure of its own
				s.sees("✗ Change two.txt")
				s.sees(c.card)
				s.sees(c.step)
				close(o.stream)
			})
		}
	}
}

// The window has just asked what still waits when the user clicks here. That the question is
// closed then is because of this click, whose receipt is still to come.
func TestAClickHereWhileTheWindowAsks(t *testing.T) {
	for _, c := range []struct{ button, did, card, step string }{
		{"[ No ]", "n", "→ No", "– Change one.txt  declined"},
		{"[ Yes ]", "y", "✓ Yes", "✗ Change one.txt"},
	} {
		t.Run(c.button, func(t *testing.T) {
			_, needs := joined()
			o := &ordered{asks: "q", stream: make(chan Event), did: make(chan string, 1)}
			needs.Work = o.work()
			var s *seat
			hold, let := slowJobs(func() *seat { return s }, &needs.Work)
			receipt := make(chan bool)
			needs.Work.AnswerJob = func(_, _, choice string) error { o.set(""); o.did <- choice; <-receipt; return nil }
			s = sit(t, needs)
			s.sees("[ 1 at work ]")
			o.change("one", ActivityStarted)
			o.stream <- o.question("q", "Change one.txt?")
			s.tap("[ A worker asks ]")
			s.sees(c.button)
			hold()
			s.tap(c.button)
			s.did(o.did, c.did)
			let()
			receipt <- true
			s.sees(c.card)
			o.change("one", ActivityFailed)
			s.sees(c.step)
			close(o.stream)
		})
	}
}

// The page was first, and the click that is given here too is refused. The card does not open again
// and does not go: it waits for what was clicked on the page, and that is what it shows.
func TestAClickHereAfterThatOnThePage(t *testing.T) {
	const engine, worker, other = noQuestion, "This question is not open any more.", "The engine did not take this."
	for _, c := range []struct {
		name, refusal string
		asking        bool
	}{
		{"the engine refuses", engine, false},
		{"the worker refuses", worker, false},
		{"the engine refuses while the window asks", engine, true},
		{"the worker refuses while the window asks", worker, true},
		{"another refusal while the window asks", other, true},
	} {
		for _, page := range []struct{ here, choice, card, step string }{
			{"[ Yes ]", "n", "→ No", "– Change one.txt  declined"},
			{"[ No ]", "y", "✓ Yes", "✗ Change one.txt"},
		} {
			t.Run(c.name+" "+page.here, func(t *testing.T) {
				_, needs := joined()
				o := &ordered{asks: "q", stream: make(chan Event), did: make(chan string, 1)}
				needs.Work = o.work()
				var s *seat
				hold, let := slowJobs(func() *seat { return s }, &needs.Work)
				receipt := make(chan bool)
				needs.Work.AnswerJob = func(string, string, string) error {
					o.set("")
					o.did <- "refused"
					<-receipt
					return errors.New(c.refusal)
				}
				s = sit(t, needs)
				s.sees("[ 1 at work ]")
				o.change("one", ActivityStarted)
				o.stream <- o.question("q", "Change one.txt?")
				s.tap("[ A worker asks ]")
				s.sees(page.here)
				if c.asking {
					hold()
				}
				s.tap(page.here)
				s.did(o.did, "refused")
				if c.asking {
					let()
				}
				receipt <- true
				s.sees("✓ Answered")
				s.sees(noQuestion)
				o.change("one", ActivityFailed)
				o.change("two", ActivityStarted)
				o.stream <- Event{Kind: Answered, Job: "r7", QuestionID: "q", Answer: page.choice}
				s.sees(page.card)
				s.sees(page.step)
				o.change("two", ActivityFailed) // begun after the answer, so this is a failure of its own
				s.sees("✗ Change two.txt")
				close(o.stream)
			})
		}
	}
}

// A click that does not arrive while its question still waits leaves the card open, also when the
// window asks meanwhile.
func TestAClickThatDoesNotArriveWhileTheWindowAsks(t *testing.T) {
	_, needs := joined()
	o := &ordered{asks: "q", stream: make(chan Event), did: make(chan string, 1)}
	needs.Work = o.work()
	var s *seat
	hold, let := slowJobs(func() *seat { return s }, &needs.Work)
	receipt := make(chan bool)
	needs.Work.AnswerJob = func(string, string, string) error {
		o.did <- "failed"
		<-receipt
		return errors.New("The engine did not take this.")
	}
	s = sit(t, needs)
	s.sees("[ 1 at work ]")
	o.stream <- o.question("q", "Change one.txt?")
	s.tap("[ A worker asks ]")
	s.sees("[ No ]")
	hold()
	s.tap("[ No ]")
	s.did(o.did, "failed")
	let()
	receipt <- true
	s.sees("The question is open again.")
	s.sees("[ No ]")
	close(o.stream)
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

// A task waits for another one after a click, and keeps to the files that are
// written; the other half stays as it was.
func TestArrange(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	now := make(chan Arrangement, 1)
	now <- Arrangement{Task: "t2", Files: []string{"beds/"}, After: []string{"gone"}, Claimed: true}
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
		Tasks:     func() ([]Task, error) { return []Task{{ID: "t1", Title: "Weed"}, {ID: "t2", Title: "Sow"}}, nil },
		Build:     func(context.Context, Task, Choice) <-chan Event { return nil },
		Arranged:  func() ([]Arrangement, error) { a := <-now; now <- a; return []Arrangement{a}, nil },
		Arrange: func(task string, after, files []string) error {
			<-now
			now <- Arrangement{Task: task, After: after, Files: files}
			did <- task + " after " + strings.Join(after, ",") + " files " + strings.Join(files, ",")
			return nil
		},
	}
	s := sit(t, needs)
	s.tap("[ Actions ]", "  Functions", "  Build")
	s.sees("Marshal does it itself · keeps to beds/")
	s.tap("[ Arrange the tasks ]", "  Sow", "  Weed")
	s.did(did, "t2 after gone,t1 files beds/")
	s.sees("● Weed")
	s.sees("after Weed · keeps to beds/")
	s.show("ARRANGE")
	s.press("\rtool.go")
	s.sees("tool.go")
	s.tap("[ Save the files ]")
	s.did(did, "t2 after gone,t1 files beds/,tool.go")
	s.sees("keeps to beds/, tool.go")
	s.tap("● Weed")
	s.did(did, "t2 after gone files beds/,tool.go")
}

// What earlier workers suggest stands under the tasks, and one click follows it.
func TestAdviceForTheNextWorker(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 1)
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
		Build:     func(_ context.Context, _ Task, c Choice) <-chan Event { did <- c.EngineID; return nil },
		Advice: func() (Advice, error) {
			return Advice{Minutes: 40, MinutesWhy: "The longest took 26 minutes.", Engine: "two", EngineWhy: "Its work was merged more often."}, nil
		},
	}
	needs.Settings.List = func(context.Context) ([]SettingGroup, error) { return nil, nil }
	s := sit(t, needs)
	s.tap("[ Actions ]", "  Functions", "  Build")
	s.sees("Its work was merged more often.")
	s.sees("The longest took 26 minutes.")
	s.sees("[ Open the settings ]")
	s.show("ADVICE")
	s.tap("[ Choose Engine Two ]")
	s.loses("[ Choose Engine Two ]")
	s.press("water")
	s.tap("[ Give it to a worker ]")
	s.did(did, "two")
}

// ordered is a worker that was ordered in the chat.
type ordered struct {
	mu     sync.Mutex
	asks   string
	stream chan Event
	did    chan string
}

func (o *ordered) set(asks string) { o.mu.Lock(); defer o.mu.Unlock(); o.asks = asks }

func (o *ordered) work() Work {
	return Work{
		Functions: func(context.Context) []Function { return nil },
		Jobs: func() []WorkJob {
			o.mu.Lock()
			defer o.mu.Unlock()
			return []WorkJob{{ID: "r7", What: "build", Run: "r7", Title: "Dig a pond", Asks: o.asks}}
		},
		Watch:     func(context.Context, string) (<-chan Event, bool) { return o.stream, true },
		AnswerJob: func(job, question, choice string) error { o.set(""); o.did <- job + question + choice; return nil },
		Tell:      func(_ context.Context, run, words string) error { o.did <- run + words; return nil },
		StopJob:   func(string) {},
	}
}

func (o *ordered) question(id, text string) Event {
	return Event{Kind: Question, Job: "r7", QuestionID: id, Text: text,
		Choices: []QuestionChoice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}
}

// A worker that was ordered in the chat is allowed in the chat with one click. A question
// that has its answer already is not asked there again.
func TestWorkerIsAllowedInTheChat(t *testing.T) {
	_, needs := joined()
	o := &ordered{asks: "q2", stream: make(chan Event), did: make(chan string, 4)}
	needs.Work = o.work()
	s := sit(t, needs)
	s.sees("[ 1 at work ]")
	o.stream <- o.question("q1", "Answered before?")
	o.stream <- o.question("q2", "May it start?")
	s.sees("May it start?")
	s.show("A WORKER ASKS IN THE CHAT")
	if text := s.glass.text(); strings.Contains(text, "Answered before?") || !strings.Contains(text, "Build: Dig a pond") || !strings.Contains(text, "A new conversation") {
		t.Fatalf("another card:\n%s", text)
	}
	s.tap("[ Yes ]")
	s.did(o.did, "r7q2y")
	s.loses("May it start?")
	s.sees("A new conversation") // the screen stays

	o.set("q3")
	o.stream <- o.question("q3", "And change the fence?\n"+strings.Repeat("- old\n+ new\n", 30))
	s.sees("And change the fence?")
	s.sees("more lines ]")
	s.post(func(w *window) {
		_, card := w.asker()
		w.actOn(card.All.ID)
	})
	s.loses("more lines ]")
	s.tap("[ No, and say why ]")
	s.sees("What is it to know?")
	s.press("Not the fence")
	s.tap("[ Say no ]")
	s.did(o.did, "r7q3n")
	s.did(o.did, "r7Not the fence")
	s.loses("And change the fence?")

	o.set("q4")
	o.stream <- o.question("q4", "And the gate?")
	s.sees("And the gate?")
	o.set("") // another window was first
	s.loses("And the gate?")
	o.stream <- Event{Kind: Finished, Job: "r7"}
	close(o.stream)
	s.sees("Build: Dig a pond has finished.")
}

// A question that has just come under the pointer is not answered by a click that was
// meant for what stood there.
func TestWorkerCardHoldsClicksBack(t *testing.T) {
	_, needs := joined()
	needs.Work = (&ordered{}).work()
	frame(needs, 100, 30, func(w *window) {
		add := func(id string) *talk {
			k := &talk{job: &job{id: id, what: "build", title: "Build: " + id, told: true}}
			k.turn = &turn{began: true, cancel: func() {}}
			w.jobs = append(w.jobs, k)
			w.question(k, k.turn, (&ordered{}).question("q", "May "+id+" start?"))
			return k
		}
		first, second := add("a"), add("b")
		w.moved = time.Time{}
		w.paint()
		if w.moved.IsZero() || w.card() == nil || w.card().Title != "Build: a" {
			t.Fatalf("the card is %+v", w.card())
		}
		yes := w.card().Choices[0].ID
		w.answered(first, first.turn, first.turn.asked[0], "y", "")
		w.moved = time.Time{}
		w.paint()
		if w.moved.IsZero() || w.card().Title != "Build: b" {
			t.Fatalf("the card is %+v", w.card())
		}
		w.actOn(yes) // painted for the first one
		if second.asking() == nil {
			t.Error("the other worker was allowed")
		}
	})
}

// Work that has no yes to its start yet is not called at work.
func TestNotStartedYet(t *testing.T) {
	r := Run{State: RunRunning, Asks: true}
	if said := r.word(); !strings.HasPrefix(said, "not started") {
		t.Errorf("it says %q", said)
	}
	r.Asks = false
	if said := r.word(); said != "at work" {
		t.Errorf("it says %q", said)
	}
}

// Work that was begun elsewhere tells who does it, and tests have no engine.
func TestWhoDoesWorkOfTheChat(t *testing.T) {
	_, needs := permitted()
	jobs := make(chan []WorkJob, 1)
	plan := WorkJob{ID: "p1", What: "plan", Title: "A pond", With: Choice{EngineID: "two", ModelID: "swift"}, Mode: Permission{ID: "read"}}
	jobs <- []WorkJob{plan}
	needs.Work = Work{
		Functions: func(context.Context) []Function { return nil },
		Jobs:      func() []WorkJob { all := <-jobs; jobs <- all; return all },
		Watch: func(ctx context.Context, _ string) (<-chan Event, bool) {
			events := make(chan Event)
			context.AfterFunc(ctx, func() { close(events) })
			return events, true
		},
	}
	s := sit(t, needs)
	s.tap("[ 1 at work ]")
	s.lastHas("Engine Two Swift · Read Only")
	<-jobs
	jobs <- []WorkJob{plan, {ID: "t1", What: "check"}}
	s.menu("Functions")
	s.tap("  Tests")
	s.until("name no engine", func() bool { return !strings.Contains(s.last(), "Engine") })
}

// A worker that is found before the engines are listed has its names, and the mode it
// works in, as soon as they are; also one that waited for a limit.
func TestWorkerBeforeTheEngines(t *testing.T) {
	_, needs := permitted()
	engines, listed := needs.Engines, make(chan struct{})
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) { <-listed; return engines(ctx) }
	needs.Work = Work{
		Functions: func(context.Context) []Function { return nil },
		Jobs:      func() []WorkJob { return []WorkJob{{ID: "r7", What: "build", Run: "r7", Title: "Dig a pond"}} },
		Runs: func() ([]Run, error) {
			return []Run{{ID: "r7", Engine: "two", Model: "swift", State: RunRunning, Mode: Permission{ID: "read"}}}, nil
		},
		Watch: func(ctx context.Context, _ string) (<-chan Event, bool) {
			events := make(chan Event)
			context.AfterFunc(ctx, func() { close(events) })
			return events, true
		},
	}
	s := sit(t, needs)
	s.tap("[ 1 at work ]")
	s.lastHas("two Swift")
	close(listed)
	s.lastHas("Engine Two Swift · Read Only")

	frame(needs, 100, 30, func(w *window) {
		j := &job{ran: Run{ID: "r1", Engine: "two", Model: "swift"}}
		w.at = &talk{job: j}
		before, _, _ := w.atWork()
		w.engines, _, _ = engines(context.Background())
		if after, _, _ := w.atWork(); before != "two Swift" || after != "Engine Two Swift" {
			t.Errorf("%q, then %q", before, after)
		}
	})
}

// What Marshal ended itself was not stopped by the user.
func TestEndedByMarshal(t *testing.T) {
	_, needs := joined()
	text := frame(needs, 100, 30, func(w *window) {
		w.put("c", []Past{{FromUser: true, Text: "dig"}, {Stopped: true, EndedByMarshal: true, Facts: Facts{Engine: "claude", Model: "haiku"}}})
	})
	if strings.Contains(text, "Stopped") || !strings.Contains(text, "Marshal ended before this reply was complete.") || !strings.Contains(text, "Claude Code · Haiku") {
		t.Fatal(text)
	}
}

// The end of a worker that is not on the screen does not take away a click on an open page.
func TestEndOfOtherWorkTakesNoClick(t *testing.T) {
	_, needs := permitted()
	stream := make(chan Event)
	needs.Work.Functions = func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} }
	needs.Work.Usual = func(string) Choice { return Choice{EngineID: "two", ModelID: "swift"} }
	needs.Work.Build = func(context.Context, Task, Choice) <-chan Event { return stream }
	needs.Work.Runs = func() ([]Run, error) { return nil, nil }
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	s.press("a pond")
	s.tap("[ Give it to a worker ]", "[ Back to the conversation ]", "[ Actions ]")
	s.sees("  Help and updates")
	s.pass(time.Second)
	close(stream)
	s.sees("has failed")
	s.click("  Functions")
	s.sees("  All workers")
}

// Work that was ordered elsewhere is found without taking the screen, and its question is
// answered here. One that has its answer already, or gets it elsewhere, calls nobody.
func TestWorkOrderedInTheChat(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	var mu sync.Mutex
	asks, watched := "q2", 0
	set := func(id string) { mu.Lock(); defer mu.Unlock(); asks = id }
	stream := make(chan Event)
	yes := []QuestionChoice{{ID: "y", Label: "Yes"}}
	needs.Work = Work{
		Functions: func(context.Context) []Function { return nil },
		Jobs: func() []WorkJob {
			mu.Lock()
			defer mu.Unlock()
			return []WorkJob{{ID: "r7", What: "build", Run: "r7", Title: "Dig a pond", Asks: asks}}
		},
		Runs: func() ([]Run, error) {
			return []Run{{ID: "r7", Engine: "two", Model: "swift", State: RunRunning}}, nil
		},
		Watch: func(_ context.Context, id string) (<-chan Event, bool) {
			mu.Lock()
			defer mu.Unlock()
			watched++
			return stream, id == "r7"
		},
		AnswerJob: func(job, question, choice string) error { did <- job + question + choice; set(""); return nil },
		StopJob:   func(string) {},
	}
	s := sit(t, needs)
	s.sees("[ 1 at work ]")
	s.sees("A new conversation") // the screen stays
	stream <- Event{Kind: Question, Job: "r7", QuestionID: "q1", Text: "Here?", Choices: yes}
	stream <- Event{Kind: Question, Job: "r7", QuestionID: "q2", Text: "How deep?", Choices: yes}
	s.tap("[ A worker asks ]")
	s.sees("How deep?")
	s.lastHas("Engine Two Swift")
	s.sees("Answered") // the first one
	s.show("A JOB OF THE CHAT")
	s.tap("[ Yes ]")
	s.did(did, "r7q2y")
	s.sees("✓ Yes")
	s.tap("[ Back to the conversation ]")
	set("q3")
	stream <- Event{Kind: Question, Job: "r7", QuestionID: "q3", Text: "How wide?", Choices: yes}
	s.sees("[ A worker asks ]")
	set("") // the other window was first
	s.sees("[ 1 at work ]")
	stream <- Event{Kind: Finished, Job: "r7"}
	close(stream)
	s.sees("Build: Dig a pond has finished.")
	mu.Lock()
	defer mu.Unlock()
	if watched != 1 {
		t.Fatalf("followed %d times", watched)
	}
}

// While a worker is shown, the last line is about the worker.
func TestLastLineOfAWorker(t *testing.T) {
	w, needs := permitted()
	engines := needs.Engines
	needs.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		all, choice, err := engines(ctx)
		all[1].WorkPermission = "ask" // a conversation begins in "read"
		return all, choice, err
	}
	stream := make(chan Event)
	needs.Work.Functions = func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} }
	needs.Work.Usual = func(string) Choice { return Choice{EngineID: "two", ModelID: "swift"} }
	needs.Work.Build = func(context.Context, Task, Choice) <-chan Event { return stream }
	needs.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "far", Task: Task{Title: "Far"}, Engine: "Engine One", Model: "Small", State: RunRunning}}, nil
	}
	far := make(chan Event)
	needs.Work.Watch = func(context.Context, string) (<-chan Event, bool) { return far, true }
	s := sit(t, needs)
	s.lastHas("Engine One Large Thorough · Manual")
	s.say(w, "hello")
	s.ends(w, Event{Kind: Context, Conversation: "c9", Used: 7, Size: 100}, Event{Kind: Finished})
	s.lastHas("context 7%")

	s.menu("Functions")
	s.tap("  Build")
	s.sees("Engine Two Swift")
	s.press("a pond")
	s.tap("[ Give it to a worker ]")
	s.lastHas("Engine Two Swift · On Request")
	s.show("A WORKER")
	if line := s.last(); strings.Contains(line, "Manual") || strings.Contains(line, "context") {
		t.Fatalf("the last line is about the conversation: %q", line)
	}
	stream <- Event{Kind: PermissionChanged, Job: "j1", Permission: "read"}
	s.lastHas("Engine Two Swift · Read Only")
	s.tap("[ Back to the conversation ]")
	s.lastHas("Engine One Large Thorough · Manual")
	close(stream)

	// One that was begun elsewhere, with an engine that does not say what its workers begin in.
	s.menu("Functions")
	s.tap("  All workers", "  Far", "[ Watch it work ]")
	s.lastHas("Engine One Small · Working")
	close(far)
}

// Work goes on from a stopped run, with another worker after a refused merge, and
// the tasks are split anew. What is too much on this computer is said before.
func TestWorkGoesOn(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 8)
	stream := func(what string) <-chan Event {
		did <- what
		one := make(chan Event)
		close(one)
		return one
	}
	needs.Computer = func(context.Context) ([]Reading, error) {
		return []Reading{{Name: "Disk", Value: "full", Warning: "The disk is almost full."}}, nil
	}
	needs.Work = Work{
		Functions: func(context.Context) []Function { return []Function{{ID: "build", Name: "Build", Ready: true}} },
		Tasks:     func() ([]Task, error) { return []Task{{ID: "t1", Title: "Weed"}}, nil },
		Build:     func(context.Context, Task, Choice) <-chan Event { return stream("build") },
		Runs: func() ([]Run, error) {
			return []Run{{ID: "r1", Task: Task{Title: "Water"}, State: RunStopped, Branch: "b1"},
				{ID: "r2", Task: Task{Title: "Rake"}, State: RunFinished, Branch: "b2", Conflict: true},
				{ID: "r3", Task: Task{Title: "Sow"}, State: RunFinished, Branch: "b3", GoneOn: true},
				{ID: "r4", Task: Task{Title: "Look"}, State: RunFinished, Branch: "b4", Empty: true}}, nil
		},
		GoOn:   func(_ context.Context, run string, _ Choice) <-chan Event { return stream("go on " + run) },
		Mend:   func(_ context.Context, run string, _ Choice) <-chan Event { return stream("mend " + run) },
		Replan: func(_ context.Context, words string, _ Choice) <-chan Event { return stream("replan " + words) },
		Sources: func(context.Context) ([]Source, error) {
			return []Source{{ID: "folder", Name: "Not committed yet"}}, nil
		},
		Changes:       func(context.Context, string) (Diff, error) { return Diff{Files: []Changed{{Path: "a.txt"}}}, nil },
		ReviewChanges: func(_ context.Context, source string, _ Choice) <-chan Event { return stream("review " + source) },
	}
	s := sit(t, needs)
	s.tap("[ A result waits for you ]") // one: not what has gone on or is empty
	s.sees("Rake")
	s.tap("[ Let a worker mend the merge ]")
	s.did(did, "mend r2")
	s.sees("Bring both changes together: Rake")
	s.tap("[ Actions ]", "  Functions", "  All workers", "  Water", "[ Let it go on from there ]")
	s.did(did, "go on r1")
	s.tap("[ Actions ]", "  Functions", "  Build")
	s.sees("The disk is almost full.")
	s.tap("[ Split it differently ]")
	s.press("By beds.")
	s.tap("[ Split it anew ]")
	s.did(did, "replan By beds.")
	s.tap("[ Actions ]", "  Functions", "  What has changed", "  Not committed yet")
	s.sees("a.txt")
	s.tap("[ Let fresh eyes look at it ]")
	s.did(did, "review folder")
}
