package marshal

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// What users met in the walks after those of walked_test.go. The orders, requests and reports are
// theirs or their engines'. Only the engine is played.

// The question names a new branch with a hyphen. One press on it, and the worker begins there.
func TestBranchWithAHyphenIsGrown(t *testing.T) {
	w := keptAsTree(t)
	w.playing("    head: refunds\n    order: Give refunds\n", "    head: screens/stock-note\n    order: Create a new branch at screens/stock-note. Write only inside that folder. Show the exact text \"few left\" beside the product name.\n",
		"when: refunds\n  edit: refunds/index.js\n    | export const refunds = []\n", "when: refunds, stock\n  edit: screens/stock-note/index.js\n    | export const stockNote = []\n")
	w.say("Please refund")
	f := w.p.until("the question", asks)
	if !strings.Contains(f.raw, "Grow the branch screens/stock-note for ") {
		t.Fatal("the question has another name")
	}
	w.p.decide(f, "Grow this branch", "")
	if f := w.p.shows("the end of the reply", ended(1)); strings.Contains(said(f), "needs a father") {
		t.Fatalf("the press came to nothing: %s", said(f))
	}
	k := w.run("the work", "stock-note", finished)
	if head := w.r.savedRun(k.ID).Task.Head; head != "screens/stock-note" {
		t.Errorf("it began in %q", head)
	}
	if why := w.accept(k); why != "" || !strings.Contains(w.read("screens/stock-note/index.js"), "stockNote") {
		t.Errorf("not merged: %q", why)
	}
}

// An order that begins with the place where it goes is called by what is to be done: in the
// question, in Tasks, on the card of the new branch and in Git.
func TestWorkIsNotCalledByItsPlace(t *testing.T) {
	const does = `Shows "few left" beside a product name when fewer than five units remain.`
	lines := []string{"Father: screens", "Folder: stock_note", "Does: " + does, "Write only within screens/stock_note."}
	for name, begins := range map[string]func(*wood){
		"ordered by the lead": func(w *wood) {
			w.say("Please refund")
			f := w.p.until("the question", asks)
			if strings.Contains(f.raw, "“Father") {
				w.Error("the question calls it by its place")
			}
			w.p.decide(f, "Grow this branch", "")
		},
		"grown by the user": func(w *wood) {
			if err := w.r.needsOfTerminal(nil).Tree.Grow(w.Context(), "screens/stock_note", strings.Join(lines, "\n")); err != nil {
				w.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := keptAsTree(t)
			w.playing("    head: refunds\n    order: Give refunds\n", "    head: screens/stock_note\n    order:\n      | "+strings.Join(lines, "\n      | ")+"\n",
				"when: refunds\n  edit: refunds/index.js\n    | export const refunds = []\n", "when: refunds, left\n  edit: screens/stock_note/index.js\n    | export const stockNote = []\n")
			w.T = t
			begins(w)
			k := w.run("the work", "", finished)
			if !strings.HasPrefix(k.Task.Title, `Shows "few left" beside`) || strings.Contains(k.Branch, "father") {
				t.Errorf("it is called %q, its branch %q", k.Task.Title, k.Branch)
			}
			if card := w.read("screens/stock_note/node.json"); strings.Contains(card, "Father") || !strings.Contains(card, "few left") {
				t.Errorf("the card says %s", card)
			}
			if told := w.heard.message("The task:"); !strings.Contains(told, "Write only within screens/stock_note.") {
				t.Errorf("the worker has not all of the order: %s", told)
			}
			if why := w.accept(k); why != "" {
				t.Fatal(why)
			}
			if log := w.says("log", "--format=%B"); strings.Contains(log, "Father") {
				t.Errorf("in the history of Git: %s", log)
			}
		})
	}
}

// "Start this tree" makes the Git repository. Tasks then does not say that there is none, neither
// on the page that was open nor on one that is opened now.
func TestTasksKnowTheRepositoryOfTheTree(t *testing.T) {
	w := plant(t, nil)
	w.playing("when: start\n  call: marshal-work work_build\n    head: accounts\n    order: Keep customers by their name\n  say: A worker keeps the customers now.\n", "when: start\n  wait: 20s\n  say: I begin.\n")
	w.say("Make a small shop")
	s := w.tree("the plan", waitsForClick)
	missing := func(f frame) bool { return strings.Contains(f.raw, "This folder has no Git repository") }
	w.p.shows("that a repository is missing", missing)
	w.click(s, "start", nil)
	w.tree("the tree", func(s web.TreeState) bool { return s.CanGrow && s.Plan == nil })
	w.says("rev-parse", "HEAD")
	ready := func(f frame) bool { return hasFunctions(f) && !missing(f) }
	visit(t, w.r).shows("Tasks on a page that is opened now", ready)
	w.p.shows("the same on the open page", ready)
}

