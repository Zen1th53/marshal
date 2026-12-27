package marshal

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// The files that an order names say where it belongs, also when its title fits another branch and
// when the branch is not there yet. With two of them the user chooses between just these.
func TestOrderSaysWhereItBelongs(t *testing.T) {
	w := keptAsTree(t)
	window := w.r.needsOfTerminal(nil).Work
	for _, c := range []struct {
		title, do, question, choose string
		choices                     []string
		head                        string
	}{
		{"goods", "Say hello in screens/hello.js", "", "", nil, "screens"},
		{"more goods", "Say hello in stock/index.js and/or nothing", "Grow the branch stock for “more goods”?", "Grow this branch", []string{"Grow this branch", "Not now"}, "stock"},
		{"both", "Say hello in screens/hello.js, then read stock/ and lists/goods.js.", "Where does “both” belong?", "stock", []string{"screens", "stock", "lists", "Not now"}, "stock"},
	} {
		question := ""
		for e := range window.Build(t.Context(), terminal.Task{Title: c.title, Do: c.do}, terminal.Choice{}) {
			if e.Kind == terminal.Progress && strings.HasPrefix(e.Text, "Waits until the work on this branch") {
				break // "more goods" has it now
			}
			if e.Kind != terminal.Question || e.Withdrawn {
				continue
			}
			question = e.Text
			var labels []string
			id := ""
			for _, o := range e.Choices {
				if labels = append(labels, o.Label); o.Label == c.choose {
					id = o.ID
				}
			}
			if !slices.Equal(labels, c.choices) {
				t.Errorf("%s: offered %q", c.title, labels)
			}
			if err := window.AnswerJob(e.Job, e.QuestionID, id); err != nil {
				t.Fatal(err)
			}
		}
		all, err := w.r.work.SavedRuns()
		at := slices.IndexFunc(all, func(k work.Run) bool { return k.Task.Title == c.title })
		if err != nil || at < 0 || all[at].Task.Head != c.head || question != c.question {
			t.Errorf("%s: asked %q, in %q %v", c.title, question, convert(all, func(k work.Run) string { return k.Task.Title + ": " + k.Task.Head }), err)
		}
	}
}

// Marshal does not offer to study the tree that it has just made, and does not call it built when a
// worker has changed nothing.
func TestOwnTreeIsNotStudied(t *testing.T) {
	w := plant(t, nil)
	// The engine orders nothing itself: work of its own in that branch would have the other one wait for ever.
	w.playing("when: start\n  call: marshal-work work_build\n    head: accounts\n    order: Keep customers by their name\n  say: A worker keeps the customers now.\n", "when: start\n  say: I begin.\n")
	w.say("Something nice for my neighbours")
	w.p.until("the reply", ended(1))
	w.click(w.tree("the click for a plan", func(s web.TreeState) bool { return s.CanPlan }), "plan", w.lastSaid("Something nice for my neighbours"))
	w.click(w.tree("the plan", waitsForClick), "start", nil)
	s := w.tree("the tree", func(s web.TreeState) bool { return s.CanGrow && s.Plan == nil })
	if s.Offer.Show || !strings.Contains(s.Offer.Text, "you can also leave the tree") {
		t.Errorf("it is offered, or cannot be left: %+v", s.Offer)
	}
	for range w.r.needsOfTerminal(nil).Work.Build(t.Context(), terminal.Task{Title: "nothing", Do: "Say hello, and look at src/accounts/"}, terminal.Choice{}) {
	}
	k := w.run("the work", "nothing", finished)
	if !k.Empty {
		t.Fatalf("it changed something: %+v", k)
	}
	if found, compared, err := w.r.needsOfWeb().Work.Drift(t.Context(), k.ID); compared || err != nil || len(found) != 0 {
		t.Errorf("held against the map: %v %v %v", found, compared, err)
	}
}

// lastSaid is what the page sends with "Plan this as a tree": the conversation on the screen,
// and its last message.
func (w *wood) lastSaid(text string) map[string]any {
	w.Helper()
	id := w.talks()[text]
	c, err := w.r.conversation.Open(id)
	if err != nil || len(c.Turns) == 0 {
		w.Fatalf("%q was not said: %v", text, err)
	}
	return map[string]any{"conversation": id, "turn": c.Turns[len(c.Turns)-1].ID}
}

