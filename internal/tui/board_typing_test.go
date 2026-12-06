package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

// typingClock replaces keySettleAfter with timers on a fake clock that
// typeOnBoard runs as its keys pass their due time.
type typingClock struct {
	now    time.Time
	timers []typingTimer
}

type typingTimer struct {
	due time.Time
	f   func()
}

func newTypingClock(t *testing.T) *typingClock {
	t.Helper()
	c := &typingClock{now: time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)}
	orig := keySettleAfter
	t.Cleanup(func() { keySettleAfter = orig })
	keySettleAfter = func(d time.Duration, f func()) {
		c.timers = append(c.timers, typingTimer{due: c.now.Add(d), f: f})
	}
	return c
}

// advance moves the clock to at, running every timer due by then.
func (c *typingClock) advance(at time.Time) {
	c.now = at
	for {
		i := slices.IndexFunc(c.timers, func(tm typingTimer) bool { return !tm.due.After(at) })
		if i < 0 {
			return
		}
		f := c.timers[i].f
		c.timers = slices.Delete(c.timers, i, i+1)
		f()
	}
}

// typeOnBoard types text through the loop's own entry point, one key every
// gap (a gap of 0 is one read: every key a Burst), "\n" as Enter, and then
// lets time pass. It reports whether any key exited the workspace.
func typeOnBoard(w *Workspace, c *typingClock, text string, gap time.Duration) bool {
	ctx := context.Background()
	exited := false
	for _, r := range text {
		at := c.now.Add(gap)
		if gap == 0 {
			at = c.now.Add(time.Millisecond)
		}
		c.advance(at)
		ev := KeyEvent{Type: KeyRune, Rune: r, At: at, Burst: gap == 0}
		if r == '\n' {
			ev = KeyEvent{Type: KeyEnter, At: at, Burst: gap == 0}
		}
		if w.handleTerminalKey(ctx, ev) {
			exited = true
		}
	}
	c.advance(c.now.Add(10 * time.Second))
	return exited || w.commandExitRequested()
}

// typingSentences are whole sentences an owner may type on the Board while
// thinking the line to the Marshal is open; each holds q, s or x.
var typingSentences = []string{
	"Xa nimaga\n",
	"xa nimaga\n",
	"chiqsa\n",
	"yoqsa\n",
	"quit this\n",
	"see the faqs please\n",
	"ok xa stop it\n",
	"chiqs\n",
	"make it so\n",
	"tell me\n",
	"what now\n",
	"go on\n",
	"j/quit\n",
	"1/stop all\n",
	"and/or quit\n",
}

// typingGaps are a paste (one read), a fast typist, an ordinary typist and
// one key every two seconds (only the structural questions hold there).
var typingGaps = []time.Duration{0, 90 * time.Millisecond, 300 * time.Millisecond, 600 * time.Millisecond, 2 * time.Second}

