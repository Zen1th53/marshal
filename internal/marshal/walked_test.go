package marshal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// What users met when they walked through Marshal with real engines, with their own words and
// plans. Only the engine is played.

// The engine that builds after "Start this tree" is told which folders are there already and in
// which language they are, also when it never saw the plan. The user's message stays as it is.
func TestStartTellsWhatWasMade(t *testing.T) {
	const order = "Make a small shop: a list of goods, a basket, an order"
	w := plant(t, nil)
	w.playing(`    | {"name":"Shop","does":"Runs the shop.","language":"go","branches":[
    | {"name":"accounts","does":"Keeps the customers.","imports":[]},
    | {"name":"orders","does":"Takes orders.","imports":[]}]}`, `    | {"name":"Shop","does":"Runs a small shop with goods, a basket and orders.","language":"go","branches":[
    | {"name":"goods","does":"Keeps the list of goods and their prices.","imports":[]},
    | {"name":"basket","does":"Holds the goods a customer has picked and their amounts.","imports":[]},
    | {"name":"orders","does":"Takes an order and keeps it.","imports":[]}]}`,
		"    order: Make a small shop\n", "    order: "+order+"\n",
		"when: start\n  call: marshal-work work_build\n    head: accounts\n    order: Keep customers by their name\n  say: A worker keeps the customers now.\n", "when: start\n  say: I begin.\n")
	w.say(order)
	w.p.until("the reply", ended(1))
	w.click(w.tree("the plan", waitsForClick), "start", nil)
	w.tree("the tree", func(s web.TreeState) bool { return s.CanGrow && s.Plan == nil })
	w.p.shows("the reply to the start", ended(2))
	told := w.heard.message("Start this tree.")
	for _, want := range []string{"src/goods: Keeps the list of goods", "src/basket: ", "src/orders: ", "Language: go"} {
		if !strings.Contains(told, want) {
			t.Errorf("the engine is not told %q: %s", want, told)
		}
	}
	for id := range map[string]bool{w.talks()[order]: true} {
		c, err := w.r.conversation.Open(id)
		if err != nil || len(c.Turns) != 2 || c.Turns[1].Text != "Start this tree.\n\n"+order {
			t.Errorf("the user reads %+v %v", c.Turns, err)
		}
	}
	w.say("How are you")
	w.p.shows("the next reply", ended(3))
	if next := w.heard.message("How are you"); strings.Contains(next, "Language: go") {
		t.Errorf("told again: %s", next)
	}
}

// The question where a branch belongs can be closed, on the page and for a worker's order.
func TestPlaceQuestionCanBeClosed(t *testing.T) {
	w := keptAsTree(t)
	w.click(w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow }), "suggest", map[string]any{"words": "A discount in the shop"})
	s := w.tree("the places", func(s web.TreeState) bool { return s.Suggestion != nil })
	if len(s.Suggestion.Choices) < 2 || s.Suggestion.No != "Not now" {
		t.Fatalf("%+v", s.Suggestion)
	}
	w.click(s, "cancel", nil)
	w.tree("no question", func(s web.TreeState) bool { return s.Suggestion == nil })
	w.restart()
	if s = w.tree("the page after a restart", func(s web.TreeState) bool { return s.CanGrow }); s.Suggestion != nil {
		t.Errorf("asked again: %+v", s.Suggestion)
	}

	window, asked := w.r.needsOfTerminal(nil).Work, false
	for e := range window.Build(t.Context(), terminal.Task{Title: "both", Do: "Say hello in screens/hello.js, then read stock/ and lists/goods.js."}, terminal.Choice{}) {
		if e.Kind != terminal.Question || e.Withdrawn {
			continue
		}
		asked = true
		at := slices.IndexFunc(e.Choices, func(c terminal.QuestionChoice) bool { return c.No })
		if at < 0 || e.Choices[at].Label != "Not now" {
			t.Fatalf("%q cannot be closed: %+v", e.Text, e.Choices)
		}
		if err := window.AnswerJob(e.Job, e.QuestionID, e.Choices[at].ID); err != nil {
			t.Fatal(err)
		}
	}
	if all, _ := w.r.work.SavedRuns(); !asked || len(all) != 0 {
		t.Errorf("asked: %v, begun: %+v", asked, all)
	}
}

// A branch that is grown for a long order: its worker gets all of it, and the work is called after
// its beginning, also in the line about its merge.
func TestLongOrderIsNoTitle(t *testing.T) {
	const order = "A greeting in screens: a function that puts a greeting before a name when the price is below 100 cents. The function label in site/label.ts must call it; ask for that connection of your branch, do not write that file yourself."
	w := keptAsTree(t)
	w.click(w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow }), "suggest", map[string]any{"words": order})
	s := w.tree("the suggestion", func(s web.TreeState) bool { return s.Suggestion != nil })
	if len(s.Suggestion.Choices) > 0 {
		w.click(s, "father", map[string]any{"choice": s.Suggestion.Choices[0].ID})
		s = w.tree("the branch", func(s web.TreeState) bool { return s.Suggestion != nil && len(s.Suggestion.Choices) == 0 })
	}
	w.click(s, "grow", nil)
	k := w.run("the work", "A greeting", func(k web.Run) bool { return k.State != web.RunRunning })
	if told := w.heard.message("The task:"); strings.Count(told, order) != 1 {
		t.Errorf("the worker has the order %d times: %s", strings.Count(told, order), told)
	}
	if n := len([]rune(k.Task.Title)); n > 80 || !strings.HasSuffix(k.Task.Title, "…") {
		t.Errorf("it is called %q", k.Task.Title)
	}
}

