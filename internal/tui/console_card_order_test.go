//go:build linux

package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestConsoleCardOrder(t *testing.T) {
	w := consoleStatusWorkspace(t)
	w.v2m.running = true
	w.openNext(model.RunHead{ID: "done"})
	a := consoleAttention{w: w}
	if !strings.Contains(attentionPaint(&a, false), "What next?") {
		t.Fatal("missing initial offer")
	}
	w.permissions.inbox = []permission.Request{{Kind: "marshal-tool", Object: "Write note", Who: "Marshal"}}
	if s := attentionPaint(&a, false); !strings.Contains(s, "Allow marshal-tool") || !strings.Contains(s, "2 wait for you") {
		t.Error(s)
	}
	if b := w.webBoardFrame(); b.Decision == nil || b.Decision.Kind != decisionInbox {
		t.Errorf("Web decision %v", b.Decision)
	}
	for _, kind := range []string{decisionNext, decisionOldWorkers, decisionImportedMemories, decisionFinished, decisionLimitLow} {
		for _, block := range []string{decisionInbox, decisionAsk, decisionWorkerLimit} {
			if decisionUrgency(kind, false, false) <= decisionUrgency(block, false, false) {
				t.Errorf("%s before %s", kind, block)
			}
		}
	}
}

func TestConsoleCardOwnerMessage(t *testing.T) {
	w := consoleStatusWorkspace(t)
	w.openNext(model.RunHead{ID: "done"})
	w.noteNativeTurn("notice", false, "notice")
	if w.currentNext() == nil {
		t.Fatal("notice dismissed offer")
	}
	w.noteNativeTurn("message", true, "write a file")
	if w.currentNext() != nil {
		t.Fatal("next still waits")
	}
}

func TestConsoleCardPager(t *testing.T) {
	w := consoleStatusWorkspace(t)
	w.v2m.running = true
	dvInbox(w, "one.example", "two.example")
	c := mountTestAttention(w)
	for _, mode := range []string{"manual", "auto"} {
		b := w.boardV2()
		b.Top.WorkMode = mode
		found := false
		for _, row := range w.consoleKeyRows(c, b) {
			if row.Text == "left/right" {
				found = true
			}
		}
		if !found {
			t.Error("missing arrows in " + mode)
		}
	}
	old := c.attention.dock.Target()
	h, ok := v2Hit(t, w, boardHitKind("console-next"), "")
	if !ok {
		t.Fatal("missing count click")
	}
	v2Click(t, w, h)
	if c.attention.dock.Target() == old || len(w.boardInbox()) != 2 {
		t.Fatal("count did not page safely")
	}
}

// The page gets the permission as its card, with its own row named and the
// other one still counted.
func TestConsoleCardOrderFrame(t *testing.T) {
	w := consoleStatusWorkspace(t)
	w.v2m.running = true
	w.openNext(model.RunHead{ID: "done"})
	w.permissions.inbox = []permission.Request{{Kind: "marshal-tool", Object: "Write note", Who: "Marshal"}}
	f := webboard.FromBoard(w.webBoardFrame())
	if f.Decision == nil || !strings.Contains(f.Decision.Title, "Allow marshal-tool Write note") {
		t.Fatalf("decision %+v", f.Decision)
	}
	a := f.Console.Attention
	if a == nil || a.Kind != "decision" || a.Remaining == nil || *a.Remaining != 1 || len(f.Inbox.Lines) != 2 {
		t.Fatalf("attention %+v, inbox %+v", a, f.Inbox)
	}
	i := slices.Index(f.Inbox.Open, f.Inbox.Selected)
	if f.Inbox.Selected == "" || i < 0 || !strings.Contains(f.Inbox.Lines[i], "Write note") {
		t.Fatalf("own row not named: %+v", f.Inbox)
	}
}