// A sentence typed on the Board never stops anything or quits, at any
// typing speed: not with work running in tmux, not with only the Marshal
// chat open, not on a paused run's card. Before, q opened the quit question
// and the next s stopped everything; with only the chat open one q quit;
// and on the paused card x armed the stop and a second x (or Enter) ran it.
func TestTypedSentencesNeverStopOrQuit(t *testing.T) {
	type setup struct {
		name string
		make func(t *testing.T) (*Workspace, func() string)
	}
	setups := []setup{
		{"work running in tmux", func(t *testing.T) (*Workspace, func() string) {
			w := quitTestWorkspace(t)
			log := quitFakeTmux(t, w, `100\t/dev/ttys001\n`)
			addQuitTestWorker(w)
			return w, func() string {
				got := readLog(t, log)
				if strings.Contains(got, "kill-") {
					return "tmux: " + got
				}
				return ""
			}
		}},
		{"only the Marshal chat open", func(t *testing.T) (*Workspace, func() string) {
			w := quitTestWorkspace(t)
			// A sentence that starts with s writes to the Marshal; its
			// delivery runs as a worker, stopped with the test so it does
			// not reach a later test's tmux.
			t.Cleanup(func() { w.workers.stop(); w.workers.wg.Wait() })
			w.tmuxMu.Lock()
			w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", provider: "codex", paneID: "%3", state: "running"}
			w.tmuxMu.Unlock()
			return w, func() string { return "" }
		}},
		{"paused run, card in focus", func(t *testing.T) (*Workspace, func() string) {
			ran := dvStopRecorder(t)
			w, _ := dvPausedWorkspace(t)
			w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
			// A paused run's Marshal chat stays open; with nothing open at
			// all q quits at once, which loses nothing.
			w.tmuxMu.Lock()
			w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", provider: "codex", paneID: "%3", state: "running"}
			w.tmuxMu.Unlock()
			dvWaitPaused(t, w)
			if !dvKey(w, 'o') || w.boardUI.decisionFocus != focusPaused {
				t.Fatalf("o did not focus the paused card: %q", w.boardUI.decisionFocus)
			}
			return w, func() string {
				if slices.Contains(*ran, "/marshal stop") {
					return "ran " + strings.Join(*ran, ", ")
				}
				return ""
			}
		}},
	}
	for _, s := range setups {
		for _, gap := range typingGaps {
			for _, text := range typingSentences {
				if gap >= confirmPause && strings.HasSuffix(text, "qs\n") {
					// q, s and Enter a second apart each are the deliberate
					// stop itself; nothing tells them from it.
					continue
				}
				if gap >= 2*typingHold && strings.Contains(text, "/") {
					// A / two seconds after the last key opens the command
					// line, and what follows is a command typed into it.
					continue
				}
				t.Run(s.name+"/"+gap.String()+"/"+strings.TrimSpace(text), func(t *testing.T) {
					w, stopped := s.make(t)
					c := newTypingClock(t)
					if typeOnBoard(w, c, text, gap) {
						t.Fatalf("typing %q quit Marshal", text)
					}
					if why := stopped(); why != "" {
						t.Fatalf("typing %q stopped work: %s", text, why)
					}
					if kind, _ := w.quitAsking(); kind == quitAskStopSure {
						t.Fatalf("typing %q left stop everything armed", text)
					}
				})
			}
		}
	}
}

// The structural questions: s on the quit question only asks again, and
// only an Enter pressed a moment later stops everything. An Enter right
// after s, or any other key, stays.
func TestQuitStopEverythingNeedsADeliberateEnter(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		after time.Duration
		key   KeyEvent
		stops bool
	}{
		{"Enter at once", 100 * time.Millisecond, KeyEvent{Type: KeyEnter}, false},
		{"a letter", 2 * time.Second, runeKey('a'), false},
		{"s again", 2 * time.Second, runeKey('s'), false},
		{"Enter a moment later", 2 * time.Second, KeyEvent{Type: KeyEnter}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := quitTestWorkspace(t)
			addQuitTestWorker(w)
			c := newTypingClock(t)
			at := c.now
			if w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'q', At: at}) {
				t.Fatal("q quit")
			}
			c.advance(at.Add(time.Second))
			at = at.Add(3 * time.Second)
			if w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 's', At: at}) {
				t.Fatal("s alone stopped everything")
			}
			if kind, hold := w.quitAsking(); kind != quitAskStopSure || !strings.Contains(quitAskStatus(kind, hold), "⏎ stops everything") {
				t.Fatalf("after s the question is %v", kind)
			}
			ev := tc.key
			ev.At = at.Add(tc.after)
			if got := w.handleTerminalKey(ctx, ev); got != tc.stops {
				t.Fatalf("%s: stopped=%v, want %v", tc.name, got, tc.stops)
			}
			if !tc.stops && !strings.Contains(quitOutput(w), "Still here") {
				t.Fatalf("%s: answer %q", tc.name, quitOutput(w))
			}
		})
	}
}

// With only the Marshal chat open, q asks instead of ending the chat.
func TestQuitAsksWhileTheMarshalChatIsOpen(t *testing.T) {
	w := quitTestWorkspace(t)
	w.tmuxMu.Lock()
	w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", provider: "codex", paneID: "%3", state: "running"}
	w.tmuxMu.Unlock()
	if w.handleTerminalKey(context.Background(), runeKey('q')) {
		t.Fatal("q ended the Marshal chat without asking")
	}
	kind, hold := w.quitAsking()
	if kind == quitAskNone || !hold.chat || !strings.Contains(quitAskStatus(kind, hold), "The Marshal chat is open") {
		t.Fatalf("question %v %+v", kind, hold)
	}
}

