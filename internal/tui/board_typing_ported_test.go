package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// typingWorkspace is a Board in Manual mode with a run that waits for the
// owner: nothing works, but the run is open.
func typingWorkspace(t *testing.T) *Workspace {
	t.Helper()
	w := quitTestWorkspace(t)
	p := demoStallPanel(marshal.Reviewing)
	p.run.Settings.WorkMode = marshal.WorkModeManual
	p.run.Tasks[0].State = marshal.HandedIn
	w.mu.Lock()
	w.state.Marshal = p
	w.mu.Unlock()
	return w
}

// boardSnapshot is what a key on the Board could change: the place it
// shows, the help, the quit question and an exit.
type boardSnapshot struct {
	place  boardPlace
	help   bool
	quit   quitAskKind
	exit   bool
	line   string
	stopAs bool
}

func snapshotBoard(w *Workspace) boardSnapshot {
	kind, _ := w.quitAsking()
	return boardSnapshot{
		place: w.boardPlaceNow(), help: w.boardHelp.Load(), quit: kind,
		exit: w.commandExitRequested(), line: w.composer.Text(), stopAs: w.stopAsk.Load(),
	}
}

// A sentence typed while the Board has the keys never acts on its letters:
// "qani natija?" used to quit Marshal on its q, "make the architecture"
// changed the Marshal on its m, a sentence starting with y did the From-you
// step, and "2 ta" opened a view on its 2 and the palette on its space.
// Typed text is dropped and the footer says how to write to the Marshal.
func TestBoardSentenceNeverActsOnItsLetters(t *testing.T) {
	for _, gap := range []time.Duration{0, 90 * time.Millisecond, 300 * time.Millisecond} {
		for _, text := range []string{"qani natija?", "make the architecture", "yaxshi, kutib turaman", "qalay, hammasi joyidami?", "2 ta vazifa qo'sh", "3 ta", "Make it so", "ready?", "bor", "dont", "in a bit", "1 2 3"} {
			t.Run(gap.String()+"/"+text, func(t *testing.T) {
				w := typingWorkspace(t)
				c := newTypingClock(t)
				c.advance(c.now.Add(5 * time.Second))
				before := snapshotBoard(w)
				if typeOnBoard(w, c, text, gap) {
					t.Fatalf("typing %q quit Marshal", text)
				}
				if got := snapshotBoard(w); got != before {
					t.Fatalf("typing %q changed the Board: %+v, was %+v", text, got, before)
				}
				if w.anyBodyView() || w.palette.IsOpen() || w.marshalPickerOpen() {
					t.Fatalf("typing %q opened a view, the palette or the Marshal picker", text)
				}
				if !strings.Contains(quitOutput(w)+quitAnswer(w), "Typing does nothing") {
					t.Fatalf("typing %q: footer %q", text, quitOutput(w))
				}
			})
		}
	}
}

// Every letter and digit that acts on the bare Board waits a moment: in a
// typed word (a second letter right behind it) it does nothing. j and k
// are navigation and move a list at once (TestNavigationKeysAreNotTyping);
// the others used to act on the first letter of a word: d opened the diff,
// a digit a view.
func TestEveryBoardLetterAndDigitWaitsInATypedWord(t *testing.T) {
	var keys []rune
	for r := 'a'; r <= 'z'; r++ {
		// s opens the line to the Marshal (TestBoardSentenceStartingWithSKeepsItsS).
		if !navigationKey(r) && r != 's' {
			keys = append(keys, r, unicode.ToUpper(r))
		}
	}
	for r := '0'; r <= '9'; r++ {
		keys = append(keys, r)
	}
	for _, gap := range []time.Duration{0, 90 * time.Millisecond, 300 * time.Millisecond} {
		for _, r := range keys {
			next := 'u'
			if r == 'u' {
				next = 'e'
			}
			for _, open := range []bool{false, true} {
				name := gap.String() + "/" + string(r) + string(next)
				if open {
					name += "/run open"
				}
				t.Run(name, func(t *testing.T) {
					w := quitTestWorkspace(t)
					if open {
						w = typingWorkspace(t)
					}
					c := newTypingClock(t)
					c.advance(c.now.Add(5 * time.Second))
					before := snapshotBoard(w)
					if typeOnBoard(w, c, string(r)+string(next), gap) {
						t.Fatalf("%q then %q quit Marshal", r, next)
					}
					if got := snapshotBoard(w); got != before {
						t.Fatalf("%q then %q changed the Board: %+v, was %+v", r, next, got, before)
					}
				})
			}
		}
	}
}

