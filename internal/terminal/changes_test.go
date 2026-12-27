package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRemarkWhileOpen(t *testing.T) {
	b, _, s := together(t)
	defer close(b.news)
	s.open("Fix the date")
	s.sees("First words.")
	s.press("unfinished")
	s.sees("unfinished")
	past := []Past{{FromUser: true, Text: "Before", Withheld: true, After: []string{"Merged once."}}, {Pieces: inOne("First words.")}, {BySecond: true, Pieces: inOne("Second reply.")}}
	b.set(nil, past...)
	for range 2 {
		b.news <- News{Kind: Remarked, Conversation: "c2"}
	}
	s.sees("Merged once.")
	s.sees("This part is no longer told to engines.")
	s.sees("unfinished")
	s.open("Fix the date")
	s.sees("Merged once.")
	s.sees("This part is no longer told to engines.")
	text := s.glass.text()
	if strings.Count(text, "Merged once.") != 1 || !strings.Contains(text, "Second reply.") || strings.Index(text, "Second reply.") > strings.Index(text, "Merged once.") {
		t.Fatal(text)
	}
}

func TestTreeChangesElsewhere(t *testing.T) {
	_, n := joined()
	changed := make(chan struct{})
	defer close(changed)
	n.Changed = func(context.Context) <-chan struct{} { return changed }
	var saved kept[TreeState]
	plan := &TreePlan{"Make a shop", "Start this tree", "Change the plan", 0}
	saved.set(TreeState{Plan: plan})
	n.Tree.Open = func(context.Context) (TreeState, error) { return saved.get(), nil }
	s := sit(t, n)
	s.tap(plan.Change)
	s.press("my changes")
	s.sees("my changes")
	state := TreeState{Study: &Study{Summary: "A shop", Choice: "Keep it", Leave: "Leave it", Ask: "Why?"}, Choice: "Keep it"}
	saved.set(state)
	changed <- struct{}{}
	s.sees("✓ Keep it")
	s.gone(plan.Change)
	s.sees("my changes")
	state.Choice = "Leave it"
	saved.set(state)
	changed <- struct{}{}
	s.sees("✓ Leave it")
	s.gone("✓ Keep it")
	s.menu("Architecture")
	s.sees("A shop")
}

func TestPlaceForRefusedMerge(t *testing.T) {
	_, n := joined()
	var picked atomic.Bool
	n.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "run", Decision: "shown", State: RunFinished, Branch: "work", Task: Task{Title: "Orders"}}}, nil
	}
	n.Work.Accept = func(context.Context, string, string, string) (Delivery, error) {
		if !picked.Load() {
			return Delivery{}, errors.New(stalePlace)
		}
		return Delivery{Into: "main"}, nil
	}
	n.Tree.Map = func(context.Context, int) (TreeMap, error) {
		return TreeMap{Text: "Current map", Parts: []QuestionChoice{{ID: "hidden", Label: "Shop"}}}, nil
	}
	n.Tree.ChoosePlace = func(_ context.Context, run, decision, part string) error {
		if run != "run" || decision != "shown" || part != "hidden" || picked.Swap(true) {
			t.Error("wrong place or repeated click")
		}
		return nil
	}
	s := sit(t, n)
	s.post(func(w *window) { w.openRun("run", w.closePage) })
	s.tap("[ Merge it into your branch ]", "[ Choose this place ]", "[ Merge it into your branch ]")
	s.sees("The work is now in main.")
}

func TestGitNameChoices(t *testing.T) {
	_, n := joined()
	var done atomic.Bool
	n.Work.Functions = func(context.Context) []Function {
		return []Function{{ID: "build", Name: "Build", Ready: done.Load(), Prepare: &Preparation{"Prepare", "Create the first commit."}, GitNames: []QuestionChoice{{ID: "hidden", Label: "Use my account name"}, {ID: "local", Label: "Use the project name"}}}}
	}
	n.Work.PrepareAs = func(_ context.Context, id string) error {
		if id != "local" || done.Swap(true) {
			t.Error("wrong name or duplicate")
		}
		return nil
	}
	s := sit(t, n)
	s.menu("Functions")
	s.sees("Which name should Git use")
	s.sees("Use my account name")
	s.tap("Use the project name")
	s.gone("Use my account name")
	if !done.Load() {
		t.Error("folder was not prepared")
	}
}

