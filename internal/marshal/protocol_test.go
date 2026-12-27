package marshal

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// The protocol of a project that is kept as a tree, through the requests of the page: what an
// agent is told, a result that breaks a rule goes back once by itself, and then the user decides.

const (
	brokenLine = "basket/index.js, line 1 points sideways to lists."
	sentBack   = "Sent back to be fixed: " + brokenLine
	leavesIt   = "when it begins: Fix these tree violations\n  wait: 600ms\n  say: I leave it as it is.\n"
	repairsIt  = "when it begins: Fix these tree violations\n  wait: 4500ms\n  edit: basket/index.js\n    | export const basket = []\n  say: Repaired.\n"
)

// basket lets a worker begin the branch basket, which reaches sideways to lists.
func (w *wood) basket() {
	w.Helper()
	w.click(w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow }), "suggest", map[string]any{"words": "basket"})
	w.click(w.tree("the suggestion", func(s web.TreeState) bool { return s.Suggestion != nil }), "grow", nil)
}

// isFixing waits for the quiet line in both windows, and returns the job that Stop ends.
func (w *wood) isFixing() (job string) {
	w.Helper()
	w.p.until("the quiet line", func(f frame) bool {
		var d struct {
			Places struct {
				Work struct{ Jobs []struct{ ID, Fixing string } }
			}
		}
		_ = json.Unmarshal([]byte(f.raw), &d)
		for _, j := range d.Places.Work.Jobs {
			if j.Fixing == sentBack {
				job = j.ID
			}
		}
		return job != ""
	})
	soonTrue(w.T, "the line in the terminal", func() bool {
		all, _ := w.r.needsOfTerminal(nil).Work.Runs()
		return slices.ContainsFunc(all, func(k terminal.Run) bool {
			return k.State == terminal.RunRunning && k.TreeCheck != nil && k.TreeCheck.Refused && k.TreeCheck.First == brokenLine
		})
	})
	return job
}

// broken waits for the card with the findings after the worker has left them.
func (w *wood) broken() web.Run {
	w.Helper()
	k := w.later("the card", "basket", func(k web.Run) bool { return finished(k) && k.Tree != nil && k.Tree.Refused })
	var fresh []string
	for _, f := range k.Tree.Findings {
		if !f.Existing && !f.Unknown {
			fresh = append(fresh, f.Text)
		}
	}
	if k.Tree.Fixing || len(fresh) != 1 || !strings.HasPrefix(fresh[0], "basket/index.js, line 1") || !strings.Contains(fresh[0], "points sideways to lists") {
		w.Fatalf("%+v", k.Tree)
	}
	if on := w.onGlass(k); on.TreeCheck == nil || !on.TreeCheck.Refused || on.Decision == "" {
		w.Fatalf("not in the terminal: %+v", on)
	}
	return k
}

func (w *wood) decides(k web.Run, action string, more map[string]any) (refused string) {
	w.Helper()
	body := map[string]any{"section": "work", "action": action, "id": k.ID, "decision": k.Decision}
	for key, v := range more {
		body[key] = v
	}
	got := w.p.ask("/api/do", body)
	if got["status"] == "done" {
		return ""
	}
	refused, _ = got["text"].(string)
	return refused
}

// sentTimes is how often a worker was told to repair its work.
func (l *listening) sentTimes(words string) (n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, text := range l.texts {
		if strings.Contains(text, words) {
			n++
		}
	}
	return n
}

// A worker that reaches sideways repairs that when its work is sent back: the user sees one quiet
// line, and then work without any finding.
func TestBrokenWorkIsRepairedByItself(t *testing.T) {
	w := keptAsTree(t)
	w.playing(leavesIt, repairsIt)
	w.basket()
	w.isFixing()
	k := w.run("the repaired work", "basket", finished)
	if k.Tree != nil && (k.Tree.Refused || slices.ContainsFunc(k.Tree.Findings, func(f web.TreeFinding) bool { return !f.Existing })) {
		t.Fatalf("still a finding: %+v", k.Tree)
	}
	order := w.heard.message("Fix these tree violations")
	for _, want := range []string{brokenLine, "copy", "This tree begins in"} {
		if !strings.Contains(order, want) {
			t.Errorf("the worker was not told %q: %s", want, order)
		}
	}
	if n := w.heard.sentTimes("Fix these tree violations"); n != 1 {
		t.Errorf("sent back %d times", n)
	}
	if why := w.accept(k); why != "" || !w.has("basket/index.js") || strings.Contains(w.read("basket/index.js"), "lists") {
		t.Fatalf("not merged: %q", why)
	}
}