// s opens the line to the Marshal at once; a sentence typed straight after
// it keeps its s there ("salom" used to land as "alom").
func TestBoardSentenceStartingWithSKeepsItsS(t *testing.T) {
	for _, text := range []string{"salom", "stop it"} {
		w := typingWorkspace(t)
		c := newTypingClock(t)
		c.advance(c.now.Add(5 * time.Second))
		if typeOnBoard(w, c, text, 90*time.Millisecond) {
			t.Fatalf("typing %q quit Marshal", text)
		}
		if got := w.composer.Text(); got != text {
			t.Fatalf("line to the Marshal holds %q, want %q", got, text)
		}
		if kind, _ := w.quitAsking(); kind != quitAskNone || w.stopAsk.Load() {
			t.Fatalf("typing %q asked to stop", text)
		}
	}
	// s pressed on its own, then a sentence a moment later: one s only.
	w := typingWorkspace(t)
	c := newTypingClock(t)
	c.advance(c.now.Add(5 * time.Second))
	typeOnBoard(w, c, "s", time.Second)
	typeOnBoard(w, c, "salom", 90*time.Millisecond)
	if got := w.composer.Text(); got != "salom" {
		t.Fatalf("line to the Marshal holds %q, want %q", got, "salom")
	}
}

func TestBoardLoneSOpensEmptyLine(t *testing.T) {
	w := typingWorkspace(t)
	c := newTypingClock(t)
	c.advance(c.now.Add(5 * time.Second))
	w.handleTerminalKey(context.Background(), KeyEvent{Type: KeyRune, Rune: 's', At: c.now})
	if !w.say.open.Load() || w.composer.Text() != "" {
		t.Fatalf("s should immediately open an empty line, got %q", w.composer.Text())
	}
	c.advance(c.now.Add(keySettle))
	// Even a burst belongs entirely to the new message after a pause.
	typeOnBoard(w, c, "salom", 0)
	if got := w.composer.Text(); got != "salom" {
		t.Fatalf("line after a deliberate s holds %q, want salom", got)
	}
}

// A single deliberate key still acts once its moment passes: q asks while
// a run is open, even one that only waits for the owner, and says so.
func TestBoardSingleLetterActsAfterItsMoment(t *testing.T) {
	w := typingWorkspace(t)
	c := newTypingClock(t)
	at := c.now.Add(5 * time.Second)
	c.advance(at)
	if w.handleTerminalKey(context.Background(), KeyEvent{Type: KeyRune, Rune: 'q', At: at}) {
		t.Fatal("q quit before its moment passed")
	}
	if kind, _ := w.quitAsking(); kind != quitAskNone {
		t.Fatal("q acted before its moment passed")
	}
	c.advance(at.Add(keySettle + time.Millisecond))
	kind, hold := w.quitAsking()
	if kind == quitAskNone || !hold.openRun || !strings.Contains(quitAskStatus(kind, hold), "The run is open") {
		t.Fatalf("q with an open run: question %v %+v, want it to ask", kind, hold)
	}
	if w.commandExitRequested() || w.composer.Text() != "" {
		t.Fatalf("a single q quit or typed %q", w.composer.Text())
	}
}

// Esc or Backspace right after a key that waits takes it back: nothing
// acts, the footer says so, and the Esc itself does nothing else.
func TestBoardWaitingKeyIsTakenBackByEsc(t *testing.T) {
	for _, key := range []KeyType{KeyEsc, KeyBackspace} {
		for _, r := range []rune{'q', 'y', 'm', '2'} {
			w := typingWorkspace(t)
			c := newTypingClock(t)
			at := c.now.Add(5 * time.Second)
			c.advance(at)
			before := snapshotBoard(w)
			ctx := context.Background()
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: r, At: at})
			c.advance(at.Add(100 * time.Millisecond))
			if w.handleTerminalKey(ctx, KeyEvent{Type: key, At: at.Add(100 * time.Millisecond)}) {
				t.Fatal("exited")
			}
			c.advance(at.Add(10 * time.Second))
			if got := snapshotBoard(w); got != before || quitOutput(w) != "Nothing was done." {
				t.Fatalf("%q then key %v: board %+v (was %+v), answer %q", r, key, got, before, quitOutput(w))
			}
		}
	}
}

