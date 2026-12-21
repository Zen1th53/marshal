package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// typeTimed types text through the loop's own entry point: the second key
// first after the first one (a slow first letter), every other key rest
// after the one before (0 for both is one read: every key a Burst), "\n" as
// Enter, then lets time pass.
// It reports whether any key exited the workspace.
func typeTimed(w *Workspace, c *typingClock, text string, first, rest time.Duration) bool {
	ctx := context.Background()
	exited := false
	for i, r := range text {
		gap := rest
		if i == 1 {
			gap = first
		}
		at := c.now.Add(max(gap, time.Millisecond))
		c.advance(at)
		burst := rest == 0 && first == 0
		ev := KeyEvent{Type: KeyRune, Rune: r, At: at, Burst: burst}
		if r == '\n' {
			ev = KeyEvent{Type: KeyEnter, At: at, Burst: burst}
		}
		if w.handleTerminalKey(ctx, ev) {
			exited = true
		}
	}
	c.advance(c.now.Add(10 * time.Second))
	return exited || w.commandExitRequested()
}

// actionLog records everything a key could do that the owner must ask for:
// a command, a stop or resume, a Marshal switch, a retry or move.
type actionLog struct {
	mu  sync.Mutex
	ran []string
}

func (l *actionLog) add(s string) {
	l.mu.Lock()
	l.ran = append(l.ran, s)
	l.mu.Unlock()
}

func (l *actionLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.ran, ", ")
}

