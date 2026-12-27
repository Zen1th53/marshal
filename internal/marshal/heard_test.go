package marshal

import (
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// What one window does shows in the other, seen from the Web page. Only the engines are
// played.

// limiting is builder with a worker that meets a limit when its task says so.
type limiting struct{ builder }

func (l limiting) Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event {
	if !strings.Contains(m.Text, "Use it up") {
		return l.builder.Send(ctx, s, m)
	}
	out := make(chan engines.Event, 1)
	out <- engines.Event{Kind: engines.KindFailed, Failed: engines.Failed{Text: "The 5h limit is reached.",
		Limit: engines.LimitReached{Reached: true, Engine: "claude", Resets: time.Now().Add(time.Hour)}}}
	close(out)
	return out
}

// places is what a frame shows of the copies and the work.
type places struct {
	Places struct {
		Copies struct{ Copies []struct{ ID string } }
		Work   struct {
			Runs []struct {
				ID, State   string
				Yours, Held bool
			}
		}
	}
}

func shownIn(f frame) (p places) {
	_ = json.Unmarshal([]byte(f.raw), &p)
	return p
}

// TestWindowsHearEachOther never presses "reload" on the page and never reads in the
// terminal without having been told to.
func TestWindowsHearEachOther(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	alone(t)
	e := limiting{builder{planning{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 99), opened: make(chan engines.Order, 99), answers: make(chan string)},
		make(chan struct{}, 9), true, make(chan struct{}, 9)}, make(chan struct{}, 9)}}
	state := t.TempDir()
	t.Setenv(stateVariable, state) // as a real engine would start the tools
	r := beginWith(t, e, folder, state)
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	window := r.needsOfTerminal(nil)
	changed := window.Changed(t.Context())
	hears := func(what string, ok func() bool) {
		t.Helper()
		for end := time.After(10 * time.Second); ; {
			select {
			case <-changed:
				if ok() {
					return
				}
			case <-end:
				t.Fatalf("the terminal never heard: %s", what)
			}
		}
	}

	// A memory, proposed by an engine in the terminal and by the user on the page.
	for range window.Send(t.Context(), terminal.Message{Text: "remember"}) {
	}
	f := p.until("the memory of the terminal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 })
	hears("its own memory", func() bool { all, _ := window.Memory.Waiting(); return len(all) == 1 })
	one := f.Places.Memory.Waiting[0]
	p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
	hears("the memory that was kept", func() bool { all, _ := window.Memory.Search("Mondays"); return len(all) == 1 })
	p.do("memory", "propose", map[string]any{"title": "Use tabs", "body": "Everywhere.", "kind": web.MemoryPreference})
	hears("the memory of the page", func() bool { all, _ := window.Memory.Waiting(); return len(all) == 1 })
	all, _ := window.Memory.Waiting()
	time.Sleep(300 * time.Millisecond) // the memories are looked at every 100 ms; one that comes and goes between is told by nobody
	if err := window.Memory.ChooseSeen(all[0].ID, all[0].Choices[1].ID, all[0].Changed, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	p.until("the memory that the terminal dropped", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })

	// A saved copy.
	looked := r.opened.CopiesChanged(t.Context())
	if err := window.Copies.Save(); err != nil {
		t.Fatal(err)
	}
	f = p.until("the copy of the terminal", func(f frame) bool { return len(shownIn(f).Places.Copies.Copies) == 1 })
	copies := func(n int) func() bool {
		return func() bool { all, _, _ := window.Copies.List(); return len(all) == n }
	}
	hears("its own copy", copies(1))
	next(t, looked) // the copies are looked at every two seconds; one that comes and goes between is told by nobody
	p.do("copies", "remove", map[string]any{"id": shownIn(f).Places.Copies.Copies[0].ID})
	hears("the copy that was removed", copies(0))
	p.do("copies", "save", map[string]any{})
	hears("the copy of the page", copies(1))

	// A result, accepted and declined in either window.
	build := func(do string) (run string) {
		t.Helper()
		var last terminal.Event
		for last = range window.Work.Build(t.Context(), terminal.Task{Title: "Greet", Do: do}, terminal.Choice{}) {
		}
		return last.Job
	}
	var last frame
	onPage := func(what, run string, yours, held bool) {
		t.Helper()
		last = p.until(what, func(f frame) bool {
			for _, k := range shownIn(f).Places.Work.Runs {
				if k.ID == run {
					return k.State != web.RunRunning && k.Yours == yours && k.Held == held
				}
			}
			return false
		})
	}
	inTerminal := func(run string, ok func(terminal.Run) bool) func() bool {
		return func() bool {
			all, _ := window.Work.Runs()
			return slices.ContainsFunc(all, func(k terminal.Run) bool { return k.ID == run && ok(k) })
		}
	}
	is := func(s terminal.RunState) func(terminal.Run) bool {
		return func(k terminal.Run) bool { return k.State == s }
	}
	run := build("Greet")
	onPage("a result of the terminal", run, true, false)
	p.do("work", "decline", map[string]any{"id": run, "decision": p.version(run)})
	hears("the decline on the page", inTerminal(run, is(terminal.RunDeclined)))
	run = build("Greet")
	onPage("the next result", run, true, false)
	hears("the next result", inTerminal(run, is(terminal.RunFinished)))
	if _, err := window.Work.Decline(t.Context(), run, versionIn(t, window.Work, run)); err != nil {
		t.Fatal(err)
	}
	onPage("the decline in the terminal", run, false, false)
	run = build("Greet")
	onPage("the last result", run, true, false)
	p.do("work", "accept", map[string]any{"id": run, "decision": p.version(run)})
	hears("the accept on the page", inTerminal(run, is(terminal.RunAccepted)))

	for _, args := range [][]string{{"rm", "-q", "made.txt"}, {"commit", "-q", "-m", "Without it"}} { // else the next one changes nothing
		cmd := exec.Command(git, args...)
		cmd.Dir = folder
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run = build("Greet")
	onPage("one more result", run, true, false)
	hears("one more result", inTerminal(run, is(terminal.RunFinished)))
	if _, err := window.Work.Accept(t.Context(), run, versionIn(t, window.Work, run), ""); err != nil {
		t.Fatal(err)
	}
	onPage("the accept in the terminal", run, false, false)

	// A worker that met a limit.
	run = build("Use it up")
	onPage("the worker at its limit", run, false, true)
	p.do("work", "decline", map[string]any{"id": run, "decision": p.version(run)})
	hears("that nobody waits for it any more", inTerminal(run, func(k terminal.Run) bool { return k.Limit != nil && k.Settled }))
	p.do("work", "build", map[string]any{"text": "Use it up once more"})
	limited := func(k terminal.Run) bool {
		run = k.ID
		return k.Task.Title == "Use it up once more" && k.Limit != nil && !k.Settled
	}
	hears("the worker of the page at its limit", func() bool {
		all, _ := window.Work.Runs()
		return slices.ContainsFunc(all, limited)
	})
	if _, err := window.Work.Decline(t.Context(), run, versionIn(t, window.Work, run)); err != nil {
		t.Fatal(err)
	}
	onPage("that it was put aside", run, false, false)

	// Each line of the log says what it is about, and the report about a problem does not.
	const memory, named = "The memory “Use tabs” was dropped.", "Build of “Use it up once more” started."
	names := func(f frame) bool {
		texts := map[string]bool{}
		for _, l := range f.Activity {
			texts[l.Text] = true
		}
		return texts[memory] && texts[named]
	}
	if !names(last) { // else no other frame has to come
		p.until("the names in Logs", names)
	}
	for _, l := range r.needsOfInstall().LastLines() {
		if strings.Contains(l, "Use ") {
			t.Fatalf("a report names it: %q", l)
		}
	}
}

// signing is the played engine with a sign-in that changes who is signed in.
type signing struct {
	*playedEngine
	in *atomic.Bool
}

func (s signing) Accounts() []engines.Account {
	all := s.playedEngine.Accounts()
	if s.in.Load() {
		all[1].Email = "b…@example.org"
	}
	return all
}

func (s signing) SignIn(ctx context.Context, engine, account string) (engines.Account, *engines.Failure) {
	s.in.Store(true)
	return s.playedEngine.SignIn(ctx, engine, account)
}

// A sign-in in the terminal shows on the page without a press.
func TestPageHearsOfASignIn(t *testing.T) {
	alone(t)
	played := &playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}
	r := beginWith(t, signing{played, &atomic.Bool{}}, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	p.until("who is signed in", rawHas("a…@example.org"))
	for l := range r.needsOfTerminal(nil).SignIn(t.Context(), "claude") {
		if l.Failed {
			t.Fatal(l.Line)
		}
	}
	p.until("the sign-in of the terminal", rawHas("b…@example.org"))
}