// Letters typed into the open line to the Marshal are text: the Board's
// keys never see them.
func TestBoardTypingGuardLeavesOpenLinesAlone(t *testing.T) {
	w := typingWorkspace(t)
	w.openSay()
	c := newTypingClock(t)
	c.advance(c.now.Add(5 * time.Second))
	if typeOnBoard(w, c, "qs", 90*time.Millisecond) {
		t.Fatal("typing into the line quit")
	}
	if got := w.composer.Text(); got != "qs" {
		t.Fatalf("line holds %q, want %q", got, "qs")
	}
	if kind, _ := w.quitAsking(); kind != quitAskNone {
		t.Fatal("a q typed into the line opened the quit question")
	}
}

// The Board's Ctrl+X asks once; a second Ctrl+X stops all workers and any
// other key keeps them. One press used to stop every worker at once.
func TestBoardCtrlXAsksBeforeStoppingAllWorkers(t *testing.T) {
	w := quitTestWorkspace(t)
	ctx := context.Background()
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlX})
	if !w.stopAsk.Load() || quitOutput(w) != stopAskNote {
		t.Fatalf("first Ctrl+X: ask=%v answer=%q", w.stopAsk.Load(), quitOutput(w))
	}
	w.handleTerminalKey(ctx, runeKey('k'))
	if w.stopAsk.Load() || quitOutput(w) != "Still here. Nothing was stopped." {
		t.Fatalf("another key did not keep the workers: %q", quitOutput(w))
	}
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlX})
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlX})
	if w.stopAsk.Load() || quitOutput(w) == stopAskNote || quitOutput(w) == "Still here. Nothing was stopped." {
		t.Fatalf("the second Ctrl+X did not stop: ask=%v answer=%q", w.stopAsk.Load(), quitOutput(w))
	}
}

// The second Ctrl+X stops only as a deliberate press: not a repeat of a held
// key or a bounce right behind the first, not one read in the same burst,
// not one long after the question was asked or after another line replaced
// it in the footer, and not after a click.
func TestBoardCtrlXSecondPressMustBeDeliberate(t *testing.T) {
	stopped := func(w *Workspace) bool {
		out := quitOutput(w)
		return !w.stopAsk.Load() && out != stopAskNote && !strings.Contains(out, "nothing was stopped") && !strings.Contains(out, "Nothing was stopped")
	}
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		second func(w *Workspace, at time.Time)
		stops  bool
		asks   bool
	}{
		{"a repeat 30 ms later", func(w *Workspace, at time.Time) {
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlX, At: at.Add(30 * time.Millisecond)})
		}, false, false},
		{"in the same read", func(w *Workspace, at time.Time) {
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlX, At: at.Add(2 * time.Second), Burst: true})
		}, false, false},
		{"an hour later, after only mouse moves", func(w *Workspace, at time.Time) {
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyMouse, MouseButton: 35, At: at.Add(time.Minute)})
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlX, At: at.Add(time.Hour)})
		}, false, true},
		{"after another line took the footer", func(w *Workspace, at time.Time) {
			w.setOutput("A task finished.", false)
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlX, At: at.Add(2 * time.Second)})
		}, false, true},
		{"after a click", func(w *Workspace, at time.Time) {
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyMouse, MouseButton: 0, At: at.Add(time.Second)})
			if w.stopAsk.Load() {
				t.Fatal("a click left the stop question open")
			}
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlX, At: at.Add(2 * time.Second)})
		}, false, true},
		{"a moment later", func(w *Workspace, at time.Time) {
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlX, At: at.Add(1500 * time.Millisecond)})
		}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := quitTestWorkspace(t)
			at := time.Now()
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlX, At: at})
			if !w.stopAsk.Load() || quitOutput(w) != stopAskNote {
				t.Fatalf("first Ctrl+X: ask=%v answer=%q", w.stopAsk.Load(), quitOutput(w))
			}
			tc.second(w, at)
			if got := stopped(w); got != tc.stops {
				t.Fatalf("stopped=%v, want %v (ask=%v, footer %q)", got, tc.stops, w.stopAsk.Load(), quitOutput(w))
			}
			if asks := w.stopAsk.Load() && quitOutput(w) == stopAskNote; asks != tc.asks {
				t.Fatalf("asks again=%v, want %v (footer %q)", asks, tc.asks, quitOutput(w))
			}
		})
	}
}