func TestJobStartSettings(t *testing.T) {
	_, n, _ := orders()
	o := &ordered{asks: "start", stream: make(chan Event, 3), did: make(chan string, 1)}
	defer close(o.stream)
	n.Work = o.work()
	n.Work.AnswerJobWith = func(job, q, id string, c Choice) error {
		o.did <- fmt.Sprint(job, q, id, c)
		return nil
	}
	e := o.question("start", "Start the build?")
	e.StartID = "y"
	e.StartWith = Choice{"one", "large", "h", "ask"}
	o.stream <- e
	s := sit(t, n)
	s.tap("[ Engine and permissions ]", "Engine for this", "Swift", "Quick", "Engine for this", "Permissions for this", "On Request", "[ Start ]")
	s.did(o.did, fmt.Sprint("r7starty", Choice{"two", "swift", "l", "ask"}))
	s.gone("Start the build?")
}

func TestWithdrawPendingAnswer(t *testing.T) {
	var calls atomic.Int32
	w := newWindow(Needs{AnswerIn: func(context.Context, string, string, string) error { calls.Add(1); return errors.New(noQuestion) }}, nil)
	w.ctx = context.Background()
	k := w.main
	k.turn = &turn{}
	e := Event{Kind: Question, QuestionID: "one", Text: "Proceed?", Choices: []QuestionChoice{{ID: "yes", Label: "Yes"}}}
	w.take(k, k.turn, e)
	key := k.asking().Key
	w.answerQuestion(key, 0, "")
	w.answerQuestion(key, 0, "")
	w.take(k, k.turn, Event{Kind: Question, QuestionID: "two", Text: "Next?"})
	w.take(k, k.turn, Event{Kind: Question, QuestionID: "one", Withdrawn: true})
	(<-w.posts)()
	w.take(k, k.turn, e)
	w.take(k, k.turn, Event{Kind: Answered, QuestionID: "one"})
	w.notice = ""
	w.clickAnswer(key, 0)
	if calls.Load() != 1 || k.entry(key) != nil || k.asking() == nil || k.asking().Text != "Next?" || w.notice != noQuestion {
		t.Fatalf("%v %s", k.entries, w.notice)
	}
}

func TestStudyQuestionsInOrder(t *testing.T) {
	_, n := joined()
	n.Tree.Open = func(context.Context) (TreeState, error) {
		return TreeState{Offer: StudyOffer{"Project", "Study it", "Later", true}}, nil
	}
	events := make(chan Event, 8)
	defer close(events)
	n.Tree.Study = func(context.Context) <-chan Event { return events }
	s := sit(t, n)
	s.tap("[ Study it ]")
	for _, id := range []string{"First", "Second", "Third"} {
		events <- Event{Kind: Question, QuestionID: id, Text: id + " question", Choices: []QuestionChoice{{Label: "Allow"}}}
	}
	events <- Event{Kind: Question, QuestionID: "Second", Withdrawn: true}
	events <- Event{Kind: Progress, Text: "Reading folders."}
	s.sees("Reading folders.")
	s.sees("First question")
	events <- Event{Kind: Question, QuestionID: "First", Withdrawn: true}
	s.sees("Third question")
	events <- Event{Kind: Answered, QuestionID: "First", Answer: "yes"}
	events <- Event{Kind: Progress, Text: "Reading files."}
	s.sees("Reading files.")
	s.sees("Third question")
	events <- Event{Kind: Question, QuestionID: "Third", Withdrawn: true}
	s.gone("Third question")
}