// Stop ends the repair, and what the worker had made stays, with something to do.
func TestRepairIsStopped(t *testing.T) {
	w := keptAsTree(t)
	w.playing(leavesIt, strings.Replace(repairsIt, "4500ms", "20s", 1))
	w.basket()
	if got := w.p.ask("/api/do", map[string]any{"section": "work", "action": "stop", "id": w.isFixing()}); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	k := w.run("the stopped work", "basket", func(k web.Run) bool { return k.State == web.RunStopped || k.State == web.RunFinished })
	if k.Branch == "" {
		t.Fatalf("nothing is left: %+v", k)
	}
	if why := w.decides(k, "decline", nil); why != "" {
		t.Fatalf("no way on: %s", why)
	}
}

// What is not repaired is the user's to decide, with one click in either window.
func TestUserDecidesAboutBrokenWork(t *testing.T) {
	begin := func(t *testing.T) (*wood, web.Run) {
		w := keptAsTree(t)
		w.basket()
		return w, w.broken()
	}
	accepted := func(t *testing.T, w *wood) {
		t.Helper()
		w.run("the merged work", "basket", func(k web.Run) bool { return k.State == web.RunAccepted })
		if !strings.Contains(w.read("basket/index.js"), "../lists/goods.js") {
			t.Fatal("it is not in the user's folder")
		}
		m, err := w.r.mapped.Map()
		if err != nil || len(m.AcceptedBreaks) != 1 || m.AcceptedBreaks[0].File != "basket/index.js" {
			t.Fatalf("not on the map: %+v %v", m.AcceptedBreaks, err)
		}
		words, err := w.r.needsOfTerminal(nil).Tree.Map(t.Context(), 0)
		if err != nil || !strings.Contains(words.Text, "basket/index.js, line 1") {
			t.Fatalf("not on the terminal's map: %s %v", words.Text, err)
		}
	}
	again := func(t *testing.T, w *wood, words string) {
		t.Helper()
		if words != "" {
			soonTrue(t, "the words of the user", func() bool {
				return strings.Count(w.heard.message(words), "points sideways to lists") == 1
			})
		}
		w.later("the repaired work", "basket", func(k web.Run) bool {
			return finished(k) && (k.Tree == nil || !k.Tree.Refused)
		})
		k := w.run("the work", "basket", finished)
		if why := w.accept(k); why != "" || strings.Contains(w.read("basket/index.js"), "lists") {
			t.Fatalf("not merged: %q", why)
		}
	}
	t.Run("accept on the page", func(t *testing.T) {
		w, k := begin(t)
		if why := w.accept(k); why != "" {
			t.Fatal(why)
		}
		accepted(t, w)
	})
	t.Run("accept in the terminal", func(t *testing.T) {
		w, k := begin(t)
		if _, err := w.r.needsOfTerminal(nil).Work.Accept(t.Context(), k.ID, w.onGlass(k).Decision, ""); err != nil {
			t.Fatal(err)
		}
		accepted(t, w)
	})
	t.Run("fix again on the page", func(t *testing.T) {
		w, _ := begin(t)
		w.playing("    | import '../lists/goods.js'\n", "") // the next worker does it right
		k := w.broken()
		w.p.showsEnded(k.ID)
		if why := w.decides(k, "fixtree", map[string]any{"text": "Do it differently"}); why != "" {
			t.Fatal(why)
		}
		again(t, w, "Do it differently")
	})
	t.Run("fix again in the terminal", func(t *testing.T) {
		w, _ := begin(t)
		w.playing("    | import '../lists/goods.js'\n", "") // the next worker does it right
		k := w.broken()
		if err := w.r.needsOfTerminal(nil).Work.FixAgain(t.Context(), k.ID, w.onGlass(k).Decision, "Do it differently"); err != nil {
			t.Fatal(err)
		}
		again(t, w, "Do it differently")
	})
	t.Run("decline on the page", func(t *testing.T) {
		w, k := begin(t)
		if why := w.decides(k, "decline", nil); why != "" {
			t.Fatal(why)
		}
		w.run("the declined work", "basket", func(k web.Run) bool { return k.State == web.RunDeclined })
		if strings.Contains(w.read("basket/index.js"), "lists") {
			t.Fatal("merged")
		}
	})
	t.Run("decline in the terminal", func(t *testing.T) {
		w, k := begin(t)
		if _, err := w.r.needsOfTerminal(nil).Work.Decline(t.Context(), k.ID, w.onGlass(k).Decision); err != nil {
			t.Fatal(err)
		}
		w.run("the declined work", "basket", func(k web.Run) bool { return k.State == web.RunDeclined })
	})
	t.Run("a click on an older card", func(t *testing.T) {
		w, k := begin(t)
		k.Decision = "old"
		if why := w.accept(k); why == "" || strings.Contains(w.read("basket/index.js"), "lists") {
			t.Fatalf("merged what was not shown: %q", why)
		}
	})
}

