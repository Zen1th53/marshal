package marshal

import (
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// What a finished worker needs from the user before its work is merged: its connection.

// withCounter is a tree with a finished worker that asks to be called from main.js.
func withCounter(t *testing.T) (*wood, web.Run) {
	t.Helper()
	w := keptAsTree(t)
	order := w.at("screens")
	order["action"], order["words"] = "order", "Add a counter"
	if got := w.p.ask("/api/do", order); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	k := w.run("the work", "counter", finished)
	if !strings.Contains(k.Join, "main.js calls the counter") || k.JoinID == "" {
		t.Fatalf("not asked: %+v", k)
	}
	return w, k
}

func (w *wood) connects(k web.Run, on bool) (refused string) {
	w.Helper()
	got := w.p.ask("/api/do", map[string]any{"section": "work", "action": "joinbranch", "id": k.ID, "decision": k.Decision, "question": k.JoinID, "on": on})
	if got["status"] == "done" {
		return ""
	}
	refused, _ = got["text"].(string)
	return refused
}

// onGlass is the run as the terminal window shows it.
func (w *wood) onGlass(k web.Run) terminal.Run {
	w.Helper()
	all, err := w.r.needsOfTerminal(nil).Work.Runs()
	at := slices.IndexFunc(all, func(o terminal.Run) bool { return o.ID == k.ID })
	if err != nil || at < 0 {
		w.Fatalf("%+v %v", all, err)
	}
	return all[at]
}

// Work whose branch waits to be connected is not merged by an Accept that says nothing of it. The
// refusal says what is to be chosen, and the choice still stands in both windows.
func TestAcceptBeforeTheConnection(t *testing.T) {
	w, k := withCounter(t)
	if why := w.accept(k); !strings.Contains(why, "Choose whether to connect the branch before merging.") {
		t.Fatalf("%q", why)
	}
	k = w.later("the question again", "counter", asksAgain)
	if on := w.onGlass(k); on.Decision != k.Decision || len(on.Connections) != 1 {
		t.Fatalf("not in the terminal: %+v", on)
	}
	if why := w.connects(k, false); why != "" {
		t.Fatal(why)
	}
	if why := w.accept(w.later("the choice", "counter", chosenOnce)); why != "" || !w.has("screens/counter.js") {
		t.Fatalf("not merged: %q", why)
	}
}

// The call need not carry the name of the branch: a script takes a function out of it by its own
// name, and that is a connection too. An import that nothing calls is none, and says so.
func TestConnectedByAnImportedName(t *testing.T) {
	const old = "    | import * as screens from './screens/counter.js'\n    | open(screens)\n"
	for name, c := range map[string]struct{ call, says string }{
		"a call":           {"    | tally()\n", ""},
		"an import only":   {"", "could not find a new call"},
		"a list handed on": {"    | export const shop = { tally }\n", ""}, // it only has data, nothing to call
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := withCounter(t)
			w.playing(old, "    | import { count as tally } from './screens/counter.js'\n"+c.call)
			k := w.run("the work after a restart", "counter", asksAgain)
			if why := w.connects(k, true); why != "" {
				t.Fatal(why)
			}
			if c.says != "" {
				soonTrue(t, "why it is not connected", func() bool { return strings.Contains(w.r.before.textOf("run/"+k.ID), c.says) })
				if w.connects(w.later("the buttons still", "counter", asksAgain), false) != "" {
					t.Fatal("it cannot be kept separate")
				}
				return
			}
			if why := w.accept(w.isConnected("counter")); why != "" || !strings.HasSuffix(w.read("main.js"), strings.TrimPrefix(c.call, "    | ")) {
				t.Fatalf("%q %q", why, w.read("main.js"))
			}
		})
	}
}

func chosenOnce(k web.Run) bool { return finished(k) && k.CanUndoJoin }

// errStaleChoice is what the work branch says to a click on an earlier version.
const errStaleChoice = "The work changed since this choice was shown. Check the latest version and choose again."

func asksAgain(k web.Run) bool { return finished(k) && k.JoinID != "" && !k.CanUndoJoin }

// again presses "Choose again" on the page.
func (w *wood) again(k web.Run) (refused string) {
	w.Helper()
	got := w.p.ask("/api/do", map[string]any{"section": "work", "action": "undojoin", "id": k.ID, "decision": k.Decision})
	if got["status"] == "done" {
		return ""
	}
	refused, _ = got["text"].(string)
	return refused
}