func TestDamagedCopyStaysUntouched(t *testing.T) {
	_, n := joined()
	path := filepath.Join(t.TempDir(), "copy")
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	n.Copies.Take = func(r io.Reader) error { return errors.New("this copy is damaged") }
	s := sit(t, n)
	s.post(func(w *window) { w.takeCopy(path) })
	s.sees("This copy is damaged.")
	if b, err := os.ReadFile(path); err != nil || string(b) != "broken" {
		t.Fatal(err, string(b))
	}
}

func TestLargeHistoryAndRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("large history")
	}
	_, n := joined()
	all := make([]Run, 5000)
	past := make([]Past, 0, len(all)*2)
	for i := range all {
		id := fmt.Sprint(i)
		all[i] = Run{ID: id, Branch: "worker", Task: Task{ID: id}, State: RunFinished}
		past = append(past, Past{FromUser: true, Text: "Savol " + id}, Past{Pieces: inOne("Жавоб 👩🏽‍💻"), After: []string{"Сохранено " + id}})
	}
	n.Work.Runs = func() ([]Run, error) { return all, nil }
	w := newWindow(n, nil)
	start := time.Now()
	runs, err := w.runs()
	t.Log("5000 runs", time.Since(start))
	if err != nil || len(runs) != len(all) || runs[0].triedAgain {
		t.Fatal("incorrect runs")
	}
	start = time.Now()
	w.put("chat", past)
	t.Log("5000 turns", time.Since(start))
	if len(w.main.entries) != 15000 {
		t.Fatal(len(w.main.entries))
	}
	long := strings.Repeat("Oʻzbekcha Ўзбекча Привет 🙂 ", 10000)
	start = time.Now()
	for _, size := range [][2]int{{1, 1}, {29, 9}, {30, 10}, {400, 80}} {
		text := frame(n, size[0], size[1], func(w *window) {
			w.put("chat", []Past{{FromUser: true, Text: "Hello"}, {Pieces: inOne(long), After: []string{"Ўзбекча Привет 🙂\x1b[31m\x07\u202e"}}})
		})
		if strings.ContainsAny(text, "\x1b\x07\u202e") || size[0] == 400 && !strings.Contains(text, "Ўзбекча Привет 🙂") {
			t.Fatal("unsafe or missing text")
		}
	}
	t.Log(len(long), "bytes at four sizes", time.Since(start))
}

func TestOlderMemoryReadFinishesLast(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	w := newWindow(Needs{Memory: Memory{Waiting: func() ([]Candidate, error) {
		if reads.Add(1) == 1 {
			close(started)
			<-release
			return []Candidate{{ID: "m", Title: "Old"}}, nil
		}
		return []Candidate{{ID: "m", Title: "New"}}, nil
	}}}, nil)
	w.ctx = context.Background()
	w.askMemories()
	<-started
	w.askMemories()
	(<-w.posts)()
	close(release)
	(<-w.posts)()
	if len(w.waiting) != 1 || w.waiting[0].Title != "New" {
		t.Fatal(w.waiting)
	}
}

func TestQuitWithUnknownWork(t *testing.T) {
	_, n := joined()
	n.Work.Runs = func() ([]Run, error) { return nil, errors.New("work could not be read") }
	s := sit(t, n)
	s.tap("[ Quit ]")
	s.sees("whether workers are at work")
	s.tap("[ Stay ]")
	s.post(func(w *window) {
		w.main.conversation = "chat"
		w.others = []other{{id: "chat"}}
		w.quitWith(0, true, false)
	})
	s.sees("1 reply is still coming.")
}

func TestRetryGrowthKeepsFeature(t *testing.T) {
	_, n := joined()
	var called atomic.Int32
	n.Tree.Open = func(context.Context) (TreeState, error) { return TreeState{}, nil }
	n.Tree.Grow = func(context.Context, string, string) error { return nil }
	n.Tree.Suggest = func(_ context.Context, feature, part string) (TreeSuggestion, error) {
		if feature != "Add carts" {
			t.Error("feature lost")
		}
		if called.Add(1) == 1 {
			return TreeSuggestion{}, errors.New("The project could not be read.")
		}
		return TreeSuggestion{Question: "Grow carts?", Yes: "Grow it", No: "Later"}, nil
	}
	s := sit(t, n)
	s.menu("Architecture")
	s.tap("[ Grow a branch ]")
	s.press("Add carts")
	s.sees("Add carts")
	s.tap("[ Send ]")
	s.sees("The project could not be read.")
	s.tap("[ Try again ]")
	s.sees("Grow carts?")
}

