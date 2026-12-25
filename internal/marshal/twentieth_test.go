package marshal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the short walk through the nineteenth join found, seen from the windows. Only the
// engines are played.

// orders opens Marshal in a repository with the played engine, which can order a worker.
func orders(t *testing.T) (*root, *openings) {
	t.Helper()
	git, folder := gitHere(t), t.TempDir()
	alone(t)
	t.Setenv("MARSHAL_PLAYED_ENGINE", walk(t, "# What the user can say.\n", `# What the user can say.

when: builder
  call: marshal-work work_build
    order: Write one page
  say: The tools answered: {result}
`))
	e := &openings{Head: engines.New()}
	e.StartWith(serveHere)
	r := beginWith(t, e, folder, t.TempDir())
	repository(t, git, folder)
	r.beside.Go(r.openEarly) // as in root.show
	return r, e
}

func soonTrue(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never came: %s", what)
		}
	}
}

// A worker that is ordered from the terminal has the effort that its screen shows for the
// chosen model, though the engine was opened with another model and its effort: when the
// window names it, and when a message comes without one.
func TestWorkerHasTheEffortOfTheScreen(t *testing.T) {
	for _, named := range []string{"medium", ""} {
		t.Run("named "+named, func(t *testing.T) {
			r, e := orders(t)
			defer r.close()
			window := r.needsOfTerminal(nil)
			shown := ""
			soonTrue(t, "the efforts in the terminal", func() bool {
				all, _, err := window.Engines(t.Context())
				if err != nil || len(all) != 1 || all[0].Coming {
					return false
				}
				for _, m := range all[0].Models {
					if m.ID == "middle" {
						shown = m.UsualEffort
					}
				}
				return shown != ""
			})
			if shown != "medium" {
				t.Fatalf("the screen shows %q", shown)
			}
			soonTrue(t, "the engine that waits", func() bool { return len(e.chats(r.opened.Folder)) > 0 })
			had := len(e.workers(r.opened.Folder))
			conversation, steps := "", ""
			for ev := range window.Send(t.Context(), terminal.Message{Text: "builder", Engine: "played", Model: "middle", Effort: named, Permission: "free"}) {
				conversation, steps = ev.Conversation, steps+ev.Title+"\n"
				if ev.Kind == terminal.Failed {
					t.Fatal(ev.Text)
				}
			}
			soonTrue(t, "the worker", func() bool { return len(e.workers(r.opened.Folder)) > had })
			if o := e.workers(r.opened.Folder)[had]; o.Model != "middle" || o.Effort != "medium" || o.Mode != "free" {
				t.Errorf("the worker runs with %+v", o)
			}
			if want := "Start a worker (Played · Played Middle · medium effort · Full access)"; !strings.Contains(steps, want) {
				t.Errorf("the conversation does not say %q: %s", want, steps)
			}
			if now, known := r.conversationForWork(conversation); !known || now.Engine.Effort != "medium" {
				t.Errorf("the conversation itself runs with %+v", now)
			}
			if past, err := window.OpenConversation(t.Context(), conversation); err != nil || past[0].Choice.Effort != "medium" {
				t.Errorf("kept as %+v %v", past, err)
			}
		})
	}
}

// The terminal names what it shows in the first message too, but no permission mode that
// nobody chose. That is no other choice than the
// engine that was opened before anybody chose: the first word comes without a new start.
func TestFirstWordWhenTheTerminalNamesTheUsual(t *testing.T) {
	r, e := slowly(t, t.TempDir(), t.TempDir())
	defer r.close()
	window := r.needsOfTerminal(nil)
	soonTrue(t, "the models", r.modelsRead)
	e.opens(t, r.opened.Folder, 1)
	began, first := time.Now(), time.Duration(0)
	for ev := range window.Send(t.Context(), terminal.Message{Text: "one", Engine: "played", Model: "large", Effort: "high"}) {
		if ev.Kind == terminal.TextPiece && ev.Text != "" && first == 0 {
			first = time.Since(began)
			if all := e.chats(r.opened.Folder); len(all) != 1 || all[0].Model != "" {
				t.Errorf("not the engine that waited: %+v", all)
			}
		}
	}
	t.Logf("the first word came after %v", first)
	if first == 0 || first > playedWord+soon {
		t.Errorf("the first word came after %v", first)
	}
}

