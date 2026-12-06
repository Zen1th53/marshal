package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// typeOnBoard feeds text to the Board the way the key loop does: each key
// goes to routeTypedKey first and, when it does not take it, on to
// handleTerminalKey. It reports whether any key asked to exit.
func typeOnBoard(w *Workspace, ctx context.Context, keys ...KeyEvent) bool {
	for _, ev := range keys {
		took, exit := w.routeTypedKey(ctx, ev)
		if exit {
			return true
		}
		if !took && w.handleTerminalKey(ctx, ev) {
			return true
		}
	}
	return false
}

func sentenceKeys(text string) []KeyEvent {
	var keys []KeyEvent
	for _, r := range text {
		keys = append(keys, runeKey(r))
	}
	return keys
}

// typingWorkspace is a Board in Manual mode with a run that waits for the
// owner, driven through the key loop's channel.
func typingWorkspace(t *testing.T) *Workspace {
	t.Helper()
	w := quitTestWorkspace(t)
	w.uiEvents = make(chan func(), 8)
	w.typed.window = time.Hour
	p := demoStallPanel(marshal.Reviewing)
	p.run.Settings.WorkMode = marshal.WorkModeManual
	p.run.Tasks[0].State = marshal.HandedIn
	w.mu.Lock()
	w.state.Marshal = p
	w.mu.Unlock()
	return w
}

// A sentence typed while the Board has the keys never acts on its letters:
// "qani natija?" used to quit Marshal on its q, "make the architecture"
// changed the Marshal on its m, and a sentence starting with y did the
// From-you step. The whole sentence lands in the line to the Marshal.
func TestBoardSentenceGoesToTheMarshalNotToTheKeys(t *testing.T) {
	for _, text := range []string{"qani natija?", "make the architecture", "yaxshi, kutib turaman", "qalay, hammasi joyidami?", "salom"} {
		t.Run(text, func(t *testing.T) {
			w := typingWorkspace(t)
			ctx := context.Background()
			if typeOnBoard(w, ctx, sentenceKeys(text)...) {
				t.Fatal("typing a sentence quit Marshal")
			}
			if got := w.composer.Text(); got != text {
				t.Fatalf("line to the Marshal holds %q, want %q", got, text)
			}
			if kind, _ := w.quitAsking(); kind != quitAskNone {
				t.Fatal("a typed q opened the quit question")
			}
			if w.marshalPickerOpen() || w.palette.IsOpen() {
				t.Fatal("a typed letter opened the Marshal picker or the palette")
			}
			if w.typed.held != nil {
				t.Fatal("a letter is still held after the sentence")
			}
		})
	}
}

// A single deliberate letter still acts once its moment passes: q asks (a
// run is open), and the question is answered only by the next key.
func TestBoardSingleLetterActsAfterItsMoment(t *testing.T) {
	w := typingWorkspace(t)
	w.typed.window = time.Millisecond
	ctx := context.Background()
	if typeOnBoard(w, ctx, runeKey('q')) {
		t.Fatal("q quit before its moment passed")
	}
	if kind, _ := w.quitAsking(); kind != quitAskNone {
		t.Fatal("q acted before its moment passed")
	}
	select {
	case fn := <-w.uiEvents:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("the held q was never released")
	}
	kind, hold := w.quitAsking()
	if kind == quitAskNone || !hold.openRun {
		t.Fatalf("q with an open run: question %v %+v, want it to ask", kind, hold)
	}
	if w.composer.Text() != "" {
		t.Fatalf("a single q typed %q", w.composer.Text())
	}
}

// A key that is not typing (Enter, an arrow) releases the held letter as
// its key first, then acts itself.
func TestBoardHeldLetterActsBeforeANonTypingKey(t *testing.T) {
	w := typingWorkspace(t)
	ctx := context.Background()
	typeOnBoard(w, ctx, runeKey('q'))
	if took, _ := w.routeTypedKey(ctx, KeyEvent{Type: KeyUp}); took {
		t.Fatal("an arrow was taken by the typing guard")
	}
	if kind, _ := w.quitAsking(); kind == quitAskNone {
		t.Fatal("the held q did not act before the arrow")
	}
}

// Esc or Backspace right after a letter takes it back: nothing acts.
func TestBoardHeldLetterIsDroppedByEsc(t *testing.T) {
	for _, key := range []KeyType{KeyEsc, KeyBackspace} {
		w := typingWorkspace(t)
		ctx := context.Background()
		if typeOnBoard(w, ctx, runeKey('y'), KeyEvent{Type: key}) {
			t.Fatal("exited")
		}
		if w.typed.held != nil || quitOutput(w) != "Nothing was done." || w.composing() {
			t.Fatalf("key %v: held=%v answer=%q", key, w.typed.held != nil, quitOutput(w))
		}
	}
}

// A sentence that starts with a digit goes to the Marshal too: "2 ta" used
// to open a view on its 2 and the palette on its space.
func TestBoardSentenceStartingWithADigit(t *testing.T) {
	w := typingWorkspace(t)
	ctx := context.Background()
	if typeOnBoard(w, ctx, sentenceKeys("2 ta vazifa qo'sh")...) {
		t.Fatal("exited")
	}
	if got := w.composer.Text(); got != "2 ta vazifa qo'sh" || w.palette.IsOpen() || w.anyBodyView() {
		t.Fatalf("line %q palette=%v view=%v", got, w.palette.IsOpen(), w.anyBodyView())
	}
}

// Letters typed into an open line, or with no key loop, are never held.
func TestBoardTypingGuardLeavesOpenLinesAlone(t *testing.T) {
	w := typingWorkspace(t)
	w.openSay()
	if w.holdsTypedKey(runeKey('q')) {
		t.Fatal("held a letter typed into the open line to the Marshal")
	}
	w2 := quitTestWorkspace(t)
	if took, _ := w2.routeTypedKey(context.Background(), runeKey('q')); took {
		t.Fatal("held a letter with no key loop to release it")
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