func recordActions(t *testing.T) *actionLog {
	t.Helper()
	l := &actionLog{}
	origSeen, origStop, origRun, origRetry, origMove, origCands := commandSeen, boardStopHandle, boardRunCommand, boardRetry, boardMove, boardMarshalCandidates
	t.Cleanup(func() {
		commandSeen, boardStopHandle, boardRunCommand, boardRetry, boardMove, boardMarshalCandidates = origSeen, origStop, origRun, origRetry, origMove, origCands
	})
	commandSeen = func(cmd string) { l.add("command " + cmd) }
	boardStopHandle = func(_ *Workspace, _ context.Context, cmd string) (string, error) {
		l.add("stop-handle " + cmd)
		return "ok", nil
	}
	boardRunCommand = func(_ *Workspace, _ context.Context, cmd string) { l.add("board command " + cmd) }
	boardRetry = func(_ *Workspace, _ context.Context, id string) (string, error) {
		l.add("retry " + id)
		return "ok", nil
	}
	boardMove = func(_ *Workspace, _ context.Context, id, worker string) (string, error) {
		l.add("move " + id + " to " + worker)
		return "ok", nil
	}
	// The picker switches only to an installed provider.
	bin := t.TempDir()
	for _, name := range []string{"codex", "claude", "opencode"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	boardMarshalCandidates = func(*Workspace, context.Context) []pickerCand {
		return []pickerCand{{provider: "codex"}, {provider: "claude"}, {provider: "opencode"}}
	}
	return l
}

// holeSentences are what an owner types believing the line to the Marshal
// is open, in English and Uzbek, also starting with a Space or punctuation.
var holeSentences = []string{
	"qani natija?\n", "make the architecture\n", "stop qilma\n", "merge qil\n", "yaxshi\n", "ok davom et\n",
	"ok\n", "2 ta\n", " merge\n", "?qani natija\n", "wait for me\n", "what now\n",
}

// holeQuick is what states other than the pickers and the paused card are
// typed with at an even speed; every sentence is typed at the slow-first
// speeds and into the pickers and the card. It keeps the table quick.
var holeQuick = []string{"qani natija?\n", " merge qil\n"}

// holeSpeeds: a paste, typing at several speeds, and a slow first letter
// (past keySettle) followed by the rest of the sentence.
var holeSpeeds = []struct {
	name        string
	first, rest time.Duration
}{
	{"paste", 0, 0},
	{"steady", 300 * time.Millisecond, 300 * time.Millisecond},
	{"slow first then fast", 700 * time.Millisecond, 90 * time.Millisecond},
}

// Ordinary typing never stops, quits, switches the Marshal, merges or
// resumes anything, in any Board state, at any typing speed: not a sentence
// that starts with a Space or punctuation, not one typed while a picker,
// the help, the quit question or a card waits, not one whose first letter
// came slowly. Trials found: a slow m then "ake…" opened the Marshal picker
// and its k and Enter switched the Marshal; a slow y merged a task; a
// leading Space opened the palette and the sentence's Enter ran its top
// entry; q quit at once with nothing running.
func TestTypedSentencesNeverActInAnyBoardState(t *testing.T) {
	type state struct {
		name string
		make func(t *testing.T) (*Workspace, func() string)
	}
	states := []state{
		{"bare Board, run open", func(t *testing.T) (*Workspace, func() string) {
			return typingWorkspace(t), func() string { return "" }
		}},
		{"bare Board, nothing open", func(t *testing.T) (*Workspace, func() string) {
			return quitTestWorkspace(t), func() string { return "" }
		}},
		{"Marshal picker open", func(t *testing.T) (*Workspace, func() string) {
			w := typingWorkspace(t)
			w.openMarshalPicker(context.Background())
			if !w.marshalPickerOpen() {
				t.Fatal("the Marshal picker did not open")
			}
			return w, func() string { return "" }
		}},
		{"launch picker open", func(t *testing.T) (*Workspace, func() string) {
			w := quitTestWorkspace(t)
			w.openPicker([]pickerCand{{provider: "codex"}, {provider: "claude"}}, 0, "")
			return w, func() string {
				if !w.pickerOpen() {
					return "the launch picker was answered"
				}
				return ""
			}
		}},
		{"help open", func(t *testing.T) (*Workspace, func() string) {
			w := typingWorkspace(t)
			w.openBoardHelp()
			return w, func() string { return "" }
		}},
		{"quit question open", func(t *testing.T) (*Workspace, func() string) {
			w := typingWorkspace(t)
			w.requestQuit(context.Background())
			if kind, _ := w.quitAsking(); kind == quitAskNone {
				t.Fatal("the quit question did not open")
			}
			return w, func() string { return "" }
		}},
		{"paused card in focus", func(t *testing.T) (*Workspace, func() string) {
			w, _ := dvPausedWorkspace(t)
			w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
			dvWaitPaused(t, w)
			w.runBoardAction(t.Context(), "home.decide")
			if w.boardUI.decisionFocus != focusPaused {
				t.Fatalf("Decide did not focus the paused card: %q", w.boardUI.decisionFocus)
			}
			return w, func() string {
				w.quotaCard.mu.Lock()
				defer w.quotaCard.mu.Unlock()
				if w.quotaCard.armed {
					return "the run was set to resume at the reset"
				}
				return ""
			}
		}},
	}
	for _, s := range states {
		for _, sp := range holeSpeeds {
			texts := holeSentences
			if sp.first == sp.rest && !strings.Contains(s.name, "picker") && !strings.Contains(s.name, "paused") {
				texts = holeQuick
			}
			for _, text := range texts {
				t.Run(s.name+"/"+sp.name+"/"+strings.TrimSpace(text), func(t *testing.T) {
					log := recordActions(t)
					w, extra := s.make(t)
					c := newTypingClock(t)
					c.advance(c.now.Add(5 * time.Second))
					if typeTimed(w, c, text, sp.first, sp.rest) {
						t.Fatalf("typing %q quit Marshal", text)
					}
					if got := log.String(); got != "" {
						t.Fatalf("typing %q ran: %s", text, got)
					}
					if !w.boardUI.homeYesAt.IsZero() {
						t.Fatalf("typing %q ran the From-you line's action", text)
					}
					if w.commandExitRequested() {
						t.Fatalf("typing %q left stop everything armed", text)
					}
					if why := extra(); why != "" {
						t.Fatalf("typing %q: %s", text, why)
					}
				})
			}
		}
	}
}

// y read from the terminal asks before the From-you line's step; only an
// Enter pressed on its own a moment later does it. A slow "y" followed by
// "axshi" used to merge the task.
func TestBoardYesAsksBeforeItsStep(t *testing.T) {
	ctx := context.Background()
	log := recordActions(t)
	w := typingWorkspace(t)
	// The hand-in's check passed. Since 0.9.0 a hand-in with no check
	// verdict ("check not run · your call") is not offered for merge or
	// review: y would only repeat that line in Activity, never the step.
	w.mu.Lock()
	task := &w.state.Marshal.run.Tasks[0]
	task.Checks = []marshal.Check{{Command: "go test ./..."}}
	task.ResultCommit, task.OwnerCheckCommit = "c0ffee", "c0ffee"
	task.OwnerCheckCommand, task.OwnerCheckState = "go test ./...", marshal.OwnerCheckPassed
	w.mu.Unlock()
	c := newTypingClock(t)
	if p := homePrimaryOf(w.boardV2(), w.homeIn()); p.manual != nil && oneOf(p.manual.step, "build", "merge", "close") {
		// v0.9.14 ("y closes a merged Manual run even when the chat is
		// busy. The Board keys for build, merge and close run the Marshal
		// function directly."): y on a Manual build, merge or close step
		// asks nothing. It acts only once it settled alone (a letter typed
		// after it cancels it) and only on the step Home showed.
		at := c.now.Add(5 * time.Second)
		c.advance(at)
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'y', At: at})
		c.advance(at.Add(keySettle + 50*time.Millisecond))
		if got := log.String(); got != "" {
			t.Fatalf("y acted on a step Home never showed: %s", got)
		}
		w.frameLinesFull(100, 30) // Home shows the step and binds y to it
		at = c.now.Add(2 * time.Second)
		c.advance(at)
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'y', At: at})
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'a', At: at.Add(90 * time.Millisecond)})
		c.advance(at.Add(2 * time.Second))
		if got := log.String(); got != "" {
			t.Fatalf("y followed by a typed letter acted: %s", got)
		}
		w.frameLinesFull(100, 30)
		at = c.now.Add(2 * time.Second)
		c.advance(at)
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'y', At: at})
		c.advance(at.Add(keySettle + 50*time.Millisecond))
		if got := log.String(); !strings.Contains(got, "command /marshal "+p.manual.step) {
			t.Fatalf("a settled y did not do the %s step: %q", p.manual.step, got)
		}
		return
	}
	// y acts only on the step Home painted (a y read before Home showed
	// it does nothing), so Home is painted first.
	w.frameLinesFull(100, 30)
	at := c.now.Add(5 * time.Second)
	c.advance(at)
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'y', At: at})
	c.advance(at.Add(keySettle + 50*time.Millisecond))
	if got := log.String(); got != "" {
		t.Fatalf("y acted without asking: %s", got)
	}
	if !strings.Contains(quitOutput(w), "Wait a moment, then ⏎ to ") {
		t.Fatalf("y did not ask: %q", quitOutput(w))
	}
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: c.now.Add(100 * time.Millisecond)})
	if got := log.String(); got != "" || !strings.Contains(quitOutput(w), "too soon") {
		t.Fatalf("an Enter right after the question: ran %q, footer %q", got, quitOutput(w))
	}
	at = c.now.Add(2 * time.Second)
	c.advance(at)
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'y', At: at})
	c.advance(at.Add(2 * time.Second))
	pending := w.typing.ask
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'y', At: c.now})
	if w.typing.ask == nil || w.typing.ask != pending || log.String() != "" {
		t.Fatalf("repeating y changed the confirmation or acted: %q", log.String())
	}
	c.advance(c.now.Add(2 * time.Second))
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: c.now})
	// The step is the edition's: merge in the default edition, review in
	// the governed one.
	if got := log.String(); !strings.Contains(got, "command /marshal ") {
		t.Fatalf("a deliberate Enter did not do the step: %q", got)
	}
}

