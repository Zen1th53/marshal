package marshal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/memory"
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
	if why := w.accept(w.run("the second", "Give refunds", connected)); !strings.Contains(why, "Marshal started to make the connection again") {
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

// What connecting does in connectedAndBroken: the new code of price, and what the compiler says.
const (
	wrapsPrice = "package price\n\nimport \"example.org/shop/price/gift_wrap_fee\"\n\nfunc Total(n, count, wrapped int) int { return n*count + gift_wrap_fee.Fee(wrapped) }\n"
	wrapsBreak = "web/web.go:38:33: not enough arguments in call to price.Total"
)

// connectedAndBroken is a project with old breaks of the tree in which a branch is connected, and
// does not build any more. The compiler is played.
func connectedAndBroken(t *testing.T) (*wood, web.Run) {
	t.Helper()
	const (
		price = "package price\n\nfunc Total(n, count int) int { return n * count }\n"
		card  = `{"address":"price","does":"Works out what a customer pays.","children":["gift_wrap_fee"]}`
		said  = "`go build ./...` fails in `web/web.go` at lines 38 and 52, which pass two arguments."
	)
	w := plant(t, map[string]string{
		"go.mod":         "module example.org/shop\n\ngo 1.24\n",
		"main.go":        "package main\n\nimport \"example.org/shop/web\"\n\nfunc main() { web.Serve() }\n",
		"web/web.go":     "package web\n\nimport \"example.org/shop/price\"\n\nfunc Serve() { println(price.Total(2, 3)) }\n",
		"price/price.go": price,
		"store/store.go": "package store\n\nimport \"example.org/shop/web\"\n\nvar Serve = web.Serve\n",
	})
	// It fails where Total takes the new argument, and builds everything else.
	compiler := "#!/bin/sh\nwhile read -r line; do case \"$line\" in *'wrapped int'*) echo '" + wrapsBreak + "'; exit 1;; esac; done < price/price.go\n"
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "go"), []byte(compiler), 0o700); err != nil {
		t.Fatal(err)
	}
	w.playing(`{"id":"start","name":"Start","does":"Starts the shop.","files":["main.js"]}`, `{"id":"start","name":"Start","does":"Starts the shop.","files":["main.go","go.mod","store/"]}`,
		`"files":["screens/"]`, `"files":["web/"]`, `"files":["lists/"]`, `"files":["price/"]`,
		"    head: refunds\n", "    head: price/gift_wrap_fee\n",
		"  edit: refunds/index.js\n    | export const refunds = []\n", writes("price/gift_wrap_fee/fee.go", "package gift_wrap_fee\n\nfunc Fee(wrapped int) int { return 200 * wrapped }"),
		"  say: Refunds are there.\n", "  say\n    | The fee is there.\n    |\n    | Join: price/price.go add gift_wrap_fee.Fee(wrapped) to the total returned by Total, with the wrapped count passed in as a new argument\n",
		"when it begins: Connect the branch at", "when it begins: The project built before this connection\n  say: "+said+"\n\nwhen it begins: Connect the branch at price/gift_wrap_fee\n"+
			writes("price/node.json", card)+"  wait: 200ms\n"+writes("price/price.go", wrapsPrice)+"  say: "+said+"\n\nwhen it begins: Connect the branch at")
	w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
	w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
	w.ordersRefunds()
	w.connect("Give refunds")
	return w, w.isConnected("Give refunds")
}

// Connecting gives a function another argument, and callers in other folders no longer compile. The
// engine says so. Before Accept the card in both windows says it, also after a restart, and the news
// does not tell the user to accept. The compiler is played.
func TestConnectionThatDoesNotBuildIsTold(t *testing.T) {
	w, k := connectedAndBroken(t)
	told := func(when string) {
		t.Helper()
		k = w.run("the connected work", "Give refunds", connected)
		if !strings.Contains(k.Why, "does not build with this connection: "+wrapsBreak) || !strings.Contains(k.Connected, "which pass two arguments") {
			t.Errorf("%s the page says %q and %q", when, k.Why, k.Connected)
		}
		if on := w.onGlass(k).Why; !strings.Contains(on, "does not build with this connection: "+wrapsBreak) || !strings.Contains(on, "which pass two arguments") {
			t.Errorf("%s the terminal says %q", when, on)
		}
		w.p.shows("the words of the engine "+when, func(f frame) bool {
			return strings.Contains(f.raw, "which pass two arguments") && strings.Contains(f.raw, "does not build with this connection")
		})
	}
	told("after Connect")
	if news := w.r.before.textOf("run/" + k.ID); !strings.Contains(news, "does not build with it") || strings.Contains(news, "accept the work") {
		t.Errorf("the news is %q", news)
	}
	if n := w.heard.sentTimes("The project built before this connection"); n != 1 {
		t.Errorf("sent back %d times", n)
	}
	w.restart()
	told("after a restart")
	if why := w.accept(k); why != "" || w.read("price/price.go") != wrapsPrice { // the user decides
		t.Errorf("it cannot be accepted: %q", why)
	}
}

// A code is forgotten that another kept note says among other words. That note is told to nobody any
// more and is marked in both windows; one press tells it again.
func TestNoteWithAForgottenCodeIsMarked(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	glass := r.needsOfTerminal(nil).Memory
	for title, body := range map[string]string{
		"Alarm code": "The alarm code is LOLAZOR-7741.",
		"Desk note":  "A paper with LOLAZOR-7741 is taped under the desk of the night guard.",
		"Door":       "The warehouse entry door is painted green.",
	} {
		if err := glass.Add(title, body, "fact"); err != nil {
			t.Fatal(err)
		}
	}
	named := func(title string) memory.Memory {
		all, err := r.memory.Search(title)
		at := slices.IndexFunc(all, func(m memory.Memory) bool { return m.Title == title })
		if err != nil || at < 0 {
			t.Fatal(title, all, err)
		}
		return all[at]
	}
	alarm := named("Alarm code")
	p.do("memory", "delete", map[string]any{"id": alarm.ID, "seen": alarm.Changed})
	p.shows("which note is withheld", func(f frame) bool {
		text, _ := f.notice("Engines are not told these kept memories")
		return strings.HasSuffix(text, "\nDesk note")
	})
	if left, err := glass.Search("Desk note"); err != nil || len(left) != 1 || !left[0].Withheld {
		t.Errorf("not marked in the terminal: %+v %v", left, err)
	}
	if known := r.known("", "claude"); strings.Contains(known, "7741") || !strings.Contains(known, "painted green") {
		t.Errorf("the engine is told %q", known)
	}
	desk := named("Desk note")
	p.do("memory", "tellagain", map[string]any{"id": desk.ID, "seen": desk.Changed})
	p.shows("that nothing is withheld", func(f frame) bool {
		text, _ := f.notice("Engines are not told these kept memories")
		return text == ""
	})
	if known := r.known("", "claude"); !strings.Contains(known, "LOLAZOR-7741") {
		t.Errorf("after the press the engine is told %q", known)
	}
}