// cardShown is one of the things that wait, as the conversation shows it beside itself.
type cardShown struct {
	Place, ID, Job, Question, Text string
	Blocks                         bool
	Choices                        []struct{ ID, Label string }
}

func (f frame) cards() []cardShown {
	var d struct{ Waits []cardShown }
	_ = json.Unmarshal([]byte(f.raw), &d)
	return slices.DeleteFunc(d.Waits, func(c cardShown) bool { return len(c.Choices) == 0 })
}

// A worker that was ordered in the chat is allowed or refused there with one click: the card
// has all that the click needs. Before it no window says that the worker builds.
func TestWorkerIsAnsweredInTheConversation(t *testing.T) {
	r, e := orders(t)
	defer r.close()
	window := r.needsOfTerminal(nil)
	p := visit(t, r)
	f := p.until("the played engine", func(f frame) bool { return usesModel("large")(f) && f.Conversation.Facts.Mode.Current == "careful" })
	soonTrue(t, "the models", func() bool {
		all, _, err := window.Engines(t.Context())
		return err == nil && len(all) == 1 && !all[0].Coming
	})
	had := len(e.workers(r.opened.Folder))
	for i, c := range []struct {
		label  string
		opened int
	}{{"No", 0}, {"Yes, start it", 1}} {
		p.say(f, "builder")
		f = p.until("the card and the end of the reply", func(f frame) bool { return len(f.cards()) == 1 && ended(i+1)(f) })
		card := f.cards()[0]
		if card.Place != "tasks" || !card.Blocks || !strings.Contains(card.Text, "Who does it: Played · Played Large · high effort · Ask first.") || !strings.Contains(card.Text, "Write one page") {
			t.Fatalf("the card says %+v", card)
		}
		job := p.job(card.Job)
		if job.Waits == "" {
			t.Errorf("Tasks says that it builds: %+v", job)
		}
		runs, err := window.Work.Runs()
		if err != nil || !slices.ContainsFunc(runs, func(k terminal.Run) bool { return k.ID == card.ID && k.Asks }) {
			t.Errorf("the terminal says that it builds: %+v %v", runs, err)
		}
		if n := len(e.workers(r.opened.Folder)) - had; n != 0 {
			t.Fatalf("%d workers before the answer", n)
		}
		at := slices.IndexFunc(card.Choices, func(o struct{ ID, Label string }) bool { return o.Label == c.label })
		if at < 0 {
			t.Fatalf("the card has no %q: %+v", c.label, card.Choices)
		}
		p.do("work", "answer", map[string]any{"id": card.Job, "question": card.Question, "choice": card.Choices[at].ID})
		if c.opened > 0 {
			soonTrue(t, "the worker", func() bool { return len(e.workers(r.opened.Folder)) == had+1 })
		} else {
			p.until("that it was not started", rawHas("You said No, so this worker was not started."))
		}
		f = p.until("the card is gone", func(f frame) bool {
			return !slices.ContainsFunc(f.cards(), func(o cardShown) bool { return o.Question == card.Question && o.Job == card.Job })
		})
		runs, _ = window.Work.Runs()
		if slices.ContainsFunc(runs, func(k terminal.Run) bool { return k.ID == card.ID && k.Asks }) {
			t.Errorf("it still waits for a yes: %+v", runs)
		}
	}
	if n := len(e.workers(r.opened.Folder)) - had; n != 1 {
		t.Errorf("%d workers after one No and one Yes", n)
	}
}

type jobShown struct{ ID, Waits string }

// job is a piece of work as Tasks shows it.
func (p *page) job(id string) (job jobShown) {
	p.t.Helper()
	var d struct {
		Places struct{ Work struct{ Jobs []jobShown } }
	}
	raw := p.get("/api/board")
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		p.t.Fatal(err)
	}
	for _, j := range d.Places.Work.Jobs {
		if j.ID == id {
			return j
		}
	}
	p.t.Fatalf("Tasks has no job %q: %+v", id, d.Places.Work.Jobs)
	return job
}

// inTheWay is a project with finished work that changes a file which the user has changed too.
type inTheWay struct {
	t      *testing.T
	o      oldProject // only for its folder and its Git
	r      *root
	p      *page
	run    string
	window terminal.Needs
}