// words sends one message from the terminal window and waits for its end.
func (w *wood) words(m terminal.Message) (end terminal.Event) {
	w.Helper()
	for e := range w.r.needsOfTerminal(nil).Send(w.Context(), m) {
		end = e
	}
	if end.Kind != terminal.Finished {
		w.Fatalf("%q: %+v", m.Text, end)
	}
	return end
}

func (w *wood) planned() int {
	return w.heard.sentTimes("Plan the first folders of a new software project")
}

func waitsForClick(s web.TreeState) bool { return s.Plan != nil && !s.Running }

// The click plans what stands in the conversation on the screen, not what was said last elsewhere.
func TestPlanOfTheConversationOnTheScreen(t *testing.T) {
	w := plant(t, nil)
	w.words(terminal.Message{Text: "A place for my neighbours"})
	shown := w.lastSaid("A place for my neighbours")
	w.words(terminal.Message{Text: "How are you today"})
	s := w.tree("the click for a plan", func(s web.TreeState) bool { return s.CanPlan })
	if why := w.press(s, "plan", map[string]any{"conversation": shown["conversation"], "turn": "another"}); !strings.Contains(why, "This message changed") {
		t.Fatalf("a message that is not the last one there: %q", why)
	}
	w.click(s, "plan", shown)
	w.tree("the plan", waitsForClick)
	if order := w.heard.message("Plan the first folders"); !strings.Contains(order, "A place for my neighbours") || strings.Contains(order, "How are you") {
		t.Fatalf("planned from %s", order)
	}
}

// "Change the plan" takes the next message from where it was clicked. Words in another
// conversation are answered, and so is a question that came instead of a change.
func TestChangeOfThePlanIsOneMessage(t *testing.T) {
	w := plant(t, nil)
	w.say("Something nice for my neighbours")
	w.p.until("the reply", ended(1))
	w.click(w.tree("the click for a plan", func(s web.TreeState) bool { return s.CanPlan }), "plan", w.lastSaid("Something nice for my neighbours"))
	s := w.tree("the plan", waitsForClick)
	w.click(s, "change", nil)
	if end := w.words(terminal.Message{Text: "How are you"}); end.TreePlan != nil || w.planned() != 1 {
		t.Fatalf("words in another conversation changed the plan: %+v", end)
	}
	w.say("Without a cellar")
	w.p.shows("the changed plan", ended(2))
	if w.planned() != 2 {
		t.Fatalf("planned %d times", w.planned())
	}
	w.nextPlay(`    | {"name":"Shop","does":"Runs the shop.","language":"go","branches":[
    | {"name":"accounts","does":"Keeps the customers.","imports":[]},
    | {"name":"orders","does":"Takes orders.","imports":[]}]}`, `    | No project.`)
	w.click(w.tree("the plan again", waitsForClick), "change", nil)
	w.say("This is only a question")
	w.p.shows("its answer", ended(3))
	before := w.planned()
	w.say("And another one")
	w.p.shows("the answer to the next", ended(4))
	if w.planned() != before {
		t.Error("the next message had to wait for a planner too")
	}
}

// Notes, a drawing and a written brief are no code: a tree can begin beside them, and nobody is
// asked to have them studied. A plan that waits is not taken away by a new file.
func TestTreeBesideNotes(t *testing.T) {
	w := plant(t, map[string]string{"notes.txt": "A shop.\n", "docs/brief.md": "# Shop\n", "docs/plan.pdf": "%PDF"})
	w.say("Something nice for my neighbours")
	w.p.until("the reply", ended(1))
	s := w.tree("the click for a plan", func(s web.TreeState) bool { return s.CanPlan })
	if s.Offer.Show || s.Offer.Study != "" {
		t.Fatalf("a study of a project without code is offered: %+v", s.Offer)
	}
	w.click(s, "plan", w.lastSaid("Something nice for my neighbours"))
	w.tree("the plan", waitsForClick)
	w.write("Makefile", "all:\n")
	w.r.lookAtTree(nil)
	if w.r.treeNow().Plan == nil {
		t.Fatal("a Makefile took the plan away")
	}
	w.write("main.js", "export {}\n")
	w.r.lookAtTree(nil)
	s = w.tree("the plan beside code", func(s web.TreeState) bool { return s.Plan != nil && s.Offer.Show })
	if why := w.press(s, "start", nil); !strings.Contains(why, "study") || w.has("src") {
		t.Fatalf("started beside code: %q", why)
	}
	w.click(w.tree("the card still", func(s web.TreeState) bool { return s.Plan != nil }), "later", nil)
	w.tree("no card any more", func(s web.TreeState) bool { return s.Plan == nil && !s.Offer.Show })
}