func TestReportPreviewKeepsLatestEdit(t *testing.T) {
	_, n := joined()
	ready, release := make(chan struct{}), make(chan struct{})
	n.Install.PrepareReport = func(words, contact string) (Report, error) {
		close(ready)
		<-release
		return Report{ID: "old", Button: "Send it"}, nil
	}
	s := sit(t, n)
	s.post(func(w *window) { w.openReport("first", w.closePage) })
	s.tap("[ Next ]")
	<-ready
	s.press(" more")
	s.taken()
	close(release)
	s.until("finish preview", func() bool { return s.within(func(w *window) bool { return w.page != nil && !w.page.waiting }) })
	s.sees("first more")
}

func TestTreeReadDuringChoice(t *testing.T) {
	_, n := joined()
	state := TreeState{Study: &Study{Choice: "Keep", Leave: "Leave", Summary: "Summary"}}
	var reads atomic.Int32
	n.Tree.Open = func(context.Context) (TreeState, error) {
		if reads.Add(1) == 1 {
			return state, nil
		}
		newer := state
		newer.Choice = "Leave"
		return newer, nil
	}
	n.Tree.Choose = func(context.Context, int, string) error { return nil }
	w := newWindow(n, nil)
	w.ctx = context.Background()
	w.tree = &architectureView{TreeState: state}
	w.refreshTree()
	w.chooseTree(state.Study.Version, "Leave")
	for range 3 {
		select {
		case do := <-w.posts:
			do()
		case <-time.After(time.Second):
			t.Fatal("missing tree refresh")
		}
	}
	if w.tree.Choice != "Leave" || w.tree.busy || w.tree.reading {
		t.Fatal("older read won")
	}
}

func TestStudyQuitAndResize(t *testing.T) {
	_, n := joined()
	n.Tree.Open = func(context.Context) (TreeState, error) {
		return TreeState{Offer: StudyOffer{"Project", "Study now", "Later", true}}, nil
	}
	events := make(chan Event, 1)
	defer close(events)
	n.Tree.Study = func(context.Context) <-chan Event { return events }
	s := sit(t, n)
	s.tap("[ Study now ]")
	events <- Event{Kind: Progress, Text: "Reading the project."}
	s.sees("Reading the project.")
	s.device.Resize(24, 9)
	s.sees("Marshal needs more room")
	s.tap("[ Quit ]")
	s.sees("Quit stops work.")
	s.tap("[ Stay ]")
	s.device.Resize(100, 30)
	s.sees("Reading the project.")
	s.tap("[ Stop ]")
	s.sees("Stopped.")
}

func TestReopenSavedTree(t *testing.T) {
	_, n := joined()
	for _, state := range []TreeState{
		{Offer: StudyOffer{"Project", "Study now", "Later", true}},
		{Plan: &TreePlan{"A shop", "Start this tree", "Change the plan", 0}},
		{Study: &Study{Summary: "Summary", Choice: "Keep", Leave: "Leave"}},
		{Study: &Study{Summary: "Summary", Choice: "Keep", Leave: "Leave"}, Choice: "Keep"},
	} {
		n.Tree.Open = func(context.Context) (TreeState, error) { return state, nil }
		for range 2 {
			w := newWindow(n, nil)
			w.ctx = context.Background()
			w.openTree()
			(<-w.posts)()
			if w.tree.TreeState != state || w.tree.hidden != (state.Choice != "") {
				t.Fatal("wrong reopened state")
			}
		}
	}
}