// Marshal is closed while the work is being repaired, and while the card waits.
func TestRestartWhileWorkIsRepaired(t *testing.T) {
	w := keptAsTree(t)
	w.playing(leavesIt, strings.Replace(repairsIt, "4500ms", "20s", 1))
	w.basket()
	w.isFixing()
	w.playing(leavesIt, repairsIt) // restarts in the middle of it
	k := w.run("the work that was cut off", "basket", func(k web.Run) bool { return k.State != web.RunRunning })
	if k.Branch == "" {
		t.Fatalf("nothing is left: %+v", k)
	}
	if k.State == web.RunFinished {
		if why := w.accept(k); why != "" {
			t.Fatal(why)
		}
		return
	}
	w.p.showsEnded(k.ID)
	if why := w.decides(k, "goon", nil); why != "" {
		t.Fatalf("no way on: %s", why)
	}
	k = w.later("the work that went on", "basket", finished)
	if k.Tree != nil && k.Tree.Refused {
		k = w.broken()
	}
	w.restart()
	k = w.run("the work after a restart", "basket", finished)
	if why := w.accept(k); why != "" || !w.has("basket/index.js") {
		t.Fatalf("not merged: %q", why)
	}
}

// The card with the findings and its three choices are there again after a restart.
func TestCardOfBrokenWorkOutlivesARestart(t *testing.T) {
	w := keptAsTree(t)
	w.basket()
	before := w.broken()
	w.restart()
	after := w.broken()
	if after.ID != before.ID || !slices.Equal(after.Tree.Findings, before.Tree.Findings) {
		t.Fatalf("%+v\n%+v", before.Tree, after.Tree)
	}
	if why := w.accept(after); why != "" {
		t.Fatal(why)
	}
}

// Files that the order names belong to the work, wherever they are.
func TestOrderedFilesBelongToTheWork(t *testing.T) {
	w := keptAsTree(t)
	order := w.at("screens")
	order["action"], order["words"] = "order", "Put the goods in screens/goods.js, and write apple in lists/goods.js too"
	if got := w.p.ask("/api/do", order); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	k := w.run("the work", "goods", finished)
	if n := w.heard.sentTimes("Fix these tree violations"); n != 0 || k.Tree != nil && k.Tree.Refused {
		t.Fatalf("sent back %d times: %+v", n, k.Tree)
	}
	if why := w.accept(k); why != "" || !strings.Contains(w.read("lists/goods.js"), "apple") {
		t.Fatalf("not merged: %q", why)
	}
}

// Every agent that is hired is told the rules of the tree and its own branch: who builds, who
// connects, who reviews, who plans.
func TestEveryAgentIsToldTheProtocol(t *testing.T) {
	w, k := withCounter(t)
	if why := w.connects(k, true); why != "" {
		t.Fatal(why)
	}
	k = w.isConnected("counter")
	w.reviewed(k)
	for e := range w.r.plan(t.Context(), work.PlanOrder{Text: "Let customers pay"}) {
		if e.Kind == work.Asked {
			if err := w.r.answerJob(e.Job, e.Question.ID, "no"); err != nil {
				t.Fatal(err)
			}
		}
	}
	for who, own := range map[string][]string{
		"The task:":                             {"screens", "Your folder is"},
		"Order for context only:":               {"Connect the branch at screens"},
		"You review the work of somebody else.": {"Read the branch card in screens"},
		"You plan work.":                        {`Your folder is "."`, `Your card is "node.json"`},
	} {
		order := ""
		w.heard.mu.Lock()
		for _, text := range w.heard.texts {
			if strings.HasPrefix(text, who) || who == "The task:" && strings.Contains(text, who) && !strings.HasPrefix(text, "You review") {
				order = text
			}
		}
		w.heard.mu.Unlock()
		for _, want := range append(own, "This tree begins in", "sideways", "copy", "node.json", "smallest call or registration", "hand in") {
			if !strings.Contains(order, want) {
				t.Errorf("%s: no %q in %s", who, want, order)
			}
		}
	}
}