// Marshal ends in the middle of "Start this tree". After the next start the same click makes what
// is missing, commits the files, leaves those of the user alone and sends the request once.
func TestStartGoesOnAfterAnEnd(t *testing.T) {
	for name, c := range map[string]struct {
		files bool // the tree was made, but nobody was told
		lost  string
	}{"before the first file": {}, "after the last file": {files: true}, "in the middle": {true, "src/orders/node.json"}} {
		t.Run(name, func(t *testing.T) {
			w := plant(t, map[string]string{"notes.txt": "A shop.\n"})
			w.say("Something nice for my neighbours")
			w.p.until("the reply", ended(1))
			w.click(w.tree("the click for a plan", func(s web.TreeState) bool { return s.CanPlan }), "plan", w.lastSaid("Something nice for my neighbours"))
			w.tree("the plan", waitsForClick)
			w.write("todo.md", "Mine.\n")
			w.cutOffStart(c.files)
			if c.lost != "" {
				w.remove(c.lost)
			}
			w.restart()
			s := w.tree("the card after the end", waitsForClick)
			if c.lost != "" {
				if why := w.press(s, "start", nil); !strings.Contains(why, "a part of it is missing") {
					t.Fatalf("%q", why)
				}
				w.remove("src")
				w.remove("TREE.md")
				w.remove("go.mod")
				w.restart()
				s = w.tree("the card once more", waitsForClick)
			}
			w.click(s, "start", nil)
			w.tree("the tree", func(s web.TreeState) bool { return s.CanGrow && s.Plan == nil })
			w.run("the first work", "Keep customers", finished)
			if left := w.says("status", "--porcelain"); left != "?? todo.md" {
				t.Errorf("not in the commit, or the user's file in it: %q", left)
			}
			sent := 0
			for _, id := range w.talks() {
				c, _ := w.r.conversation.Open(id)
				for _, turn := range c.Turns {
					if strings.HasPrefix(turn.Text, "Start this tree.") && turn.State != conversation.TurnFailed {
						sent++
					}
				}
			}
			if sent != 1 {
				t.Errorf("the request was sent %d times", sent)
			}
		})
	}
}

// cutOffStart does what "Start this tree" does until Marshal ends in it.
func (w *wood) cutOffStart(files bool) {
	w.Helper()
	var first firstWork
	if there, err := w.r.keptTree(treeFirst, &first); err != nil || !there {
		w.Fatal("no request is kept", err)
	}
	plan, err := w.r.mapped.TreePlan()
	if err != nil {
		w.Fatal(err)
	}
	first.Starting = &startingTree{Plan: plan, Before: w.r.thereBefore(), Since: time.Now()}
	if err := w.r.keepTree(treeFirst, first); err != nil {
		w.Fatal(err)
	}
	if files {
		saved := w.planFile()
		text, err := os.ReadFile(saved)
		if err != nil {
			w.Fatal(err)
		}
		if _, err := w.r.mapped.StartTree(w.Context()); err != nil {
			w.Fatal(err)
		}
		if err := os.WriteFile(saved, text, 0o600); err != nil {
			w.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(saved), "tree.json"), []byte(`{"Folder":"src","Choice":"Start this tree","Language":"go","Starting":true}`), 0o600); err != nil {
			w.Fatal(err)
		}
	}
}

func (w *wood) remove(name string) {
	w.Helper()
	if err := os.RemoveAll(filepath.Join(w.folder, name)); err != nil {
		w.Fatal(err)
	}
}

// planFile is where the architecture branch keeps the plan until its tree is made.
func (w *wood) planFile() (found string) {
	w.Helper()
	_ = filepath.WalkDir(w.state, func(name string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "plan.json" {
			found = name
		}
		return nil
	})
	if found == "" {
		w.Fatal("no plan is kept")
	}
	return found
}