const (
	sevenLines = "1\n2\n3\n4\n5\n6\n7\n"
	workOfIt   = "1\n2\n3\n4\n5\n6\nworker\n"
)

func beginInTheWay(t *testing.T, mine string) inTheWay {
	t.Helper()
	w := inTheWay{t: t, o: oldProject{t: t, git: gitHere(t), folder: t.TempDir()}}
	w.r, _ = begin(t, w.o.folder, t.TempDir())
	repository(t, w.o.git, w.o.folder)
	for _, step := range []struct{ branch, text string }{{"", sevenLines}, {"worked", workOfIt}} {
		if step.branch != "" {
			w.o.run("checkout", "-q", "-b", step.branch)
		}
		w.o.write(filepath.Join(w.o.folder, "list.txt"), step.text)
		w.o.run("add", "list.txt")
		w.o.run("commit", "-q", "-m", "List")
	}
	w.o.run("checkout", "-q", "main")
	w.o.write(filepath.Join(w.o.folder, "list.txt"), mine)
	w.o.write(filepath.Join(w.o.folder, "other.txt"), "also mine\n") // in nobody's way
	w.window = w.r.needsOfTerminal(nil)
	w.p, _ = startPage(t, w.r)
	w.p.do("work", "bring", map[string]any{"id": "worked"})
	runs, err := w.r.work.Runs()
	if err != nil || len(runs) != 1 {
		t.Fatalf("not one run: %+v %v", runs, err)
	}
	w.run = runs[0].ID
	soonTrue(t, "the run on the page", func() bool { _, there := w.shown(); return there })
	return w
}

// press is a press under Tasks that may be refused.
func (w inTheWay) press(action string, aside bool) (status, text string) {
	w.t.Helper()
	got := w.p.ask("/api/do", map[string]any{"section": "work", "action": action, "id": w.run, "on": aside})
	status, _ = got["status"].(string)
	text, _ = got["text"].(string)
	return status, text
}

// offers waits until the page has the two buttons for the run, or has them no more.
func (w inTheWay) offers(want bool) {
	w.t.Helper()
	soonTrue(w.t, map[bool]string{true: "the two buttons", false: "the end of the two buttons"}[want], func() bool {
		buttons, there := w.shown()
		return there && buttons == want
	})
}

