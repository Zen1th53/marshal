package marshal

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work"
)

// The end of Marshal, as the page asks for it.

func (p *page) window(action string) map[string]any {
	p.t.Helper()
	return p.ask("/api/do", map[string]any{"section": "window", "action": action})
}

// With nothing at work one press on the page ends the program.
func TestPageClosesMarshal(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	g, r, over := inTerminal(t, folder, state)
	g.sees("Ready")
	p := visit(t, r)
	p.until("the button", rawHas(`"canClose":true`))
	if got := p.window("close"); got["status"] != "done" || got["confirm"] != nil {
		t.Fatalf("not closed at once: %v", got)
	}
	if err := next(t, over); err != nil {
		t.Fatal(err)
	}
}

// While a worker runs the page asks first and nothing ends. The second press stops the work as
// Quit in the terminal window does: the next start says that Marshal was closed.
func TestPageAsksBeforeItStopsWork(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	g, r, over := inTerminal(t, folder, state)
	g.sees("Ready")
	p := visit(t, r)
	p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	p.do("work", "build", map[string]any{"text": "A long story"})
	g.sees("1 at work")
	if got := p.window("close"); got["confirm"] != true {
		t.Fatalf("not asked: %v", got)
	}
	time.Sleep(500 * time.Millisecond) // longer than the page's answer has
	if len(r.work.Jobs()) != 1 || r.life.Err() != nil {
		t.Fatal("the work did not go on")
	}
	if got := p.window("stopAndClose"); got["status"] != "done" {
		t.Fatalf("not closed: %v", got)
	}
	if err := next(t, over); err != nil {
		t.Fatal(err)
	}
	again, p := playedIn(t, filepath.Join(t.TempDir(), "walk.play"), folder, state)
	defer again.close()
	all, err := again.work.Runs()
	if err != nil || len(all) != 1 || all[0].State != work.RunStopped || !all[0].Closed {
		t.Fatalf("not told truly: %+v %v", all, err)
	}
	p.until("what was stopped", rawHas("Marshal was closed before its worker was done."))
}

// Only the first of two requests for the next start is taken, also while Marshal still
// answers it, and a window that closes Marshal then does not undo it.
func TestOnlyOneNextStart(t *testing.T) {
	starts := living(t, t.TempDir(), t.TempDir())
	r := next(t, starts)
	p, _ := startPage(t, r)
	p.do("copies", "save", map[string]any{})
	all, _, err := r.opened.Copies()
	if err != nil || len(all) != 1 {
		t.Fatalf("not one copy: %+v %v", all, err)
	}
	p.do("copies", "restore", map[string]any{"id": all[0].ID})
	time.Sleep(50 * time.Millisecond) // the first one was taken in, and it does not end yet
	if err := r.startAgain(after{copy: all[0].ID}); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("the second one: %v", err)
	}
	r.leave()
	next(t, starts)
}

// Marshal does not end in the middle of a merge, says that it is at work, and begins no other
// one while it closes.
func TestClosingWaitsForAMerge(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	p, _ := startPage(t, r)
	begun, may := make(chan struct{}), make(chan struct{})
	merged := false
	go func() {
		_, _ = delivers(r, func() (string, error) {
			close(begun)
			<-may
			merged = true
			return "", nil
		})
	}()
	next(t, begun)
	if got := p.window("close"); got["confirm"] != true || !r.needsOfTerminal(nil).Busy() {
		t.Fatalf("it is not at work: %v", got)
	}
	over := make(chan struct{})
	go func() {
		defer close(over)
		r.close()
	}()
	soonTrue(t, "the refusal of another one", func() bool {
		_, err := r.decline(t.Context(), &r.onGlass, "none")
		return err != nil && strings.Contains(err.Error(), "being closed")
	})
	select {
	case <-over:
		t.Fatal("it did not wait")
	case <-time.After(100 * time.Millisecond):
	}
	close(may)
	next(t, over)
	if !merged {
		t.Error("closed before the end of the merge")
	}
}