// Text typed after the first Ctrl+X answers its question with "keep": a
// Ctrl+X after the text asks again instead of stopping every worker.
func TestBoardCtrlXQuestionEndsWithTypedText(t *testing.T) {
	w := quitTestWorkspace(t)
	ctx := context.Background()
	c := newTypingClock(t)
	at := c.now.Add(5 * time.Second)
	c.advance(at)
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlX, At: at})
	if !w.stopAsk.Load() {
		t.Fatal("Ctrl+X did not ask")
	}
	typeOnBoard(w, c, "ok then", 0)
	if w.stopAsk.Load() {
		t.Fatal("typed text left stop all workers armed")
	}
	at = c.now.Add(3 * time.Second)
	c.advance(at)
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlX, At: at})
	if !w.stopAsk.Load() || quitOutput(w) != stopAskNote {
		t.Fatalf("Ctrl+X after typed text did not ask again: ask=%v answer=%q", w.stopAsk.Load(), quitOutput(w))
	}
}

// Ctrl+X and Alt+X typed in the Marshal chat or a worker pane stay there:
// no pane's key table forwards them to the Board as stop all workers
// (Ctrl+X is OpenCode's leader key), and a table kept from an earlier build
// has them unbound.
func TestChatAndWorkerPanesKeepCtrlX(t *testing.T) {
	w := quitTestWorkspace(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "argv.log")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\ncase \"$1\" in\n  display-message) echo 'marshal-test:@1';;\nesac\nexit 0\n"
	fake := filepath.Join(dir, "tmux")
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(fake)
	t.Cleanup(tmux.ResetBinaryPath)
	w.tmuxPath, w.tmuxSession, w.tmuxMarshalPaneID = fake, "marshal-test", "%0"
	root := t.TempDir()
	for _, pane := range []string{"%1", "%2"} {
		if err := w.bindWorkspaceKeys(context.Background(), pane, root); err != nil {
			t.Fatal(err)
		}
	}
	got := readLog(t, log)
	table := workspaceKeyTable(root)
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "bind-key") && (strings.Contains(line, " C-x ") || strings.Contains(line, " M-x ")) {
			t.Fatalf("a pane still forwards a stop key: %s", line)
		}
	}
	for _, key := range []string{"C-x", "M-x"} {
		if !strings.Contains(got, "unbind-key -q -T "+table+" "+key+"\n") {
			t.Fatalf("%s is not unbound in %s:\n%s", key, table, got)
		}
	}
}

func TestBoardShiftXConfirmsStop(t *testing.T) {
	for _, mode := range []marshal.WorkMode{marshal.WorkModeManual, marshal.WorkModeAuto} {
		t.Run(string(mode), func(t *testing.T) {
			w := typingWorkspace(t)
			w.state.Marshal.run.Settings.WorkMode = mode
			press := func(k KeyEvent) { w.handleTerminalKey(t.Context(), k) }
			x := runeKey('X')
			press(x)
			if !w.stopAsk.Load() || !strings.Contains(quitOutput(w), "Shift+X again") {
				t.Fatalf("first press: %q", quitOutput(w))
			}
			press(runeKey('k'))
			if w.stopAsk.Load() || quitOutput(w) != "Still here. Nothing was stopped." {
				t.Fatal("other key did not cancel")
			}
			press(x)
			press(KeyEvent{Type: KeyCtrlX})
			if w.stopAsk.Load() || quitOutput(w) != "Still here. Nothing was stopped." {
				t.Fatal("Ctrl+X confirmed Shift+X")
			}
			press(x)
			w.stopAskArm.at = w.stopAskArm.at.Add(-stopAskWindow - time.Second)
			press(x)
			if !w.stopAsk.Load() {
				t.Fatal("expired press stopped work")
			}
			press(x)
			if w.stopAsk.Load() || strings.Contains(quitOutput(w), "Shift+X again") {
				t.Fatalf("second press: %q", quitOutput(w))
			}
		})
	}
}