// hasFunctions is true once the page has read what Tasks can do.
func hasFunctions(f frame) bool {
	var d struct {
		Places struct {
			Work struct{ Functions []struct{ ID string } }
		}
	}
	return json.Unmarshal([]byte(f.raw), &d) == nil && len(d.Places.Work.Functions) > 0
}

// The user names a new folder in an order. It is offered, and the work begins in it.
func TestNamedNewFolderIsOffered(t *testing.T) {
	const order = "Under src add a new folder currencies with a plain list of the currencies the shop takes (code and sign), as data only, no functions."
	w := plant(t, nil)
	w.playing(`    | {"name":"Shop","does":"Runs the shop.","language":"go","branches":[
    | {"name":"accounts","does":"Keeps the customers.","imports":[]},
    | {"name":"orders","does":"Takes orders.","imports":[]}]}`, `    | {"name":"Shop","does":"Connects the goods list, basket and order.","language":"javascript","branches":[
    | {"name":"goods","does":"Lists the goods and their prices.","imports":[]},
    | {"name":"basket","does":"Adds and removes goods and calculates the total.","imports":[]},
    | {"name":"order","does":"Takes and confirms an order.","imports":[]}]}`,
		"when: start\n  call: marshal-work work_build\n    head: accounts\n    order: Keep customers by their name\n  say: A worker keeps the customers now.\n", "when: start\n  say: I begin.\n")
	w.say("Make a small shop")
	w.click(w.tree("the plan", waitsForClick), "start", nil)
	w.tree("the tree", func(s web.TreeState) bool { return s.CanGrow && s.Plan == nil })
	w.p.shows("the reply to the start", ended(2))
	window, asked := w.r.needsOfTerminal(nil).Work, []string{}
	for e := range window.Build(t.Context(), terminal.Task{Do: order}, terminal.Choice{}) {
		if e.Kind != terminal.Question || e.Withdrawn {
			continue
		}
		asked = append(asked, e.Text)
		press := e.Choices[len(e.Choices)-1]
		for _, c := range e.Choices {
			if c.Label == "Grow this branch" {
				press = c
			}
			asked = append(asked, c.Label)
		}
		if err := window.AnswerJob(e.Job, e.QuestionID, press.ID); err != nil {
			t.Fatal(err)
		}
	}
	all, err := w.r.work.SavedRuns()
	if err != nil || len(all) != 1 || all[0].Task.Head != "currencies" || !w.has("src/currencies/node.json") {
		t.Fatalf("asked %q, begun %+v %v", asked, all, err)
	}
}

const (
	shopLine     = "import './screens/shop.js'\n"
	counterLines = "import * as screens from './screens/counter.js'\nopen(screens)\n"
	refundsLines = "import * as refunds from './refunds/index.js'\nopen(refunds)\n"
)

// writes is an edit in the script of the played engine.
func writes(file, text string) string {
	return "  edit: " + file + "\n    | " + strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n    | ") + "\n"
}

// connectsRefunds is what the played engine does when it connects the refunds, before the script's
// own way to connect.
func connectsRefunds(steps string) string {
	return "when it begins: Connect the branch at refunds\n" + steps + "\nwhen it begins: Connect the branch at"
}

// bothOrdered is a tree with two finished workers that each want a line in main.js. The engine
// connects the second one with these steps.
func bothOrdered(t *testing.T, steps string) *wood {
	t.Helper()
	w := keptAsTree(t)
	w.playing("  say: Refunds are there.\n", asksForRefunds, "when it begins: Connect the branch at", connectsRefunds(steps))
	order := w.at("screens")
	order["action"], order["words"] = "order", "Add a counter"
	if got := w.p.ask("/api/do", order); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	w.run("the counter", "counter", finished)
	w.ordersRefunds()
	return w
}