// On the paused card x asks; x again does not stop (a held key repeats it),
// an Enter typed at once does not, a deliberate Enter does.
func TestPausedStopNeedsADeliberateEnter(t *testing.T) {
	for _, tc := range []struct {
		name  string
		key   KeyEvent
		after time.Duration
		stops bool
	}{
		{"x again", runeKey('x'), 2 * time.Second, false},
		{"Enter at once", KeyEvent{Type: KeyEnter}, 200 * time.Millisecond, false},
		{"Enter in a burst", KeyEvent{Type: KeyEnter, Burst: true}, 2 * time.Second, false},
		{"Enter a moment later", KeyEvent{Type: KeyEnter}, 2 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ran := dvStopRecorder(t)
			w, _ := dvPausedWorkspace(t)
			w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
			dvWaitPaused(t, w)
			ctx := context.Background()
			at := time.Now()
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'o', At: at})
			at = at.Add(3 * time.Second)
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'x', At: at})
			if len(*ran) != 0 || !w.boardUI.decisionStop {
				t.Fatalf("x ran %q or did not ask", *ran)
			}
			ev := tc.key
			ev.At = at.Add(tc.after)
			w.handleTerminalKey(ctx, ev)
			if got := slices.Contains(*ran, "/marshal stop"); got != tc.stops {
				t.Fatalf("%s: stopped=%v (ran %q), want %v", tc.name, got, *ran, tc.stops)
			}
		})
	}
}

// A permission decision that reads no text takes only a deliberate Enter:
// a letter after a cancels it, and an Enter right after a does not allow.
func TestInboxDecisionNeedsADeliberateEnter(t *testing.T) {
	for _, tc := range []struct {
		name    string
		key     KeyEvent
		after   time.Duration
		decides bool
	}{
		{"a letter", runeKey('n'), 2 * time.Second, false},
		{"Enter at once", KeyEvent{Type: KeyEnter}, 150 * time.Millisecond, false},
		{"Enter a moment later", KeyEvent{Type: KeyEnter}, 2 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := emptyBoardWorkspace(t)
			defer w.Close()
			defer v2Cards.Delete(w)
			w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
			dvInbox(w, "proxy.golang.org")
			ctx := context.Background()
			at := time.Now()
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'o', At: at})
			at = at.Add(3 * time.Second)
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'a', At: at})
			if !w.inboxView.Confirming() {
				t.Fatal("a did not ask")
			}
			ev := tc.key
			ev.At = at.Add(tc.after)
			w.handleTerminalKey(ctx, ev)
			decided := strings.Contains(dvOutput(w), "Permission decision") || strings.Contains(dvOutput(w), "llowed")
			if w.inboxView.Confirming() {
				t.Fatalf("%s left the question open", tc.name)
			}
			if decided != tc.decides || !tc.decides && !strings.Contains(dvOutput(w), "Not decided") {
				t.Fatalf("%s: answer %q, want decided=%v", tc.name, dvOutput(w), tc.decides)
			}
		})
	}
}

// Keys read together in one read are marked Burst; a key read alone is not.
func TestTerminalMarksKeysReadTogether(t *testing.T) {
	term := NewTerminal(strings.NewReader("quit\r"), &strings.Builder{})
	for i := 0; i < 5; i++ {
		ev, err := term.ReadKey()
		if err != nil {
			t.Fatal(err)
		}
		if !ev.Burst || ev.At.IsZero() {
			t.Fatalf("key %d (%v %q) from one read: burst=%v at=%v", i, ev.Type, ev.Rune, ev.Burst, ev.At)
		}
	}
	held := NewTerminal(strings.NewReader("jjj"), &strings.Builder{})
	for i := 0; i < 3; i++ {
		if ev, err := held.ReadKey(); err != nil || ev.Burst {
			t.Fatalf("a held j repeating, key %d: burst=%v err=%v", i, ev.Burst, err)
		}
	}
	single := NewTerminal(strings.NewReader("q"), &strings.Builder{})
	ev, err := single.ReadKey()
	if err != nil {
		t.Fatal(err)
	}
	if ev.Burst || ev.At.IsZero() {
		t.Fatalf("a key read alone: burst=%v at=%v", ev.Burst, ev.At)
	}
}