// In a picker a digit read from the terminal only moves to its row; Enter
// chooses. "2 ta" typed into the Marshal picker switched the Marshal.
func TestPickerDigitMovesAndEnterChooses(t *testing.T) {
	ctx := context.Background()
	log := recordActions(t)
	w := typingWorkspace(t)
	w.openMarshalPicker(ctx)
	c := newTypingClock(t)
	at := c.now.Add(5 * time.Second)
	c.advance(at)
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: '2', At: at})
	c.advance(at.Add(2 * time.Second))
	if got := log.String(); got != "" || !w.marshalPickerOpen() {
		t.Fatalf("a digit chose a row: ran %q, picker open %v", got, w.marshalPickerOpen())
	}
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: c.now})
	if got := log.String(); !strings.Contains(got, "/marshal model claude") {
		t.Fatalf("Enter on row 2 did not choose it: %q", got)
	}
}

// A question y asked about a step, and its prompt in the footer, go when the
// From-you line moves on to another step: Enter would otherwise answer a
// question about a step that was no longer there.
func TestStaleStepNotesClearWhenFromYouChanges(t *testing.T) {
	w := typingWorkspace(t)
	w.renderFullView()
	before := w.typing.fromYou
	if before == "" {
		t.Fatal("the Board showed no From-you line")
	}
	prompt := keyStepAsk("merge T1")
	w.setOutput(prompt, false)
	w.typing.ask = &keyAsk{label: "merge T1", act: func() { t.Fatal("the old step ran") }, prompt: prompt}
	w.renderFullView()
	if w.boardUI.ackSeq == w.outputSeq.Load() {
		t.Fatal("the note was cleared before the step changed")
	}
	// The run moves on: the task is merged.
	p := w.marshalPanel()
	run := p.run
	run.Tasks = append([]marshal.Task(nil), run.Tasks...)
	run.Tasks[0].State = marshal.Merged
	w.setMarshalPanel(newMarshalPanel(p.RunID, "claude", run, ""))
	w.renderFullView()
	if w.typing.fromYou == before {
		t.Skipf("the From-you line did not change in this fixture: %q", before)
	}
	if w.typing.ask != nil {
		t.Fatal("the question about the old step stayed open")
	}
	if w.boardUI.ackSeq != w.outputSeq.Load() {
		t.Fatal("the old step's question stayed in the footer")
	}
}