// The page connects the branch with one click: an engine writes the call, the user can still
// choose the other way in the terminal, and the merge brings what was chosen last.
func TestBranchIsConnected(t *testing.T) {
	const plain = "import './screens/shop.js'\n"
	w, k := withCounter(t)
	if why := w.accept(k); why == "" || w.has("screens/counter.js") {
		t.Fatalf("merged before the user chose: %q", why)
	}
	k = w.run("the question after the refusal", "counter", finished)
	if on := w.onGlass(k).Connections; len(on) != 1 || on[0].ID != k.JoinID || on[0].Text != k.Join {
		t.Fatalf("the terminal shows %+v", on)
	}
	if why := w.connects(k, true); why != "" {
		t.Fatal(why)
	}
	old := k
	w.p.until("the news of it", rawHas("is connected. Look at the changes, then accept the work."))
	if w.read("main.js") != plain {
		t.Fatal("the user's own file changed before Accept")
	}
	k = w.run("the choice", "counter", chosenOnce)
	if why := w.connects(old, true); why != errStaleChoice {
		t.Fatalf("an old click: %q", why)
	}

	// The user closes that news. What comes after "Choose again" is news once more.
	const news = "is connected. Look at the changes"
	w.r.needsOfTerminal(nil).PutAway(t.Context(), "run/"+k.ID)
	w.p.until("the closed news", func(f frame) bool { text, _ := f.notice(news); return text == "" })
	if why := w.again(k); why != "" {
		t.Fatal(why)
	}
	if why := w.connects(w.later("the question again", "counter", asksAgain), true); why != "" {
		t.Fatal(why)
	}
	w.p.until("the news of the second connection", func(f frame) bool { text, _ := f.notice(news); return text != "" })
	k = w.run("the choice once more", "counter", chosenOnce)

	// The other way, in the terminal and after a restart. What the engine said stays on the card.
	said := k.Connected
	w.restart()
	if after := w.run("the words of the engine", "counter", chosenOnce); said == "" || after.Connected != said {
		t.Fatalf("the engine that connected it said %q, after a restart %q", said, after.Connected)
	}
	tree, on := w.r.needsOfTerminal(nil).Tree, w.onGlass(k)
	if !on.CanUndoJoin {
		t.Fatalf("it cannot be chosen again: %+v", on)
	}
	if err := tree.UndoJoin(t.Context(), k.ID, on.Decision); err != nil {
		t.Fatal(err)
	}
	if err := tree.UndoJoin(t.Context(), k.ID, on.Decision); err == nil {
		t.Fatal("an old click in the terminal")
	}
	on = w.onGlass(k)
	if on.CanUndoJoin || len(on.Connections) != 1 {
		t.Fatalf("not asked again: %+v", on)
	}
	if err := tree.Join(t.Context(), k.ID, on.Decision, on.Connections[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if err := tree.Join(t.Context(), k.ID, on.Decision, on.Connections[0].ID, true); err == nil {
		t.Fatal("an old click in the terminal")
	}
	// And back, and merged.
	k = w.run("the other choice", "counter", chosenOnce)
	if why := w.again(k); why != "" {
		t.Fatal(why)
	}
	k = w.run("the question again", "counter", asksAgain)
	if why := w.connects(k, true); why != "" {
		t.Fatal(why)
	}
	w.p.until("the news of it", rawHas("is connected. Look at the changes, then accept the work."))
	k = w.run("the last choice", "counter", chosenOnce)
	if why := w.accept(k); why != "" || !w.has("screens/counter.js") || w.read("main.js") != plain+"import * as screens from './screens/counter.js'\nopen(screens)\n" {
		t.Fatalf("%q %q", why, w.read("main.js"))
	}
	if k = w.run("the merged work", "counter", func(k web.Run) bool { return k.State == web.RunAccepted }); k.Join != "" {
		t.Fatalf("it still asks: %+v", k)
	}
	w.p.until("nobody is told to accept it any more", func(f frame) bool { return !strings.Contains(f.raw, "then accept the work.") })
}

// Kept separate, the work is merged without the call.
func TestBranchIsKeptSeparate(t *testing.T) {
	w, k := withCounter(t)
	if why := w.connects(k, false); why != "" {
		t.Fatal(why)
	}
	k = w.run("the choice", "counter", chosenOnce)
	if why := w.accept(k); why != "" || !w.has("screens/counter.js") || strings.Contains(w.read("main.js"), "counter") {
		t.Fatalf("%q %q", why, w.read("main.js"))
	}
}

// A click that connects can be stopped like any other work, and then the user chooses again.
func TestConnectingIsStopped(t *testing.T) {
	w, k := withCounter(t)
	if why := w.connects(k, true); why != "" {
		t.Fatal(why)
	}
	k = w.later("the job", "counter", func(k web.Run) bool { return k.Joining })
	if on := w.onGlass(k); !on.Joining || len(on.Connections) != 0 || k.JoinID != "" || k.Join != "" {
		t.Fatalf("asked while an engine writes it: %+v %+v", on.Connections, k)
	}
	w.p.until("that the page knows it and offers no Accept", rawHas(`"joining":true`))
	for _, j := range w.r.needsOfTerminal(nil).Work.Jobs() {
		w.r.needsOfTerminal(nil).Work.StopJob(j.ID)
	}
	k = w.later("the question again", "counter", asksAgain)
	if k.Joining || w.onGlass(k).Joining {
		t.Fatalf("still written: %+v", k)
	}
	w.p.until("the same on the page", func(f frame) bool { return !rawHas(`"joining":true`)(f) && rawHas(`"joining":false`)(f) })
	if why := w.accept(k); why == "" {
		t.Fatal("merged without its connection")
	}
	k = w.run("the question once more", "counter", asksAgain)
	if why := w.connects(k, false); why != "" {
		t.Fatal(why)
	}
}

// While the engine writes the connection the choice can be taken back on the page, and what that
// engine still wrote is not used.
func TestConnectingIsTakenBack(t *testing.T) {
	w, k := withCounter(t)
	if why := w.connects(k, true); why != "" {
		t.Fatal(why)
	}
	k = w.later("the job", "counter", func(k web.Run) bool { return k.Joining && k.CanUndoJoin })
	if why := w.again(k); why != "" {
		t.Fatal(why)
	}
	k = w.later("the question again", "counter", func(k web.Run) bool { return asksAgain(k) && !k.Joining })
	if why := w.connects(k, false); why != "" {
		t.Fatal(why)
	}
	k = w.run("the other choice", "counter", chosenOnce)
	if why := w.accept(k); why != "" || strings.Contains(w.read("main.js"), "counter") {
		t.Fatalf("%q %q", why, w.read("main.js"))
	}
}

// reviewed lets another engine look at the work, which makes another version of it.
func (w *wood) reviewed(k web.Run) web.Run {
	w.Helper()
	soonTrue(w.T, "the start of the review", func() bool { // the page itself hears a little later that the last one is over
		return w.p.ask("/api/do", map[string]any{"section": "work", "action": "review", "id": k.ID})["status"] == "done"
	})
	return w.later("the review", strings.Fields(k.Task.Title)[2], func(now web.Run) bool {
		return finished(now) && now.Review != nil && !now.Reviewing && now.Decision != k.Decision
	})
}

// A review that ended after the buttons were drawn makes the click on each of them too old, in
// both windows: the user has not seen what it found.
func TestChoiceUnderAReviewIsRefused(t *testing.T) {
	w, old := withCounter(t)
	k := w.reviewed(old)
	tree := w.r.needsOfTerminal(nil).Tree
	if why := w.connects(old, false); why != errStaleChoice {
		t.Fatalf("kept separate by an old click: %q", why)
	}
	if err := tree.Join(t.Context(), old.ID, old.Decision, old.JoinID, false); err == nil || err.Error() != errStaleChoice {
		t.Fatalf("the same in the terminal: %v", err)
	}
	if why := w.connects(k, false); why != "" {
		t.Fatal(why)
	}
	old = w.run("the choice", "counter", chosenOnce)
	k = w.reviewed(old)
	if why := w.again(old); why != errStaleChoice {
		t.Fatalf("taken back by an old click: %q", why)
	}
	if err := tree.UndoJoin(t.Context(), old.ID, old.Decision); err == nil || err.Error() != errStaleChoice {
		t.Fatalf("the same in the terminal: %v", err)
	}
	if why := w.again(k); why != "" {
		t.Fatal(why)
	}
	w.run("the question again", "counter", asksAgain)
}
