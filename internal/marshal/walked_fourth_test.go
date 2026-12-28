package marshal

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/web"
)

// What users met in the walks after those of walked_again_test.go. Only the engine is played, and
// where it is said, the compiler.

// inTerminal closes Marshal and opens the same project in the terminal window, as it is painted.
func (w *wood) inTerminal() *glass {
	w.Helper()
	w.r.close()
	w.Chdir(w.folder)
	w.Setenv("MARSHAL_WEB_OPEN", "0")
	g := lookThrough(w.T)
	opened, left := make(chan *root, 1), make(chan error, 1)
	ctx, stop := context.WithCancel(context.Background())
	go func() {
		defer close(left)
		left <- program{state: w.state, heads: func() *heads {
			h, e := newHeads(), engines.New()
			e.StartWith(serveHere)
			h.engines = e
			return h
		}, show: func(ctx context.Context, r *root, again bool) error {
			opened <- r
			return r.show(ctx, again, io.Discard)
		}}.run(ctx)
	}()
	w.Cleanup(func() {
		stop()
		for range left {
		}
	})
	w.r = next(w.T, opened)
	return g
}

// The connection does not build, and the project had breaks of the tree before. The terminal says
// that it does not build where the user decides: on the card and on the page of the work.
func TestTheTerminalPaintsWhatAConnectionBroke(t *testing.T) {
	w, _ := connectedAndBroken(t)
	g := w.inTerminal()
	g.sees("[ Show all ]")
	if _, _, is := g.find("does not build with this connection"); !is {
		t.Errorf("not on the card:\n%s", g.shown())
	}
	g.click("[ A result waits for you ]")
	g.sees("[ Merge it into main ]")
	if _, _, is := g.find("does not build with this connection"); !is {
		t.Errorf("not on the page of the work:\n%s", g.shown())
	}
}

// "Start this tree" makes the repository and then its first commit. Marshal asks Git several
// questions to know whether a worker can start, and here the commit comes in the middle of them.
// The page notices the commit by itself.
func TestTasksKnowTheFirstCommitOfTheTree(t *testing.T) {
	w := plant(t, nil)
	w.playing("when: start\n  call: marshal-work work_build\n    head: accounts\n    order: Keep customers by their name\n  say: A worker keeps the customers now.\n", "when: start\n  wait: 30s\n  say: I begin.\n")
	w.say("Make a small shop")
	s := w.tree("the plan", waitsForClick)
	marks, git := t.TempDir(), filepath.Join(os.Getenv("PATH"), "git")
	if err := os.Remove(git); err != nil {
		t.Fatal(err)
	}
	// The page looks whether something is new, and then reads it. The commit waits until it has heard
	// for the second time that there is none, and the page's next question waits for the commit.
	slow := `#!/bin/sh
real='` + w.git + `' marks='` + marks + `'
there() { "$real" rev-parse --verify --quiet 'HEAD^{commit}' >/dev/null 2>&1; }
till() { n=0; while ! "$@" && [ $n -lt 200 ]; do n=$((n+1)); /bin/sleep 0.05; done; }
case "$*" in
*'HEAD^{commit}') "$real" "$@"; code=$?; [ $code = 0 ] || [ ! -d .git ] || [ ! -e "$marks/once" ] || : > "$marks/none"; [ $code = 0 ] || [ ! -d .git ] || : > "$marks/once"; exit $code;;
*--is-inside-work-tree) if [ -e "$marks/none" ]; then : > "$marks/between"; till there; fi;;
*' commit '*) till [ -e "$marks/between" ];;
esac
exec "$real" "$@"
`
	if err := os.WriteFile(git, []byte(slow), 0o700); err != nil {
		t.Fatal(err)
	}
	w.click(s, "start", nil)
	w.tree("the tree", func(s web.TreeState) bool { return s.CanGrow && s.Plan == nil })
	w.says("rev-parse", "HEAD")
	if _, err := os.Stat(filepath.Join(marks, "between")); err != nil {
		t.Fatal("the commit did not come between the questions: ", err)
	}
	ready := func(f frame) bool {
		return hasFunctions(f) && !strings.Contains(f.raw, "has no commit yet") && !strings.Contains(f.raw, "has no Git repository")
	}
	visit(t, w.r).shows("that a worker can start, on a page that is opened now", ready)
	w.p.shows("the same on the open page", ready)
}
