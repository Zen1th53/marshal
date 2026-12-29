package marshal

import (
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/work"
)

// movedOut is the played engine with two accounts. The second one is gone from the moment when
// it is to be used, so that no session is opened with it before.
type movedOut struct {
	*engines.Head
	gone *atomic.Bool
}

func (m movedOut) Accounts() []engines.Account {
	of := func(id, email string) engines.Account {
		return engines.Account{Engine: "played", Title: "Played", ID: id, Email: email, Usual: id == "played", SignIn: engines.SignedIn}
	}
	all := []engines.Account{of("played", "a…@example.org"), of("second", "b…@example.org")}
	if m.gone.Load() {
		return all[:1]
	}
	return all
}

func (m movedOut) WithRoom(_, account string) (all []engines.Account) {
	for _, a := range m.Accounts() {
		if a.ID != account {
			all = append(all, a)
		}
	}
	return all
}

func (m movedOut) ModelsOf(ctx context.Context, engine, _ string) (engines.Models, *engines.Failure) {
	return m.Head.ModelsOf(ctx, engine, "")
}

func (m movedOut) OpenTelling(ctx context.Context, o engines.Order, say func(string)) (engines.Session, *engines.Failure) {
	if o.Account == "second" {
		m.gone.Store(true)
		return "", &engines.Failure{Text: goneLine, AccountGone: true}
	}
	o.Account = ""
	return m.Head.OpenTelling(ctx, o, say)
}

// writes types a text and presses a button.
func (g *glass) writes(text, send string) {
	g.t.Helper()
	_, _ = io.WriteString(g.keys, text)
	g.sees(text)
	if send == "[ Send ]" { // it always stands there, and always counts
		g.click(send)
		return
	}
	g.pressesAway(send)
}

// The chosen account went away. The terminal window asks at the message and answers it after one
// click, and a worker that waits for an account gets one from its own page.
func TestGoneAccountInTheTerminalWindow(t *testing.T) {
	gone := new(atomic.Bool)
	g, r, _ := inTerminalWith(t, t.TempDir(), t.TempDir(), func(e *engines.Head) engineBranch { return movedOut{e, gone} })
	g.sees("Ready")
	p := visit(t, r)
	f := p.until("both accounts in Settings", func(f frame) bool { return f.has("accounts", "b…@example.org") })
	p.do("settings", "set", map[string]any{"id": "accounts", "option": f.partOption(t, "accounts", "Played", "b…@example.org")})
	gone.Store(true)
	const other = "[ Go on with Played (a…@example.org) ]"

	g.writes("Hello there", "[ Send ]")
	g.sees(goneLine)
	if strings.Contains(g.shown(), "You said") {
		t.Fatal("it was answered with another account before the question")
	}
	g.pressesTo(other, "You said: Hello there")

	g.pressesTo("[ Actions ]", "  Functions")
	g.pressesTo("  Functions", "  Build ")
	g.pressesTo("  Build ", "What is to be built?")
	g.writes("Hello worker", "[ Give it to a worker ]")
	g.sees("! " + goneLine)
	const goOn = "[ Go on with Played Played Large high, account a…@example.org"
	g.pressesTo("[ Actions ]", "  Functions")
	g.pressesTo("  Functions", "  All workers")
	g.pressesTo("  All workers", "│   Hello worker")
	g.pressesTo("│   Hello worker", goOn)
	g.pressesAway(goOn)
	soonTrue(t, "the worker with the other account", func() bool {
		all, _ := r.work.Runs()
		return slices.ContainsFunc(all, func(k work.Run) bool { return !k.AccountGone && k.State == work.RunFinished })
	})
}