// q read from the terminal asks even over the first-run picker, and the
// question shows: before, q quit at once there.
func TestQuitQuestionShowsOverTheLaunchPicker(t *testing.T) {
	ctx := context.Background()
	w := quitTestWorkspace(t)
	var out strings.Builder
	w.terminal = NewTerminal(strings.NewReader(""), &out)
	w.screen = NewScreen(w.terminal)
	w.openPicker([]pickerCand{{provider: "codex"}, {provider: "claude"}}, 0, "")
	c := newTypingClock(t)
	at := c.now.Add(5 * time.Second)
	c.advance(at)
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'q', At: at})
	c.advance(at.Add(time.Second))
	if w.commandExitRequested() {
		t.Fatal("q quit at once over the launch picker")
	}
	if kind, _ := w.quitAsking(); kind != quitAskQuit {
		t.Fatalf("q over the launch picker did not ask: %v", kind)
	}
	// A fresh screen paints the whole frame, not only what changed.
	w.screen = NewScreen(w.terminal)
	out.Reset()
	w.renderFullView()
	if !strings.Contains(out.String(), "Leave this terminal?") {
		t.Fatalf("the quit question is not shown over the picker")
	}
	if !answerQuitAfterSettle(t, w) {
		t.Fatal("a deliberate Enter did not quit")
	}
}