// A paste on the Board is typed text: it never reaches the hidden line to
// the Marshal nor runs as keys.
func TestPasteOnTheBoardIsDropped(t *testing.T) {
	w := quitTestWorkspace(t)
	addQuitTestWorker(w)
	if w.handleTerminalKey(context.Background(), KeyEvent{Type: KeyPaste, Paste: "qs\n", At: time.Now()}) {
		t.Fatal("a paste quit")
	}
	if w.composing() || !strings.Contains(quitAnswer(w)+quitOutput(w), "Typing does nothing") {
		t.Fatalf("paste: line %q, footer %q", w.composer.Text(), quitAnswer(w))
	}
}

// y and q wait out keySettle on the real timer and act on the input loop
// through uiEvents, as the raw loop runs them: a lone q quits, a q with a
// letter right after it does nothing.
func TestSettledKeysRunOnTheInputLoop(t *testing.T) {
	ctx := context.Background()
	run := func(w *Workspace, wait time.Duration) {
		t.Helper()
		deadline := time.After(wait)
		for {
			select {
			case fn := <-w.uiEvents:
				fn()
			case <-deadline:
				return
			}
		}
	}
	w := quitTestWorkspace(t)
	w.uiEvents = make(chan func(), 64)
	at := time.Now()
	if w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'q', At: at}) || w.commandExitRequested() {
		t.Fatal("q acted before keySettle passed")
	}
	run(w, keySettle+300*time.Millisecond)
	if !w.commandExitRequested() {
		t.Fatal("a lone q with nothing open did not quit once keySettle passed")
	}

	w = quitTestWorkspace(t)
	w.uiEvents = make(chan func(), 64)
	at = time.Now()
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'q', At: at})
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'u', At: at.Add(100 * time.Millisecond)})
	run(w, keySettle+300*time.Millisecond)
	if w.commandExitRequested() {
		t.Fatal("q followed at once by a letter quit")
	}
	if !strings.Contains(quitAnswer(w)+quitOutput(w), "Typing does nothing") {
		t.Fatalf("footer %q", quitAnswer(w))
	}
}

// A stop chosen in the palette asks first: "what now" typed slowly opened
// the palette with its Space, filtered it to "quit Marshal and stop
// everything", and the closing Enter stopped everything.
func TestPaletteStopAsksFirst(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		after time.Duration
		stops bool
	}{
		{"Enter at once", 100 * time.Millisecond, false},
		{"Enter a moment later", 2 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := quitTestWorkspace(t)
			c := newTypingClock(t)
			w.palette.Open()
			for _, r := range "quit marshal and stop" {
				w.palette.HandleKey(runeKey(r))
			}
			at := c.now.Add(3 * time.Second)
			if w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: at}) {
				t.Fatal("the palette's quit stopped everything without asking")
			}
			if !strings.Contains(quitAnswer(w)+quitOutput(w), "Stop everything?") {
				t.Fatalf("the palette's quit did not ask: %q", quitAnswer(w))
			}
			if got := w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: at.Add(tc.after)}); got != tc.stops {
				t.Fatalf("%s: stopped=%v, want %v", tc.name, got, tc.stops)
			}
		})
	}
}

// A command typed in one go (/view classic, Enter) opens the command line
// with its / and reaches it; the same / inside typed text is typed.
func TestSlashStartsACommandTypedInOneGo(t *testing.T) {
	ctx := context.Background()
	w := quitTestWorkspace(t)
	at := time.Now()
	if w.boardTypingKey(KeyEvent{Type: KeyRune, Rune: '/', At: at, Burst: true}) {
		t.Fatal("a / starting a command typed in one go was dropped as typing")
	}
	w = quitTestWorkspace(t)
	w.typing.lastAt, w.typing.lastRune, w.typing.lastOff = at, 't', true
	if w.boardTypingKey(KeyEvent{Type: KeyRune, Rune: '/', At: at.Add(80 * time.Millisecond), Burst: true}) {
		t.Fatal("a / right after text written to the Marshal was dropped as typing")
	}
	w = quitTestWorkspace(t)
	w.typing.lastAt, w.typing.lastRune = at, 'j'
	if !w.boardTypingKey(KeyEvent{Type: KeyRune, Rune: '/', At: at.Add(80 * time.Millisecond)}) {
		t.Fatal("a / close behind a key the Board took was not typed")
	}
	w = quitTestWorkspace(t)
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'h', At: at, Burst: true})
	if !w.boardTypingKey(KeyEvent{Type: KeyRune, Rune: '/', At: at.Add(50 * time.Millisecond), Burst: true}) {
		t.Fatal("a / inside typed text was not typed")
	}
}