// A request that arrives while an answer is begun comes forward as soon as
// that answer is put away, and once only.
func TestConsoleCardComesForwardLater(t *testing.T) {
	w := consoleStatusWorkspace(t)
	w.v2m.running = true
	w.openNext(model.RunHead{ID: "done"})
	c := mountTestAttention(w)
	statusPress(t, w, "y")
	if !c.attention.dock.Answering() {
		t.Fatal("no answer begun")
	}
	w.permissions.inbox = []permission.Request{{Kind: "marshal-tool", Object: "Write note", Who: "Marshal"}}
	paint := func() string {
		return StripANSI(strings.Join(w.paintHome(boardVisual{theme: w.theme}, 80, 24), "\n"))
	}
	if s := paint(); !strings.Contains(s, "What next?") || !strings.Contains(s, "2 wait for you") {
		t.Fatal(s)
	}
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEsc})
	if s := paint(); !strings.Contains(s, "Allow marshal-tool") {
		t.Fatal(s)
	}
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyRight})
	paint()
	if s := paint(); !strings.Contains(s, "What next?") {
		t.Fatal("the owner's own step was taken back\n" + s)
	}
}

// One click answers, but not on a card that has only just come.
func TestConsoleCardClickAnswers(t *testing.T) {
	w := consoleStatusWorkspace(t)
	w.v2m.running = true
	req := permission.Request{Kind: "marshal-tool", Object: "Write note", Who: "Marshal"}
	w.permissions.inbox = []permission.Request{req}
	c := mountTestAttention(w)
	h, ok := v2Hit(t, w, hitConsoleAnswer, "")
	if !ok || h.action != 'y' {
		t.Fatalf("no answer to click: %+v", h)
	}
	w.composer.SetText("a draft")
	click := func(at time.Time) {
		w.handleBoardMouse(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: h.row + 1, MouseColumn: h.x0 + 1, At: at})
	}
	click(c.attention.drawnAt.Add(handCardSettles / 2))
	if len(w.boardInbox()) != 1 {
		t.Fatal("a new card took the click")
	}
	click(c.attention.drawnAt.Add(handCardSettles))
	if len(w.boardInbox()) != 0 || w.composer.Text() != "a draft" {
		t.Fatalf("still waits: %+v, draft %q", w.boardInbox(), w.composer.Text())
	}
}

// The status line, the sign on the card and the page name the same number.
func TestConsoleCardCountsAgree(t *testing.T) {
	w := consoleStatusWorkspace(t)
	w.v2m.running = true
	s := w.v2CardState()
	s.mu.Lock()
	s.state.finished = &finishedCard{runID: "done", title: "The note is done", summary: "1 task delivered to main."}
	s.mu.Unlock()
	c := mountTestAttention(w)
	last := func() string { return StripANSI(w.paintHome(boardVisual{theme: w.theme}, 120, 24)[23]) }
	if line := last(); c.attention.dock.Pager() != "" || !strings.Contains(line, " 1 waits ") {
		t.Fatalf("one card, %q", line)
	}
	w.permissions.inbox = []permission.Request{{Kind: "marshal-tool", Object: "Write note", Who: "Marshal"}}
	if line := last(); !strings.HasPrefix(c.attention.dock.Pager(), "2 wait for you") || !strings.Contains(line, " 2 waits ") {
		t.Fatalf("%q, %q", c.attention.dock.Pager(), line)
	}
	f := webboard.FromBoard(w.webBoardFrame())
	if a := f.Console.Attention; a == nil || a.Remaining == nil || *a.Remaining != 1 || !slices.Equal(f.Inbox.Beside, []string{"The note is done"}) {
		t.Fatalf("page %+v, %+v", a, f.Inbox)
	}
}

// The line that it is the owner's turn in Manual hides no waiting card.
func TestConsoleCardStaysBesideYourTurn(t *testing.T) {
	w := consoleSnapshotWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	w.manualModeSeen.Store(true)
	w.crashAsk.records = []bugreport.FailureRecord{{ID: "failure"}}
	step := flowIn{now: flowNow, goalGiven: true, goalText: "build a report"}
	w.applyManualFlow(&step)
	turn := flowWith(flowRun(marshal.Dispatching, 1, 0, 0), nil, nil)
	turn.manual, turn.manualTurn = true, &manualTurn{step: "build", task: "T01"}
	for name, in := range map[string]flowIn{"no run": step, "run": turn} {
		if len(ownerAsks(in)) == 0 {
			t.Fatalf("%s: no turn of the owner", name)
		}
		b := vm.Board{Now: in.now, Top: flowTop(in), Inbox: flowInbox(in)}
		w.collectV2CardsFrom(&b, in)
		if b.Decision == nil || b.Decision.Kind != decisionCrash {
			t.Errorf("%s: the card is hidden: %+v, line %q", name, b.Decision, b.NowLine.FromYou)
		}
	}
}