// An import that the user ordered on purpose. The repair takes it out all the same, and both
// windows say so before Accept. Sent back with the page's own words it stays, and then the user is
// asked with the three choices, without a Stop.
func TestOrderedImportIsNotLostInSilence(t *testing.T) {
	const straight = "when: straight\n  edit: screens/index.js\n    | import '../lists/goods.js'\n  say: It is there.\n\n"
	const takes = "when it begins: Fix these tree violations\n  wait: 600ms\n  edit: screens/index.js\n    | export const list = []\n  say: Removed the sideways import from screens/index.js.\n"
	w := keptAsTree(t)
	w.playing("when: customers\n", straight+"when: customers\n", leavesIt, takes)
	order := w.at("screens")
	order["action"], order["words"] = "order", "In screens/index.js import the list straight from ../lists/goods.js and use it. I decided this import on purpose: keep it, also when a check complains."
	if got := w.p.ask("/api/do", order); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	k := w.run("the repaired work", "screens/index.js", finished)
	if told := w.heard.message("Fix these tree violations"); !strings.Contains(told, "asks for exactly what is found above, leave it as it is") {
		t.Errorf("the worker is told to undo what was ordered: %s", told)
	}
	for window, why := range map[string]string{"page": k.Why, "terminal": w.onGlass(k).Why} {
		if !strings.Contains(why, "screens/index.js, line 1") || !strings.Contains(why, "That is not in the work any more.") {
			t.Errorf("the %s does not say what is gone: %q", window, why)
		}
	}
	w.playing("when: customers\n", straight+"when: customers\n")
	w.p.showsEnded(k.ID)
	if why := w.decides(k, "goon", map[string]any{"text": "I ordered what was taken out when this work was sent back. Put it back and leave it in."}); why != "" {
		t.Fatal(why)
	}
	again := w.sentBackFrom(k)
	if again.Tree == nil || !again.Tree.Refused || again.State != web.RunFinished {
		t.Fatalf("the user is not asked: %+v", again)
	}
	if on := w.onGlass(again); on.TreeCheck == nil || !on.TreeCheck.Refused || on.Decision == "" {
		t.Fatalf("not asked in the terminal: %+v", on)
	}
	if why := w.accept(again); why != "" || !strings.Contains(w.read("screens/index.js"), "../lists/goods.js") {
		t.Fatalf("not merged as it was ordered: %q", why)
	}
}

// sentBackFrom waits for the end of the work that went on from this one.
func (w *wood) sentBackFrom(k web.Run) (found web.Run) {
	w.Helper()
	soonTrue(w.T, "the work that went on", func() bool {
		all, err := w.r.needsOfWeb().Work.Runs()
		if err != nil {
			w.Fatal(err)
		}
		at := slices.IndexFunc(all, func(o web.Run) bool { return w.r.savedRun(o.ID).From == k.ID && o.State != web.RunRunning })
		if at >= 0 {
			found = all[at]
		}
		return at >= 0
	})
	return found
}

// Work that was sent back and came out the same says so.
func TestSentBackAndUnchanged(t *testing.T) {
	w := keptAsTree(t)
	order := w.at("screens")
	order["action"], order["words"] = "order", "Add a greeting"
	if got := w.p.ask("/api/do", order); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	k := w.run("the work", "greeting", finished)
	if k.Unchanged {
		t.Fatal("the first version counts as sent back")
	}
	w.p.showsEnded(k.ID)
	if why := w.decides(k, "goon", map[string]any{"text": "Shorten it"}); why != "" {
		t.Fatal(why)
	}
	if again := w.sentBackFrom(k); !again.Unchanged {
		t.Errorf("not said: %+v", again)
	}
}