func (w inTheWay) shown() (buttons, there bool) {
	w.t.Helper()
	var d struct {
		Places struct {
			Work struct {
				Can  struct{ Settle bool }
				Runs []struct {
					ID    string
					InWay bool
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(w.p.get("/api/board")), &d); err != nil {
		w.t.Fatal(err)
	}
	for _, k := range d.Places.Work.Runs {
		if k.ID == w.run {
			buttons, there = k.InWay && d.Places.Work.Can.Settle, true
		}
	}
	return buttons, there
}

func (w inTheWay) file(name string) string {
	data, _ := os.ReadFile(filepath.Join(w.o.folder, name))
	return string(data)
}

// noted counts the lines of the journal that a window shows with this text.
func (w inTheWay) noted(part string) (n int) {
	w.t.Helper()
	lines, err := w.r.opened.LastLines(50)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, l := range lines {
		if strings.Contains(lineShown(l), part) {
			n++
		}
		if strings.Contains(l.Text, "list.txt") {
			w.t.Errorf("a report would name the file: %q", l.Text)
		}
	}
	return n
}

func (w inTheWay) refusedFirst() {
	w.t.Helper()
	w.offers(true) // before anybody pressed Accept
	if status, text := w.press("accept", false); status != "refused" || !strings.Contains(text, "list.txt") {
		w.t.Fatalf("not refused: %q %q", status, text)
	}
	w.offers(true)
	runs, err := w.window.Work.Runs()
	if err != nil || !slices.Equal(runs[0].InTheWay, []string{"list.txt"}) {
		w.t.Fatalf("the terminal does not name the file: %+v %v", runs, err)
	}
}

// Own changes in the way of a merge are committed by one press on the page, and the work is
// merged. Everything else of the user stays as it is.
func TestOwnChangesAreCommittedOnThePage(t *testing.T) {
	w := beginInTheWay(t, "mine\n2\n3\n4\n5\n6\n7\n")
	defer w.r.close()
	w.refusedFirst()
	if status, text := w.press("settle", false); status != "done" || !strings.Contains(text, "list.txt are in a commit on your branch main now") {
		t.Fatalf("not settled: %q %q", status, text)
	}
	if got := w.file("list.txt"); got != "mine\n2\n3\n4\n5\n6\nworker\n" || w.file("other.txt") != "also mine\n" {
		t.Errorf("the folder has %q", got)
	}
	w.offers(false)
	if runs, _ := w.r.work.Runs(); runs[0].State != work.RunAccepted {
		t.Errorf("not accepted: %+v", runs[0])
	}
	if a, b := w.noted("was merged into main"), w.noted("are in a commit on your branch"); a != 1 || b != 1 {
		t.Errorf("noted %d merges and %d commits", a, b)
	}
}

// When both changed the same places the changes are committed, the page says so and why
// nothing was merged, each once, and does not offer to commit them again.
func TestOwnChangesMeetAConflict(t *testing.T) {
	w := beginInTheWay(t, "1\n2\n3\n4\n5\n6\nmine\n")
	defer w.r.close()
	w.refusedFirst()
	status, text := w.press("settle", false)
	if status != "refused" || strings.Count(text, "are in a commit on your branch main now") != 1 || strings.Count(text, "Nothing was merged") != 1 || !strings.Contains(text, "both changed the same places") {
		t.Fatalf("it says %q %q", status, text)
	}
	if n := w.noted("are in a commit on your branch"); n != 1 {
		t.Errorf("the commit is noted %d times", n)
	}
	w.offers(false)
	if !w.r.conflicts(w.run) {
		t.Error("it is not shown as a conflict")
	}
	if got := w.file("list.txt"); got != "1\n2\n3\n4\n5\n6\nmine\n" {
		t.Errorf("the folder has %q", got)
	}
}

// A file that was staged and then changed again is not touched, and the page says why once.
func TestOwnChangesInTwoVersionsStay(t *testing.T) {
	w := beginInTheWay(t, "mine\n2\n3\n4\n5\n6\n7\n")
	defer w.r.close()
	w.refusedFirst()
	w.o.run("add", "list.txt")
	const later = "mine, later\n2\n3\n4\n5\n6\n7\n"
	w.o.write(filepath.Join(w.o.folder, "list.txt"), later)
	if status, text := w.press("settle", false); status != "refused" || strings.Count(text, "Nothing was merged") != 1 || !strings.Contains(text, "list.txt") {
		t.Fatalf("it says %q %q", status, text)
	}
	if n := w.noted("failed: Nothing was merged"); n != 2 { // Accept and this press
		t.Errorf("noted %d failures", n)
	}
	if got := w.file("list.txt"); got != later {
		t.Errorf("the folder has %q", got)
	}
}

// Changes that are put aside in the terminal stand on the page among the branches that can be
// taken in, and the same on the page.
func TestOwnChangesArePutAside(t *testing.T) {
	for _, where := range []string{"terminal", "page"} {
		t.Run(where, func(t *testing.T) {
			w := beginInTheWay(t, "1\n2\n3\n4\n5\n6\nmine\n")
			defer w.r.close()
			w.refusedFirst()
			said := ""
			if where == "terminal" {
				d, text, err := w.window.Work.AcceptPast(t.Context(), w.run, true)
				if err != nil || d.Into != "main" {
					t.Fatalf("not merged: %+v %v", d, err)
				}
				said = text
			} else {
				status, text := w.press("settle", true)
				if status != "done" {
					t.Fatalf("not merged: %q", text)
				}
				said = text
			}
			if !strings.Contains(said, "are on the branch put-aside-") || w.file("list.txt") != workOfIt || w.file("other.txt") != "also mine\n" {
				t.Errorf("it says %q, and the folder has %q", said, w.file("list.txt"))
			}
			if list := w.p.get("/api/places/work?what=branches"); !strings.Contains(list, "put-aside-") {
				t.Errorf("not among the branches: %s", list)
			}
			if n := w.noted("was merged into main"); n != 1 {
				t.Errorf("noted %d merges", n)
			}
		})
	}
}

// What the user puts away in the terminal goes from the page too, and stays away while it
// only changes. When it was over and begins again, it is told anew.
func TestPutAwayInTheTerminalGoesFromThePage(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	window := r.needsOfTerminal(nil)
	says := window.Says(t.Context())
	p, _ := startPage(t, r)
	r.before.say(notice{id: "one", text: "First words"})
	r.before.say(notice{id: "two", text: "Another matter"})
	shows := func(f frame) string {
		var all []string
		for _, n := range f.Told {
			all = append(all, n.Text)
		}
		return strings.Join(all, "|")
	}
	p.until("both", func(f frame) bool { return shows(f) == "First words|Another matter" })
	for _, want := range []string{"First words", "Another matter"} {
		if s := next(t, says); s.Text != want {
			t.Fatalf("the terminal is told %+v", s)
		}
	}
	window.PutAway(t.Context(), "one")
	p.until("only the other one", func(f frame) bool { return shows(f) == "Another matter" })

	r.before.say(notice{id: "one", text: "Changed words"})
	r.before.say(notice{id: "two", text: "Another matter, changed"})
	f := p.until("the change of the other one", func(f frame) bool { return strings.Contains(shows(f), "matter, changed") })
	if shows(f) != "Another matter, changed" {
		t.Errorf("it came back: %q", shows(f))
	}
	// The terminal hears of neither: it would take its own click for the end of the thing.
	if s := next(t, says); s.ID != "two" || s.Gone {
		t.Fatalf("the terminal is told %+v", s)
	}

	r.before.say(notice{id: "one"})
	if s := next(t, says); s.ID != "one" || !s.Gone {
		t.Fatalf("the terminal is not told the end: %+v", s)
	}
	window.PutAway(t.Context(), "one") // a click that comes too late is about nothing
	r.before.say(notice{id: "one", text: "It is so again"})
	p.until("the new one", func(f frame) bool { return strings.Contains(shows(f), "It is so again") })
	if s := next(t, says); s.Text != "It is so again" {
		t.Fatalf("the terminal is told %+v", s)
	}
}

// The branches of an older Marshal are not offered while it is open, also when it is opened
// after this one, and taking one in is refused. When it ends they are there again.
func TestBranchesOfAnOlderMarshalThatIsOpenedLater(t *testing.T) {
	o := newOldProject(t)
	o.branch("marshal/RUN-1/hours", "hours.txt")
	o.base(`{"work_mode":"manual"}`, `{"State":"dispatching","Settings":{"work_mode":"manual"},"Tasks":[{"Branch":"marshal/RUN-1/hours","State":"handed_in","Title":"Make the hours","ResultCommit":"c1"}]}`)
	r := o.opened(t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	offered := func() bool { return strings.Contains(p.get("/api/places/work?what=branches"), "marshal/RUN-1/hours") }
	if !offered() {
		t.Fatal("it is not offered at all")
	}
	end := o.opens()
	p.until("that it is open", rawHas("An older Marshal has this folder open too."))
	if offered() {
		t.Error("its half-done work is offered")
	}
	if said := p.get("/api/places/work?what=branches"); !strings.Contains(said, "Work of the older Marshal waits") {
		t.Errorf("nothing says why it is not offered: %s", said)
	}
	if got := p.ask("/api/do", map[string]any{"section": "work", "action": "bring", "id": "marshal/RUN-1/hours"}); got["status"] != "refused" || !strings.Contains(got["text"].(string), "left alone here until that one is closed") {
		t.Errorf("not refused: %v", got)
	}
	end()
	f := p.until("that it has ended", func(f frame) bool {
		text, _ := f.notice("An older Marshal has this folder open too.")
		return text == ""
	})
	if !offered() {
		t.Error("it is not offered again")
	}
	f = p.until("the way to it", func(f frame) bool {
		_, button := f.notice("Make the hours")
		return button == "Look at it tasks/branches"
	})
	if len(f.Told) == 0 {
		t.Error("nothing is told")
	}
	if lines, err := r.opened.LastLines(50); err != nil || slices.ContainsFunc(lines, func(l project.Line) bool { return strings.Contains(l.Text, "Make the hours") }) {
		t.Errorf("a report would tell it: %+v %v", lines, err)
	}
}