// connect presses "Connect the branch" on the work with that title.
func (w *wood) connect(title string) {
	w.Helper()
	if why := w.connects(w.run("the question", title, asksAgain), true); why != "" {
		w.Fatal(why)
	}
}

// Two branches are connected before the first Accept, and Marshal connects the second one again by
// itself. That comes to nothing: both windows say so, and the reason stays on the card.
func TestConnectingAgainThatFailsSaysWhy(t *testing.T) {
	good := writes("main.js", shopLine+counterLines+refundsLines) + "  wait: 200ms\n" + writes("node.json", bothChildren) + "  say: The start calls the refunds now.\n"
	w := bothOrdered(t, good)
	for _, title := range []string{"counter", "Give refunds"} {
		w.connect(title)
		w.isConnected(title)
	}
	w.nextPlay("  say: Refunds are there.\n", asksForRefunds, "when it begins: Connect the branch at", connectsRefunds("  say: I left everything as it is.\n"))
	if why := w.accept(w.run("the first", "counter", connected)); why != "" {
		t.Fatal(why)
	}
	if why := w.accept(w.run("the second", "Give refunds", connected)); !strings.Contains(why, "Marshal is rebuilding it") {
		t.Fatalf("not connected again: %q", why)
	}
	w.p.until("that it was not connected", rawHas("The branch of “Give refunds” was not connected."))
	k := w.later("the question again", "Give refunds", asksAgain)
	for window, why := range map[string]string{"page": k.Why, "terminal": w.onGlass(k).Why} {
		if !strings.Contains(why, "is not connected") {
			t.Errorf("the card in the %s does not say why: %q", window, why)
		}
	}
	w.restart()
	if k = w.run("the question after a restart", "Give refunds", asksAgain); !strings.Contains(k.Why, "is not connected") {
		t.Errorf("forgotten after a restart: %q", k.Why)
	}
	if why := w.connects(k, false); why != "" {
		t.Fatal(why)
	}
	if k = w.run("kept separate", "Give refunds", chosenOnce); strings.Contains(k.Why, "is not connected") {
		t.Errorf("still said: %q", k.Why)
	}
}

// The engine that connects the second branch takes the call of the first one out of the shared file.
// It is sent back for that, and after Accept both are called.
func TestSecondConnectionKeepsTheFirst(t *testing.T) {
	w := bothOrdered(t, writes("main.js", shopLine+refundsLines)+"  wait: 200ms\n"+writes("node.json", bothChildren)+
		"  say: The start calls the refunds now.\n\nwhen it begins: The connection took the use of screens out of main.js\n  wait: 200ms\n"+writes("main.js", shopLine+counterLines+refundsLines)+"  say: Both are called now.\n")
	for _, title := range []string{"counter", "Give refunds"} {
		w.connect(title)
		if why := w.accept(w.isConnected(title)); why != "" {
			t.Fatal(why)
		}
	}
	if got := w.read("main.js"); got != shopLine+counterLines+refundsLines {
		t.Errorf("the shop is now %q", got)
	}
}

// The lead has written the call and the card itself while the worker was at it. The engine that
// connects finds nothing to do, and that is a connection.
func TestConnectedAlreadyByTheLead(t *testing.T) {
	for name, steps := range map[string]string{
		"nothing to do": "  say: The refunds are already connected. Files changed: None.\n",
		"another line":  writes("main.js", shopLine+refundsLines+"if (!refunds) close()\n") + "  say: Changed main.js so that it also starts while the other branches are empty. The card needed no change.\n",
	} {
		t.Run(name, func(t *testing.T) {
			w := keptAsTree(t)
			w.playing("  say: Refunds are there.\n", asksForRefunds, "when it begins: Connect the branch at", connectsRefunds(steps))
			w.ordersRefunds()
			w.write("main.js", shopLine+refundsLines)
			w.write("node.json", `{"address":"","does":"Runs the shop.","children":["refunds"]}`)
			w.commit()
			w.connect("Give refunds")
			k := w.isConnected("Give refunds")
			if why := w.accept(k); why != "" || !strings.Contains(w.read("main.js"), refundsLines) || !strings.Contains(w.read("refunds/index.js"), "refunds = []") {
				t.Errorf("not merged: %q", why)
			}
		})
	}
}
