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
			return len(f.Thread.Turns) == turns && f.Thread.Turns[turns-1].State != "complete" && len(e.sessions("claude")) == 1 && e.count("claude") == turns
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
			r.underWay.Add(1)
			if why := remove(true); why == "" || asked.Load() != 0 {
				t.Fatalf("removed under running work: %q", why)
			}
			r.underWay.Add(-1)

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
			p.until("that Marshal is closed", rawHas(`"closing":true`))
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