func TestWorkerWithdrawsStart(t *testing.T) {
	_, n, _ := orders()
	o := &ordered{asks: "q", stream: make(chan Event, 3), did: make(chan string, 1)}
	defer close(o.stream)
	n.Work = o.work()
	n.Work.AnswerJobWith = func(string, string, string, Choice) error { t.Error("withdrawn job started"); return nil }
	e := o.question("q", "Ready to start?")
	e.StartID = "y"
	e.StartWith = Choice{"one", "large", "h", "ask"}
	o.stream <- e
	s := sit(t, n)
	s.tap("[ Engine and permissions ]")
	s.sees("[ Start ]")
	o.stream <- Event{Kind: Question, Job: "r7", QuestionID: "q", Withdrawn: true}
	s.gone("[ Start ]")
	s.gone("Ready to start?")
	s.sees(noQuestion)
}

func TestRefusedExport(t *testing.T) {
	_, n := joined()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	n.Copies.Open = func(string) (string, io.ReadCloser, error) {
		return strings.Repeat("a", 300), io.NopCloser(strings.NewReader("whole")), nil
	}
	s := sit(t, n)
	s.post(func(w *window) { w.saveCopy(SavedCopy{ID: "copy"}) })
	s.tap("Save the copy in this folder")
	s.sees("The file could not be written there.")
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestClosedQuestionKeepsUnsentReason(t *testing.T) {
	peer, n := joined()
	defer close(peer.stream)
	n.AnswerWith = func(context.Context, string, string, string, string) error {
		return errors.New(noQuestion)
	}
	s := sit(t, n)
	s.say(peer, "dig")
	peer.stream <- Event{Kind: Question, Conversation: "c", QuestionID: "q", Text: "Dig now?", Choices: []QuestionChoice{{ID: "n", Label: "Not now", No: true}}}
	s.tap("[ Not now, and say why ]")
	s.press("After the rain.")
	s.sees("After the rain.")
	s.press("\r")
	s.sees(noQuestion)
	s.gone("Dig now?")
	s.sees("[ + ] After the rain.")
}

func TestStartBeforeModesArrive(t *testing.T) {
	_, n, _ := orders()
	o := &ordered{asks: "q", stream: make(chan Event, 1), did: make(chan string, 1)}
	defer close(o.stream)
	n.Engines = func(ctx context.Context) ([]Engine, Choice, error) {
		<-ctx.Done()
		return nil, Choice{}, ctx.Err()
	}
	n.Work = o.work()
	n.Work.AnswerJobWith = func(_, _, _ string, c Choice) error {
		o.did <- c.Permission
		return nil
	}
	e := o.question("q", "Start reading?")
	e.StartID = "y"
	e.StartWith = Choice{"two", "swift", "l", "read"}
	o.stream <- e
	s := sit(t, n)
	s.tap("[ Yes ]")
	s.did(o.did, "read")
}

func TestLateQueueSnapshot(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	_, n := joined()
	n.Queue = connectedQueue()
	n.Queue.List = func(context.Context, string) ([]Queued, error) {
		if reads.Add(1) == 1 {
			close(started)
			<-release
			return []Queued{{ID: "q", Text: "Old words", Held: true}}, nil
		}
		return []Queued{{ID: "q", Text: "Corrected words", Held: true}}, nil
	}
	w := newWindow(n, nil)
	w.ctx = context.Background()
	w.main.conversation = "c"
	change := News{Kind: QueueChanged, Conversation: "c"}
	w.hear(change)
	<-started
	w.hear(change)
	(<-w.posts)()
	close(release)
	(<-w.posts)()
	if rows := w.waitingEntries(); len(rows) != 1 || rows[0].Text != "Corrected words" {
		t.Fatal("older read replaced the corrected message")
	}
}

func TestLargeWaitingList(t *testing.T) {
	if testing.Short() {
		t.Skip("large queue")
	}
	w := newWindow(Needs{}, nil)
	for i := range 1000 {
		id := fmt.Sprint(i)
		w.queued = append(w.queued, Queued{ID: id, Text: "Savol " + id, Held: true})
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	rows := w.waitingEntries()
	t.Log("1000 waiting messages", time.Since(start))
	runtime.ReadMemStats(&after)
	if len(rows) != 1000 || rows[999].Text != "Savol 999" {
		t.Fatal("missing messages")
	}
	// A paint must not allocate a copy of the entire queue for each row.
	size := after.TotalAlloc - before.TotalAlloc
	t.Log(size, "bytes allocated")
	if size > 32<<20 {
		t.Errorf("one waiting list used %d bytes", size)
	}
}

func TestReconnectAfterMissedChanges(t *testing.T) {
	_, n := joined()
	first, second := make(chan News), make(chan News)
	defer close(second)
	var connections atomic.Int32
	n.News = func(context.Context) <-chan News {
		if connections.Add(1) == 1 {
			return first
		}
		return second
	}
	n.OpenConversation = func(context.Context, string) ([]Past, error) {
		p := Past{FromUser: true, Text: "Build a shop"}
		if connections.Load() > 1 {
			p.After = []string{"Merged the cart."}
		}
		return []Past{p}, nil
	}
	n.Queue = connectedQueue()
	n.Queue.List = func(context.Context, string) ([]Queued, error) {
		if connections.Load() > 1 {
			return []Queued{{ID: "q", Text: "Check the shop", Held: true}}, nil
		}
		return nil, nil
	}
	s := sit(t, n)
	s.open("Fix the date")
	s.sees("Build a shop")
	s.press("draft")
	s.sees("draft")
	close(first)
	s.sees("Merged the cart.")
	s.sees("Check the shop")
	s.sees("draft")
}

func TestQuitDuringQueueSave(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	peer, n := joined()
	n.Queue = connectedQueue()
	n.Queue.List = func(context.Context, string) ([]Queued, error) { return nil, nil }
	n.Queue.Add = func(context.Context, Message) error {
		close(started)
		<-release
		return errors.New("no room")
	}
	s := sit(t, n)
	s.say(peer, "first")
	peer.stream <- Event{Kind: TextPiece, Conversation: "c", Text: "Reading."}
	s.sees("Reading.")
	s.press("Save this")
	s.sees("Save this")
	s.press("\r")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("queue save did not begin")
	}
	peer.stream <- Event{Kind: Finished, Conversation: "c"}
	close(peer.stream)
	s.gone("[ Stop ]")
	s.tap("[ Quit ]")
	s.sees("A change to waiting messages may be lost.")
	s.tap("[ Stay ]")
}

func TestPartialQueue(t *testing.T) {
	_, n := joined()
	n.Queue = Queue{List: func(context.Context, string) ([]Queued, error) { return nil, nil }}
	if n.check() == nil {
		t.Fatal("accepted waiting messages with no way to answer their buttons")
	}
}

func connectedQueue() Queue {
	no := func(context.Context, string, string) error { return nil }
	return Queue{
		Add:    func(context.Context, Message) error { return nil },
		Change: func(context.Context, string, string, string, string) error { return nil },
		Move:   func(context.Context, string, string, string) error { return nil },
		Remove: no, SendNow: no,
	}
}

func TestPrepareWithGitIdentity(t *testing.T) {
	_, n := joined()
	var ready atomic.Bool
	n.Work.Functions = func(context.Context) []Function {
		return []Function{{ID: "build", Name: "Build", Ready: ready.Load(), NeedsIdentity: true, Prepare: &Preparation{"Prepare this folder", "Create the first commit."}}}
	}
	n.Work.PrepareWithIdentity = func(_ context.Context, name, email string) error {
		if name != "Garden team" || email != "team@example.org" || ready.Swap(true) {
			t.Error("wrong Git identity or duplicate preparation")
		}
		return nil
	}
	s := sit(t, n)
	s.menu("Functions")
	s.tap("Set name and email")
	s.press("Garden team")
	s.tap("[ Prepare this folder ]")
	s.sees("A name and email are required.")
	s.tap("Email address")
	s.press("team@example.org")
	s.sees("Garden team")
	s.tap("[ Prepare this folder ]")
	s.gone("Prepare this folder")
	s.sees("Build")
	if !ready.Load() {
		t.Error("folder was not prepared")
	}
}
