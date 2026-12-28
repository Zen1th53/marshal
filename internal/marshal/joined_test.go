package marshal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// What two branches do together, seen from the windows. Only the engines are played.

// taking lets words into a reply that runs.
type taking struct {
	*duo
	added chan string
}

func (e *taking) Add(_ context.Context, _ engines.Session, m engines.Message) *engines.Failure {
	e.added <- m.Text
	return nil
}

func (e *taking) Chosen(s engines.Session) (model, effort string) {
	o := e.of(s).order
	return o.Model, o.Effort
}

// Nobody has chosen a permission mode, as most users never do. "Send now" adds the words to the
// reply that runs, in both windows. An old press on Stop leaves the reply of now alone.
func TestSendNowWithoutAChosenMode(t *testing.T) {
	alone(t)
	e := &taking{duo: &duo{playedEngine: &playedEngine{Head: engines.New()}}, added: make(chan string, 9)}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	runs := func(turns int) func(frame) bool {
		return func(f frame) bool {
			return len(f.Thread.Turns) == turns && f.Thread.Turns[turns-1].State == "streaming" && len(e.sessions("claude")) == 1 && e.count("claude") == turns
		}
	}
	p.say(p.shows("the page", func(f frame) bool { return f.Act.Tokens["say"] != "" }), "First wait")
	f := p.shows("the reply that runs", runs(1))
	list, err := r.conversation.Conversations()
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	id, first := list[0].ID, f.Thread.Turns[0].ID
	for _, from := range []string{"page", "terminal"} {
		p.say(p.last, "From the "+from)
		f = p.until("the waiting message", func(f frame) bool { return len(waitsShown(f)) == 1 })
		waits := waitsShown(f)[0]
		if from == "page" {
			got := p.ask("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "send-now", "message": waits.ID, "revision": waits.Revision, "request": "now"})
			if got["status"] != "done" {
				t.Fatalf("%v", got)
			}
		} else if err := r.needsOfTerminal(nil).Queue.SendNow(t.Context(), id, waits.ID); err != nil {
			t.Fatal(err)
		}
		if text := next(t, e.added); !strings.HasSuffix(text, "From the "+from) {
			t.Fatalf("added %q", text)
		}
		p.shows("that nothing waits", func(f frame) bool { return len(waitsShown(f)) == 0 })
	}
	if n := e.count("claude"); n != 1 {
		t.Fatalf("%d messages instead of one reply", n)
	}
	stop := func(turn string) map[string]any {
		return p.ask("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "stop", "turn": turn, "request": fmt.Sprint("stop", presses.Add(1))})
	}
	if got := stop(first); got["status"] != "done" {
		t.Fatalf("not stopped: %v", got)
	}
	f = p.shows("the end of the first", func(f frame) bool { return strings.Contains(f.raw, `"run":"ready"`) && f.Act.Tokens["say"] != "" })
	p.say(f, "Second wait")
	p.shows("the second reply", runs(2))
	c, err := r.conversation.Open(id)
	if err != nil || len(c.Turns) != 2 {
		t.Fatalf("%+v %v", c.Turns, err)
	}
	if err := r.needsOfWeb().Conversation.StopTurn(id, c.Turns[0].ID); err == nil || err.Error() != "The reply has already ended." {
		t.Fatalf("an old Stop: %v", err)
	}
	if got := stop(first); got["status"] == "done" {
		t.Fatal("an old Stop on the page")
	}
	if c, _ = r.conversation.Open(id); c.Turns[1].State != conversation.TurnRunning {
		t.Fatalf("the reply of now was stopped: %+v", c.Turns[1])
	}
	if got := stop(p.last.Thread.Turns[1].ID); got["status"] != "done" {
		t.Fatalf("not stopped: %v", got)
	}
}

// The user's own changes are put aside also when one of the files was removed with git rm.
func TestRemovedFileIsPutAside(t *testing.T) {
	for _, where := range []string{"page", "terminal"} {
		t.Run(where, func(t *testing.T) {
			w := beginInTheWay(t, sevenLines)
			defer w.r.close()
			w.o.run("rm", "-q", "-f", "list.txt")
			w.p.do("work", "reload", map[string]any{})
			w.offers(true)
			on := w.stands()
			if where == "page" {
				if status, text := w.press("settle", true); status != "done" {
					t.Fatalf("refused: %q", text)
				}
			} else if d, said, err := w.window.Work.AcceptPast(t.Context(), w.run, on.Decision, "", on.MyFiles, true); err != nil || d.Into != "main" {
				t.Fatalf("refused: %+v %q %v", d, said, err)
			}
			if w.file("list.txt") != workOfIt || w.file("other.txt") != "also mine\n" {
				t.Errorf("the folder has %q and %q", w.file("list.txt"), w.file("other.txt"))
			}
			aside := strings.Fields(w.o.says("for-each-ref", "--format=%(refname)", "refs/heads/put-aside-*"))
			if len(aside) != 1 || w.o.says("ls-tree", "--name-only", aside[0], "list.txt") != "" {
				t.Errorf("the removal is not kept: %v", aside)
			}
		})
	}
}

// An engine that asks for related files gets the links of the code, and none from words in a
// comment.
func TestRelatedFilesAreExact(t *testing.T) {
	w := plant(t, map[string]string{
		"web/start.ts":   "// import './noise.js'\nconst text = \"import './noise.js'\"\nimport { shop } from './shop.js'\n",
		"web/shop.ts":    "export const shop = 1\n",
		"web/noise.ts":   "export const noise = 1\n",
		"tools/run.py":   "# from tools import noise\nfrom tools.parts import wheel\n",
		"tools/parts.py": "wheel = 1\n",
		"tools/noise.py": "noise = 1\n",
	})
	w.say("Hello")
	w.p.until("the reply", ended(1))
	for file, want := range map[string][2]string{
		"web/start.ts": {"web/shop.ts", "imported by it"}, "web/shop.ts": {"web/start.ts", "imports it"},
		"tools/run.py": {"tools/parts.py", "imported by it"}, "tools/parts.py": {"tools/run.py", "imports it"},
	} {
		got := w.askTools("marshal-lookup", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"related_files","arguments":{"path":"`+file+`"}}}`)
		var linked []string
		for _, line := range strings.Split(strings.ReplaceAll(got, `\n`, "\n"), "\n") {
			if strings.Contains(line, "  file import") {
				linked = append(linked, line)
			}
		}
		if len(linked) != 1 || !strings.Contains(linked[0], want[0]) || !strings.Contains(linked[0], want[1]) {
			t.Errorf("%s: %q in %s", file, linked, got)
		}
	}
}

// Marshal is taken off the computer with one click and one confirmation, in both windows. It is
// refused while anything runs or another Marshal is open. When it fails Marshal goes on, and
// after it Marshal ends.
func TestMarshalIsRemoved(t *testing.T) {
	for _, from := range []string{"page", "terminal"} {
		t.Run(from, func(t *testing.T) {
			state := t.TempDir()
			starts := living(t, t.TempDir(), state)
			r := next(t, starts)
			var asked atomic.Int32
			var fails atomic.Bool
			traces := func() int {
				all, _ := filepath.Glob(filepath.Join(r.place, "reports", "crash-*.trace"))
				return len(all)
			}
			r.remove = func() error { // the real one would look at the program of this test
				asked.Add(1)
				if traces() != 0 {
					return errors.New("The record of a crash is still being written.")
				}
				if fails.Load() {
					return errors.New("Marshal could not remove the installed program.")
				}
				return nil
			}
			p, _ := startPage(t, r)
			remove := func(confirmed bool) (refused string) {
				if from == "terminal" {
					if err := r.needsOfTerminal(nil).Install.Uninstall(); err != nil {
						return err.Error()
					}
					return ""
				}
				got := p.ask("/api/do", map[string]any{"section": "install", "action": "uninstall", "confirmed": confirmed})
				if got["status"] == "done" {
					return ""
				}
				return fmt.Sprint(got["text"])
			}
			if from == "page" {
				p.shows("the button", rawHas(`"uninstall":true`))
				if remove(false) == "" || asked.Load() != 0 {
					t.Fatal("removed without the confirmation")
				}
			}
			if traces() != 1 {
				t.Fatalf("%d records of a crash", traces())
			}
			_ = r.gate.enter()
			if why := remove(true); why == "" || asked.Load() != 0 {
				t.Fatalf("removed under running work: %q", why)
			}
			r.gate.leave()

			beside, err := r.project.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			there, err := beside.Enter()
			if err != nil {
				t.Fatal(err)
			}
			if why := remove(true); !strings.Contains(why, "Marshal is open in ") || asked.Load() != 0 {
				t.Fatalf("removed under another Marshal: %q", why)
			}
			there.Leave()

			fails.Store(true)
			if why := remove(true); why != "Marshal could not remove the installed program." || traces() != 1 {
				t.Fatalf("%q, and %d records of a crash", why, traces())
			}
			fails.Store(false)
			if why := remove(true); why != "" {
				t.Fatal(why)
			}
			p.until("that Marshal is closed", rawHas(`"closing":true`, `"removed":true`))
			select {
			case <-r.life.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("it goes on")
			}
			if n := asked.Load(); n != 2 {
				t.Errorf("removed %d times", n)
			}
			if _, err := os.Stat(state); err != nil {
				t.Error(err)
			}
		})
	}
}

// While Marshal is being removed neither window takes an order, however it is given, and both say
// so. When the removal fails, the same orders are taken.
func TestNoOrderDuringARemoval(t *testing.T) {
	for _, from := range []string{"page", "terminal"} {
		t.Run(from, func(t *testing.T) {
			starts := living(t, t.TempDir(), t.TempDir())
			r := next(t, starts)
			begun, result := make(chan struct{}), make(chan error)
			r.remove = func() error { begun <- struct{}{}; return <-result }
			p, f := startPage(t, r)
			p.say(f, "Before it")
			f = p.until("the reply", complete)
			soonTrue(t, "that nothing runs", func() bool { return !r.atWork() })
			c, err := r.conversation.Conversations()
			if err != nil || len(c) != 1 {
				t.Fatalf("%+v %v", c, err)
			}
			id, window := c[0].ID, r.needsOfTerminal(nil)
			signals := window.Changed(t.Context())
			removed := make(chan string, 1)
			remove := func() {
				if from == "page" {
					press := func() map[string]any {
						return p.ask("/api/do", map[string]any{"section": "install", "action": "uninstall", "confirmed": true})
					}
					got := press()
					// The page hears a moment after Marshal itself that a reply has ended. Until then it says so.
					for end := time.Now().Add(10 * time.Second); got["text"] == "Wait for the work to finish before removing Marshal." && time.Now().Before(end); got = press() {
						time.Sleep(5 * time.Millisecond)
					}
					removed <- fmt.Sprint(got["status"])
				} else if err := window.Install.Uninstall(); err != nil {
					removed <- "refused"
				} else {
					removed <- "done"
				}
			}
			send := func(text string) (last terminal.Event) {
				for last = range window.Send(t.Context(), terminal.Message{Conversation: id, Text: text}) {
				}
				return last
			}
			const why = "Marshal is being removed."
			go remove()
			next(t, begun)
			next(t, signals)
			if !window.Removing() {
				t.Fatal("the terminal is not told")
			}
			p.until("that the page says it", rawHas(`"removing":"`+why+`"`))
			if got := p.ask("/api/act", map[string]any{"action": "say", "text": "Meanwhile", "card": f.Act.Card, "token": f.Act.Tokens["say"]}); got["status"] != "refused" || got["text"] != why {
				t.Errorf("the page took a message: %v", got)
			}
			if got := p.ask("/api/do", map[string]any{"section": "work", "action": "plan", "text": "Meanwhile"}); got["status"] != "refused" || got["text"] != why {
				t.Errorf("the page took work: %v", got)
			}
			if last := send("Meanwhile"); last.Kind != terminal.Failed || !strings.HasPrefix(last.Text, why) {
				t.Errorf("the terminal took a message: %+v", last)
			}
			for what, err := range map[string]error{
				"a waiting message": window.Queue.Add(t.Context(), terminal.Message{Conversation: id, Text: "Meanwhile"}),
				"Send now":          window.Queue.SendNow(t.Context(), id, "any"),
				"Go on":             window.Queue.GoOn(t.Context(), id),
				"Send again":        window.SendAgain(t.Context(), id, "any"),
				"another removal":   window.Install.Uninstall(),
				"another folder":    window.Install.OpenFolder(t.Context(), t.TempDir()),
				"another branch":    window.Work.Bring(t.Context(), "any"),
				"a new tree":        window.Tree.Start(t.Context(), 0),
				"a new branch":      window.Tree.Grow(t.Context(), "orders", "Take orders"),
			} {
				if err == nil || !strings.HasPrefix(err.Error(), why) {
					t.Errorf("%s: %v", what, err)
				}
			}
			var last terminal.Event
			for last = range window.Work.Plan(t.Context(), "Meanwhile", nil, terminal.Choice{}) {
			}
			if last.Kind != terminal.Failed || !strings.HasPrefix(last.Text, why) {
				t.Errorf("the terminal took work: %+v", last)
			}
			for line := range window.Install.InstallUpdate(t.Context(), "v9.9.9") { // it would bring the program back
				if !line.Failed || !strings.HasPrefix(line.Line, why) {
					t.Errorf("an update: %+v", line)
				}
			}
			if now, err := r.conversation.Open(id); err != nil || len(now.Turns) != 1 || now.Summary.Waiting != 0 {
				t.Errorf("something was kept of it: %+v %v", now, err)
			}

			result <- errors.New("Marshal could not remove the installed program.")
			if got := next(t, removed); got != "refused" {
				t.Fatalf("it says %q", got)
			}
			next(t, signals)
			if window.Removing() {
				t.Fatal("the terminal still waits for a removal")
			}
			p.until("the page without it", func(f frame) bool { return !rawHas(`"removing":`)(f) })
			if last := send("After it"); last.Kind != terminal.Finished {
				t.Fatalf("the terminal: %+v", last)
			}
			f = p.until("a page that takes messages", func(f frame) bool { return f.Act.Tokens["say"] != "" && strings.Contains(f.raw, `"run":"ready"`) })
			p.say(f, "And on the page")
			soonTrue(t, "its reply", func() bool {
				now, _ := r.conversation.Open(id)
				return len(now.Turns) == 3 && now.Turns[2].State == conversation.TurnFinished && !r.atWork()
			})

			go remove()
			next(t, begun)
			result <- nil
			if got := next(t, removed); got != "done" {
				t.Fatalf("it says %q", got)
			}
			p.until("why the page ends", rawHas(`"closing":true`, `"removed":true`))
			if last := send("Too late"); last.Kind != terminal.Failed {
				t.Fatalf("taken after the removal: %+v", last)
			}
		})
	}
}

// A reply that began by itself, because its message had waited, holds the removal back too,
// from its first moment on.
func TestWaitingMessageHoldsTheRemovalBack(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	r.remove = func() error { return errors.New("removed under a reply") }
	p, f := startPage(t, r)
	p.say(f, "Begin")
	p.until("the reply", complete)
	c, _ := r.conversation.Conversations()
	window := r.needsOfTerminal(nil)
	for range 20 {
		soonTrue(t, "that nothing runs", func() bool { return !r.atWork() && !r.replies() })
		if err := window.Queue.Add(t.Context(), terminal.Message{Conversation: c[0].ID, Text: "Now wait"}); err != nil {
			t.Fatal(err)
		}
		if err := window.Install.Uninstall(); err != errStillRuns {
			t.Fatalf("it says %v", err)
		}
		soonTrue(t, "its Stop", func() bool {
			now, err := r.conversation.Open(c[0].ID)
			return err == nil && window.StopReply(t.Context(), c[0].ID, now.Turns[len(now.Turns)-1].ID) == nil
		})
	}
}

// A program with another name was not put there by the installer. Both windows say so in one
// sentence, nothing is removed, and Marshal goes on. This is the real remover: the program of the
// tests has such a name.
func TestOtherProgramIsNotRemoved(t *testing.T) {
	program, err := os.Executable()
	if err != nil || filepath.Base(program) == "marshal" {
		t.Skip("only for a program with another name")
	}
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	const why = "Marshal did not install this program file. Delete it by hand."
	if got := p.ask("/api/do", map[string]any{"section": "install", "action": "uninstall", "confirmed": true}); got["status"] != "refused" || got["text"] != why {
		t.Errorf("the page says %v", got)
	}
	if err := r.needsOfTerminal(nil).Install.Uninstall(); err == nil || err.Error() != why {
		t.Errorf("the terminal says %v", err)
	}
	if _, err := os.Stat(program); err != nil {
		t.Fatal(err)
	}
	p.say(p.shows("the page", func(f frame) bool { return f.Act.Tokens["say"] != "" }), "Still here")
	p.until("the reply", complete)
}