// Two models of the played engine: the choice beside Send says who gets the message and stays,
// both write side by side, and stay so when they are done.
func TestTwoVoicesInTheTerminalWindow(t *testing.T) {
	g, _, _ := inTerminal(t, t.TempDir(), t.TempDir())
	g.sees("Ready")
	g.pressesAway("[ Not now ]") // the offer to study the project takes its place on the screen
	g.pressesTo("[ Model and effort ]", "Add a second model")
	g.pressesTo("Add a second model", "A lead and an adviser")
	g.pressesTo("Played Middle", "● Played Middle")
	g.pressesAway("[ Close ]")
	g.pressesTo("[ with the adviser", "[ only Played Middle ]")
	g.pressesTo("[ only Played Middle ]", "[ only Played Middle ▾ ]")
	g.writes("Hello there", "[ Send ]")
	g.sees("You said: Hello there")
	g.sees("[ Let the lead act on this ]")
	if all := g.shown(); strings.Contains(all, "· the lead") || !strings.Contains(all, "[ only Played Middle ▾ ]") {
		t.Fatalf("not only the second, or the choice is forgotten:\n%s", all)
	}

	g.pressesTo("[ only Played Middle ▾ ]", "with the adviser ]")
	g.pressesTo("with the adviser ]", "[ with the adviser ▾ ]")
	g.writes("Make a todo list", "[ Send ]")
	beside := func() bool {
		return slices.ContainsFunc(strings.Split(g.shown(), "\n"), func(row string) bool {
			return strings.Contains(row, "Played Large · the lead") && strings.Contains(row, "Played Middle · the second")
		})
	}
	g.waits("both side by side", beside)
	g.waits("steps of both side by side", func() bool { return strings.Contains(g.shown(), "To do (Played Played Large)") })
	g.waits("both done, still side by side", func() bool {
		return beside() && strings.Count(g.shown(), "All steps are done") == 2
	})
}

// The page of the played engine does the same: the choice reaches the right voice and stays, and
// both write at the same time.
func TestTwoVoicesOnThePage(t *testing.T) {
	script, folder, state := filepath.Join(t.TempDir(), "walk.play"), t.TempDir(), t.TempDir()
	r, p := playedIn(t, script, folder, state)
	defer func() { r.close() }()
	f := p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current != "" && f.Marshal.Provider == "played" })
	p.press(f, map[string]any{"action": "second", "value": "add"})
	f = p.until("the second", func(f frame) bool { return drawn(f).Conversation.Facts.Second != nil })
	p.press(f, map[string]any{"action": "who", "value": "second"})
	f = p.until("only the second", func(f frame) bool { return drawn(f).Conversation.Facts.Who == "second" })
	p.say(f, "Hello there")
	f, turn := p.both("the second alone", 1)
	if !turn.Absent || turn.Second == nil || turn.Second.text() == "" || drawn(f).Conversation.Facts.Who != "second" {
		t.Fatalf("not only the second: %+v %+v", turn, turn.Second)
	}
	p.press(f, map[string]any{"action": "who", "value": "both"})
	f = p.until("both", func(f frame) bool { return drawn(f).Conversation.Facts.Who == "both" })
	p.say(f, "Make a todo list")
	p.until("both at work at once", func(f frame) bool {
		all := drawn(f).Thread.Turns
		return len(all) == 2 && all[1].Second != nil && len(all[1].Blocks) > 0 && len(all[1].Second.Blocks) > 0 &&
			all[1].State != "complete" && all[1].Second.State != "complete"
	})
	if _, turn = p.both("both ends", 2); turn.text() == "" || turn.Second == nil || turn.Second.text() == "" {
		t.Fatalf("not both: %+v %+v", turn, turn.Second)
	}
	// Both are there with their own words and models on a page that is loaded anew, and after a restart.
	whole := func(p *page, id string) {
		t.Helper()
		p.conversation(p.shows("the page", func(f frame) bool { return f.Conversation.ID != "" }), "resume", id)
		p.until("both replies again", func(f frame) bool {
			all := drawn(f).Thread.Turns
			return len(all) == 2 && !all[1].Absent && all[1].Second != nil && all[1].text() == turn.text() && all[1].Second.text() == turn.Second.text() &&
				strings.Contains(f.raw, "Played Large") && strings.Contains(f.raw, "Played Middle")
		})
	}
	all, err := r.conversation.Conversations()
	if err != nil || len(all) != 1 {
		t.Fatal(all, err)
	}
	id := all[0].ID
	whole(visit(t, r), id)
	r.close()
	r, p = playedIn(t, script, folder, state)
	whole(p, id)
}
