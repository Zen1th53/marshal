package marshal

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// What one window does shows in the other, and what a second model may do, seen from the
// Web page. Only the engines are played.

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
	if err := window.Memory.ChooseSeen(all[0].ID, all[0].Choices[1].ID, all[0].Changed); err != nil {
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
	p.do("work", "decline", map[string]any{"id": run})
	hears("the decline on the page", inTerminal(run, is(terminal.RunDeclined)))
	run = build("Greet")
	onPage("the next result", run, true, false)
	if _, err := window.Work.Decline(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	onPage("the decline in the terminal", run, false, false)
	run = build("Greet")
	onPage("the last result", run, true, false)
	p.do("work", "accept", map[string]any{"id": run})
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
	if _, err := window.Work.Accept(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	onPage("the accept in the terminal", run, false, false)

	// A worker that met a limit.
	run = build("Use it up")
	onPage("the worker at its limit", run, false, true)
	p.do("work", "decline", map[string]any{"id": run})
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
	if _, err := window.Work.Decline(t.Context(), run); err != nil {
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

// The second model of the played engine keeps to its reading mode: what it changes without
// asking is not written, and reads as declined in both windows. The same words to the lead
// write the file.
func TestSecondWritesNothing(t *testing.T) {
	r, p := playedHere(t, filepath.Join(t.TempDir(), "walk.play"))
	defer r.close()
	f := p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	p.press(f, map[string]any{"action": "second", "value": "add"})
	f = p.until("the second", func(f frame) bool { return drawn(f).Conversation.Facts.Second != nil })
	written := filepath.Join(r.opened.Folder, "played", "settings.md")

	p.press(f, map[string]any{"action": "who", "value": "second"})
	f = p.until("who answers", func(f frame) bool { return drawn(f).Conversation.Facts.Who == "second" })
	p.say(f, "edit")
	f, turn := p.both("the second alone", 1)
	if turn.Second == nil || !turn.Absent || !strings.Contains(turn.Second.text(), "Now the real change") {
		t.Fatalf("the second did not come to its change: %+v", turn)
	}
	if !slices.ContainsFunc(turn.Second.Blocks, func(b shownBlock) bool { return b.Kind == "tool_use" && b.State == "declined" }) {
		t.Fatalf("no step was refused by the mode: %+v", turn.Second.Blocks)
	}
	c, _ := r.conversation.Conversations()
	past, err := r.needsOfTerminal(nil).OpenConversation(t.Context(), c[0].ID)
	if err != nil || !slices.ContainsFunc(past, func(m terminal.Past) bool {
		return slices.ContainsFunc(m.Pieces, func(x terminal.PastPiece) bool {
			return x.Activity != nil && x.Activity.State == terminal.ActivityRefused
		})
	}) {
		t.Fatalf("not declined in the terminal: %+v %v", past, err)
	}
	if _, err := os.Stat(written); !os.IsNotExist(err) {
		t.Fatalf("the second wrote into the project: %v", err)
	}

	p.press(f, map[string]any{"action": "who", "value": "lead"})
	f = p.until("who answers", func(f frame) bool { return drawn(f).Conversation.Facts.Who == "lead" })
	p.say(f, "edit")
	p.until("the lead's question", asks)
	if _, err := os.Stat(written); err != nil {
		t.Fatalf("the script writes nothing at all: %v", err)
	}
}

// An engine that is not sure is no second, and both windows say why.
func TestSecondIsToldBefore(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	d.advice.Store(&engines.Advice{Line: "It can write."})
	says := func(want string) func(frame) bool {
		return func(f frame) bool {
			adds := drawn(f).Conversation.Facts.Adds
			return adds != nil && adds.Says == want
		}
	}
	inTerminal := func() terminal.Engine {
		all, _, err := r.needsOfTerminal(nil).Engines(t.Context())
		at := slices.IndexFunc(all, func(e terminal.Engine) bool { return e.ID == "codex" })
		if err != nil || at < 0 {
			t.Fatalf("no Codex: %+v %v", all, err)
		}
		return all[at]
	}
	if e := inTerminal(); e.AsSecond != "It can write." || !e.NotSecond {
		t.Fatalf("the terminal says %q, %v", e.AsSecond, e.NotSecond)
	}
	if may := r.needsOfWeb().Conversation.Two.Advising("codex"); may.Possible || may.Text == "" {
		t.Fatalf("the page offers it: %+v", may)
	}
	d.advice.Store(&engines.Advice{Can: true})
	p := visit(t, r)
	p.until("no sentence", says(""))
	if e := inTerminal(); e.AsSecond != "" || e.NotSecond {
		t.Fatalf("the terminal says %q, %v", e.AsSecond, e.NotSecond)
	}
	d.advice.Store(&engines.Advice{Line: "It cannot only read."})
	if e := inTerminal(); e.AsSecond == "" || !e.NotSecond {
		t.Fatalf("the terminal offers it: %q, %v", e.AsSecond, e.NotSecond)
	}
}

// A step that Marshal refused is declined and not failed, in both windows.
// pastOf is the only conversation as the terminal opens it, once its last reply is saved. The
// page can show the end of a reply a moment before that.
func pastOf(t *testing.T, r *root) (past []terminal.Past, err error) {
	t.Helper()
	c, _ := r.conversation.Conversations()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		past, err = r.needsOfTerminal(nil).OpenConversation(t.Context(), c[0].ID)
		if err != nil || len(past) > 0 && !past[len(past)-1].Running {
			break
		}
	}
	return past, err
}

func TestRefusedStepIsDeclined(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "codex may not")
	_, turn := p.both("both replies", 1)
	if turn.Second == nil || !slices.ContainsFunc(turn.Second.Blocks, func(b shownBlock) bool { return b.Kind == "tool_use" && b.State == "declined" }) {
		t.Fatalf("not declined on the page: %+v", turn.Second)
	}
	past, err := pastOf(t, r)
	if err != nil || len(past) != 3 || !slices.ContainsFunc(past[2].Pieces, func(x terminal.PastPiece) bool {
		return x.Activity != nil && x.Activity.State == terminal.ActivityRefused
	}) {
		t.Fatalf("not declined in the terminal: %+v %v", past, err)
	}
}

// Marshal was killed when only the second was still writing: its message can be sent again,
// and only to it.
func TestOnlyTheSecondIsAskedAgain(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	killed, _ := beginDuo(t, folder, state)
	defer killed.close()
	p, f := startPage(t, killed)
	f = p.addSecond(f)
	p.say(f, "codex waits")
	p.until("the end of the lead", func(f frame) bool {
		all := drawn(f).Thread.Turns
		return len(all) == 1 && all[0].State == "complete" && all[0].Second != nil && all[0].Second.text() != ""
	})
	// What came is saved a moment later. The copy is taken when the end of the lead and the
	// beginning of the second stand on the disk.
	saved := func() bool {
		all, err := killed.needsOfConversation().Store.List("turn")
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(all, func(c conversation.Record) bool {
			var t conversation.Turn
			_ = json.Unmarshal(c.Data, &t)
			return !t.CutOff && t.State == conversation.TurnFinished && t.SecondReply != nil && t.SecondReply.CutOff && len(t.SecondReply.Reply) > 0
		})
	}
	for end := time.Now().Add(10 * time.Second); !saved(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the replies were never saved")
		}
	}
	left := t.TempDir()
	if err := os.CopyFS(left, os.DirFS(state)); err != nil {
		t.Fatal(err)
	}

	r, d := beginDuo(t, folder, left)
	defer r.close()
	p, f = startPage(t, r)
	id := p.conversation(f, "sessions", "").Sessions[0].ID
	p.conversation(f, "resume", id)
	f = p.until("the offer", rawHas(`"onlySecond":true`))
	past, err := r.needsOfTerminal(nil).OpenConversation(t.Context(), id)
	if err != nil || len(past) != 3 || past[1].CutOff || !past[2].CutOff {
		t.Fatalf("not only the second is cut off in the terminal: %+v %v", past, err)
	}
	p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "send-again", "message": past[0].Turn, "request": "again"})
	p.until("the second at work", func(frame) bool { return d.count("codex") == 1 })
	if n := d.count("claude"); n != 0 {
		t.Fatalf("the lead was asked %d times", n)
	}
	for _, s := range d.sessions("codex") {
		s.stop <- struct{}{}
	}
}

// "Documentation" is a page of this Marshal: it is served here and leads nowhere else.
func TestDocumentationIsServedHere(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	menu, guide := p.get("/app.js"), p.get("/console-guide.js")
	if !strings.Contains(menu, `"Documentation", function () { goSection("guide"); }`) || !strings.Contains(p.get("/console-nav.js"), `id: "guide", name: "Documentation"`) {
		t.Fatal("the menu does not open it")
	}
	if !strings.Contains(guide, "What each part of this window is for.") {
		t.Fatalf("not the page: %.200s", guide)
	}
	for name, text := range map[string]string{"the menu": menu, "the page": guide, "the frame": p.get("/")} {
		for _, no := range []string{"https://", "http://", "curl ", "/marshal "} {
			if at := strings.Index(text, no); at >= 0 {
				t.Errorf("%s has %q", name, text[at:min(len(text), at+80)])
			}
		}
	}
}