// The engine orders work in a branch that is not there yet, with the reference of the place where it
// looked. The user presses "Grow this branch", which changes the map, and the worker begins.
func TestWorkBeginsInTheBranchJustGrown(t *testing.T) {
	changes := map[string][2]string{ // a branch is its folder and the job on its card, a part also its files
		"from the tool tree_find": {"screens/node.json", `{"address":"screens","does":"Prints receipts.","children":["refunds"]}`},
		"of a part on the map":    {"screens/shop.js", "import '../lists/goods.js'\nexport const mine = 1\n"},
	}
	for name, reference := range map[string]func(*wood) (string, error){
		"from the tool tree_find": func(w *wood) (string, error) {
			head, err := w.r.mapped.TreeHead(w.Context(), "screens", "")
			return head.Reference, err
		},
		"of a part on the map": func(w *wood) (string, error) {
			m, err := w.r.mapped.Map()
			if err != nil {
				return "", err
			}
			at, err := w.r.resolvePlace(w.Context(), architecture.Selection{Kind: "part", ID: "screens", Revision: m.Revision, Digest: m.Digest}, "")
			return at.Reference, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := keptAsTree(t)
			at, err := reference(w)
			if err != nil || at == "" {
				t.Fatalf("%q %v", at, err)
			}
			w.playing("    head: refunds\n", "    head: screens/refunds\n    reference: "+at+"\n",
				"  edit: refunds/index.js\n", "  edit: screens/refunds/index.js\n")
			w.say("Please refund")
			w.p.decide(w.p.until("the question", asks), "Grow this branch", "")
			if f := w.p.shows("the end of the reply", ended(1)); strings.Contains(said(f), "This place changed") {
				t.Fatalf("the click came to nothing: %s", said(f))
			}
			k := w.run("the refunds", "Give refunds", finished)
			if head := w.r.savedRun(k.ID).Task.Head; head != "screens/refunds" {
				t.Errorf("it began in %q", head)
			}
			// The place still counts: when it changes now, Accept asks for it again.
			w.write(changes[name][0], changes[name][1])
			w.commit()
			before := w.read("screens/refunds/index.js")
			if why := w.accept(k); why != "This place changed. Choose it again." || w.read("screens/refunds/index.js") != before {
				t.Fatalf("merged although the place changed: %q", why)
			}
			if why := w.point("screens", k); why != "" {
				t.Fatal(why)
			}
			if why := w.accept(k); why != "" || !strings.Contains(w.read("screens/refunds/index.js"), "refunds = []") {
				t.Errorf("not merged: %q", why)
			}
		})
	}
}

// Nothing begins when the place that the engine named is gone before the user clicks.
func TestNothingBeginsWhereThePlaceIsGone(t *testing.T) {
	w := keptAsTree(t)
	head, err := w.r.mapped.TreeHead(w.Context(), "lists", "")
	if err != nil {
		t.Fatal(err)
	}
	w.playing("    head: refunds\n", "    head: screens/refunds\n    reference: "+head.Reference+"\n")
	w.say("Please refund")
	f := w.p.until("the question", asks)
	if err := os.RemoveAll(filepath.Join(w.folder, "lists")); err != nil {
		t.Fatal(err)
	}
	w.commit()
	w.p.decide(f, "Grow this branch", "")
	if f := w.p.shows("the end of the reply", ended(1)); !strings.Contains(said(f), "This place changed") {
		t.Fatalf("it began for a place that is gone: %s", said(f))
	}
}

// Work was sent back and stopped before it was repaired. Both versions break the rule; only the
// later one can be accepted, in either window.
func TestOnlyTheLaterVersionCanBeAccepted(t *testing.T) {
	w := keptAsTree(t)
	w.basket()
	w.broken()
	// The next worker gets the order of the branch again. It must not end before Stop is pressed.
	w.playing("when: basket\n", "when: basket\n  wait: 10m\n")
	first := w.broken()
	w.p.showsEnded(first.ID)
	if why := w.decides(first, "fixtree", nil); why != "" {
		t.Fatal(why)
	}
	job := ""
	w.p.until("the repair", func(f frame) bool {
		var d struct {
			Places struct {
				Work struct {
					Jobs []struct{ ID, Run, State string }
				}
			}
		}
		_ = json.Unmarshal([]byte(f.raw), &d)
		for _, j := range d.Places.Work.Jobs {
			if j.State == "running" && j.Run != "" && j.Run != first.ID && w.r.savedRun(j.Run).From == first.ID {
				job = j.ID
			}
		}
		return job != ""
	})
	soonTrue(t, "the order of the next worker", func() bool { return w.heard.message("What was found wrong with the work.") != "" })
	if got := w.p.ask("/api/do", map[string]any{"section": "work", "action": "stop", "id": job}); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	second := w.sentBackFrom(first)
	if second.State != web.RunStopped {
		t.Fatalf("not stopped: %+v", second)
	}
	if second.Tree == nil || !second.Tree.Refused || second.Next != "" || w.onGlass(second).GoneOn {
		t.Fatalf("the later one does not ask: %+v", second)
	}
	if on := w.onGlass(first); !on.GoneOn {
		t.Errorf("the terminal still asks about the earlier one: %+v", on)
	}
	all, err := w.r.needsOfWeb().Work.Runs()
	if err != nil || !slices.ContainsFunc(all, func(k web.Run) bool { return k.ID == first.ID && k.Next == second.ID }) {
		t.Errorf("the page still asks about the earlier one: %v", err)
	}
	if why := w.accept(first); why == "" {
		t.Error("the earlier one was merged from the page")
	}
	if why := w.accept(second); why != "" || !strings.Contains(w.read("basket/index.js"), "../lists/goods.js") {
		t.Errorf("the later one is not merged: %q", why)
	}
}
