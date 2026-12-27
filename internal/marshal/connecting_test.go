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

func chosenOnce(k web.Run) bool { return finished(k) && k.CanUndoJoin }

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
	if why := w.connects(old, true); why != "This changed meanwhile. Look at it again." {
		t.Fatalf("an old click: %q", why)
	}

	// The other way, in the terminal and after a restart.
	w.restart()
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
	if why := w.accept(k); why != "" || !w.has("screens/counter.js") || w.read("main.js") != plain+"import './screens/counter.js'\n" {
		t.Fatalf("%q %q", why, w.read("main.js"))
	}
	if k = w.run("the merged work", "counter", func(k web.Run) bool { return k.State == web.RunAccepted }); k.Join != "" {
		t.Fatalf("it still asks: %+v", k)
	}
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
	soonTrue(t, "the job", func() bool { return w.r.connects(k.ID) })
	if asks := w.onGlass(k).Connections; len(asks) != 0 {
		t.Fatalf("asked while an engine writes it: %+v", asks)
	}
	for _, j := range w.r.needsOfTerminal(nil).Work.Jobs() {
		w.r.needsOfTerminal(nil).Work.StopJob(j.ID)
	}
	soonTrue(t, "its end", func() bool { return !w.r.connects(k.ID) })
	k = w.run("the question again", "counter", asksAgain)
	if why := w.accept(k); why == "" {
		t.Fatal("merged without its connection")
	}
	k = w.run("the question once more", "counter", asksAgain)
	if why := w.connects(k, false); why != "" {
		t.Fatal(why)
	}
}
