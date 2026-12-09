package tui

import (
	"context"
	"fmt"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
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
// Typed at up to a key every 600 ms it also runs no card action at all and
// leaves no palette open (TestTypedWordOfBoardKeysRunsNoCardAction has the
// short words of Board keys).
func TestTypedSentencesNeverStopOrQuit(t *testing.T) {
	type setup struct {
		name string
		// make returns the workspace and what it ran: stops only, or (all)
		// any command.
		make func(t *testing.T) (*Workspace, func(all bool) string)
	}
	setups := []setup{
		{"work running in tmux", func(t *testing.T) (*Workspace, func(bool) string) {
			w := quitTestWorkspace(t)
			log := quitFakeTmux(t, w, `100\t/dev/ttys001\n`)
			addQuitTestWorker(w)
			return w, func(bool) string {
				got := readLog(t, log)
				if strings.Contains(got, "kill-") {
					return "tmux: " + got
				}
				return ""
			}
		}},
		{"only the Marshal chat open", func(t *testing.T) (*Workspace, func(bool) string) {
			w := quitTestWorkspace(t)
			// A sentence that starts with s writes to the Marshal; its
			// delivery runs as a worker, stopped with the test so it does
			// not reach a later test's tmux.
			t.Cleanup(func() { w.workers.stop(); w.workers.wg.Wait() })
			w.tmuxMu.Lock()
			w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", provider: "codex", paneID: "%3", state: "running"}
			w.tmuxMu.Unlock()
			return w, func(bool) string { return "" }
		}},
		{"paused run, card in focus", func(t *testing.T) (*Workspace, func(bool) string) {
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
			return w, func(all bool) string {
				if slices.Contains(*ran, "/marshal stop") || all && len(*ran) > 0 {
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
					// Up to a key every 600 ms nothing runs at all, except y:
					// alone for keySettle it is the From-you line's one-key
					// safe action, by design.
					all := gap < typingSpaceGap && !(gap >= keySettle && strings.ContainsRune(text, 'y'))
					if why := stopped(all); why != "" {
						t.Fatalf("typing %q stopped work: %s", text, why)
					}
					if kind, _ := w.quitAsking(); kind == quitAskStopSure {
						t.Fatalf("typing %q left stop everything armed", text)
					}
					if gap < typingSpaceGap && w.palette.IsOpen() {
						t.Fatalf("typing %q opened the palette", text)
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
		{"Enter 900 ms later", 900 * time.Millisecond, KeyEvent{Type: KeyEnter}, true},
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
		says  string
	}{
		{"x again", runeKey('x'), 2 * time.Second, false, "Run not stopped"},
		{"Enter at once", KeyEvent{Type: KeyEnter}, 200 * time.Millisecond, false, "That Enter came too soon, so the run was not stopped"},
		{"Enter in a burst", KeyEvent{Type: KeyEnter, Burst: true}, 2 * time.Second, false, "Typing does nothing"},
		// Within a second of x, but past confirmPause: the stop's own
		// question judges it, not the typed-word rule.
		{"Enter 900 ms later", KeyEvent{Type: KeyEnter}, 900 * time.Millisecond, true, ""},
		{"Enter a moment later", KeyEvent{Type: KeyEnter}, 2 * time.Second, true, ""},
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
			if !strings.Contains(dvOutput(w), tc.says) {
				t.Fatalf("%s: answer %q, want %q", tc.name, dvOutput(w), tc.says)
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
// through uiEvents, as the raw loop runs them: a lone q asks and a
// deliberate Enter quits, a q with a letter right after it does nothing.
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
	if kind, _ := w.quitAsking(); kind != quitAskQuit || w.commandExitRequested() {
		t.Fatalf("a lone q with nothing open did not ask once keySettle passed: %v", kind)
	}
	if !w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: time.Now().Add(confirmPause)}) {
		t.Fatal("a deliberate Enter on the quit question did not quit")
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
			if !tc.stops && !strings.Contains(quitAnswer(w)+quitOutput(w), "That Enter came too soon") {
				t.Fatalf("%s: answer %q", tc.name, quitAnswer(w)+quitOutput(w))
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

// A short word of keys the Board takes, ended by Enter, runs nothing: o
// focused the waiting card and the Enter ending the word ran its action
// ("do" then Enter reassigned a paused run's tasks and resumed it).
func TestTypedWordOfBoardKeysRunsNoCardAction(t *testing.T) {
	for _, gap := range []time.Duration{0, 90 * time.Millisecond, 160 * time.Millisecond, 300 * time.Millisecond, 600 * time.Millisecond} {
		for _, text := range []string{"do\n", "o\n", "d\n", "ok\n", "go\n", "xo\n", "k\n", "j\n", "jk\n", "kk now\n", "k do it\n"} {
			for _, focused := range []bool{false, true} {
				name := fmt.Sprintf("%s/%s/focused=%v", gap, strings.TrimSpace(text), focused)
				t.Run(name, func(t *testing.T) {
					ran := dvStopRecorder(t)
					w, _ := dvPausedWorkspace(t)
					w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
					w.tmuxMu.Lock()
					w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", provider: "codex", paneID: "%3", state: "running"}
					w.tmuxMu.Unlock()
					dvWaitPaused(t, w)
					if focused && (!dvKey(w, 'o') || w.boardUI.decisionFocus != focusPaused) {
						t.Fatalf("o did not focus the paused card: %q", w.boardUI.decisionFocus)
					}
					c := newTypingClock(t)
					c.advance(c.now.Add(5 * time.Second))
					if typeOnBoard(w, c, text, gap) {
						t.Fatalf("typing %q quit Marshal", text)
					}
					if len(*ran) != 0 {
						t.Fatalf("typing %q ran %q", text, *ran)
					}
					if w.palette.IsOpen() {
						t.Fatalf("typing %q opened the palette", text)
					}
				})
			}
		}
	}
}

// j and k move through a list: one right behind another, or an Enter right
// behind them with no card focused, is not typing, and one inside the hold
// does not extend it. Before, j then k 120 ms apart locked the Board's keys
// for a second, and each further key pressed in that second extended it. A
// Space right behind them is still typing ("kk now" would open the
// palette).
func TestNavigationKeysAreNotTyping(t *testing.T) {
	at := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	key := func(r rune, d time.Duration) KeyEvent { return KeyEvent{Type: KeyRune, Rune: r, At: at.Add(d)} }
	w := quitTestWorkspace(t)
	for i, ev := range []KeyEvent{key('j', 0), key('k', 120*time.Millisecond), key('j', 200*time.Millisecond)} {
		if w.boardTypingKey(ev) {
			t.Fatalf("navigation key %d (%q) was taken as typing", i, ev.Rune)
		}
	}
	if !w.boardTypingKey(key(' ', 500*time.Millisecond)) {
		t.Fatal("a Space right after k was not typed")
	}
	w = quitTestWorkspace(t)
	w.boardTypingKey(key('j', 0))
	if w.boardTypingKey(KeyEvent{Type: KeyEnter, At: at.Add(150 * time.Millisecond)}) {
		t.Fatal("Enter right after j was taken as typing")
	}

	// A word that ends in k is still a word: its Enter is typed.
	w = quitTestWorkspace(t)
	w.boardTypingKey(key('o', 0))
	w.boardTypingKey(key('k', 300*time.Millisecond))
	if !w.boardTypingKey(KeyEvent{Type: KeyEnter, At: at.Add(600 * time.Millisecond)}) {
		t.Fatal("the Enter ending \"ok\" was not typed")
	}

	// Typed text holds the keys for typingHold after the last typed
	// letter; j and k inside it are dropped and do not extend it.
	w = quitTestWorkspace(t)
	w.boardTypingKey(key('h', 0))
	if !w.boardTypingKey(key('e', 50*time.Millisecond)) {
		t.Fatal("a letter right behind another was not typed")
	}
	hold := w.typing.holdUntil
	for _, d := range []time.Duration{300, 500, 700, 900} {
		if !w.boardTypingKey(key('j', d*time.Millisecond)) {
			t.Fatalf("j at %dms inside the hold was not dropped", d)
		}
	}
	if !w.typing.holdUntil.Equal(hold) {
		t.Fatalf("j inside the hold extended it from %v to %v", hold, w.typing.holdUntil)
	}
	if w.boardTypingKey(key('j', 1100*time.Millisecond)) {
		t.Fatal("j after the hold ended was still dropped")
	}
	// A letter inside the hold is more text: it extends it.
	w = quitTestWorkspace(t)
	w.boardTypingKey(key('h', 0))
	w.boardTypingKey(key('e', 50*time.Millisecond))
	w.boardTypingKey(key('l', 600*time.Millisecond))
	if want := at.Add(1600 * time.Millisecond); !w.typing.holdUntil.Equal(want) {
		t.Fatalf("a letter inside the hold left it at %v, want %v", w.typing.holdUntil, want)
	}
}

// A settled key acts only where it was pressed: any other key in
// keySettle (Esc, an arrow, Ctrl+C), a click, or a change of what the Board
// shows cancels it. Before, q then Esc still quit.
func TestSettledKeyCancelledByAnyKeyOrMove(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		then func(w *Workspace, at time.Time)
	}{
		{"Esc", func(w *Workspace, at time.Time) { w.handleTerminalKey(ctx, KeyEvent{Type: KeyEsc, At: at}) }},
		{"an arrow", func(w *Workspace, at time.Time) { w.handleTerminalKey(ctx, KeyEvent{Type: KeyDown, At: at}) }},
		{"Ctrl+C", func(w *Workspace, at time.Time) { w.handleTerminalKey(ctx, KeyEvent{Type: KeyCtrlC, At: at}) }},
		{"a click", func(w *Workspace, at time.Time) {
			w.handleTerminalKey(ctx, KeyEvent{Type: KeyMouse, MouseButton: 0, MouseColumn: 1, MouseRow: 1, At: at})
		}},
		{"another page", func(w *Workspace, at time.Time) { w.boardUI.homePage = "run" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := quitTestWorkspace(t)
			c := newTypingClock(t)
			at := c.now.Add(time.Second)
			c.advance(at)
			if w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'q', At: at}) {
				t.Fatal("q quit at once")
			}
			at = at.Add(100 * time.Millisecond)
			c.advance(at)
			tc.then(w, at)
			c.advance(at.Add(2 * time.Second))
			if w.commandExitRequested() {
				t.Fatalf("q then %s quit", tc.name)
			}
		})
	}
	// Alone, q asks once keySettle passed, even with nothing open: an Enter
	// too soon stays, a deliberate one quits.
	w := quitTestWorkspace(t)
	c := newTypingClock(t)
	at := c.now.Add(time.Second)
	c.advance(at)
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'q', At: at})
	c.advance(at.Add(keySettle + 100*time.Millisecond))
	if w.commandExitRequested() {
		t.Fatal("a lone q quit without asking")
	}
	if w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: c.now}) || w.commandExitRequested() {
		t.Fatal("an Enter right after the question quit")
	}
	if !strings.Contains(quitOutput(w), "too soon") {
		t.Fatalf("footer %q", quitOutput(w))
	}
	at = c.now.Add(time.Second)
	c.advance(at)
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'q', At: at})
	c.advance(at.Add(2 * time.Second))
	if !w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: c.now}) {
		t.Fatal("a deliberate Enter on the quit question did not quit")
	}
}

// A Space right behind j or k is typed text, as behind any letter: "kk now"
// typed at 600 ms a key must not open the palette for the rest of the
// sentence, which its Enter would then run.
func TestSpaceAfterNavigationKeyOpensNoPalette(t *testing.T) {
	for _, gap := range []time.Duration{90 * time.Millisecond, 160 * time.Millisecond, 300 * time.Millisecond, 600 * time.Millisecond} {
		for _, text := range []string{"k do it\n", "k thanks\n", "j ok\n", "kk now\n"} {
			t.Run(gap.String()+"/"+strings.TrimSpace(text), func(t *testing.T) {
				w := quitTestWorkspace(t)
				c := newTypingClock(t)
				c.advance(c.now.Add(5 * time.Second))
				for _, r := range text {
					at := c.now.Add(gap)
					c.advance(at)
					ev := KeyEvent{Type: KeyRune, Rune: r, At: at}
					if r == '\n' {
						ev = KeyEvent{Type: KeyEnter, At: at}
					}
					w.handleTerminalKey(context.Background(), ev)
					if w.palette.IsOpen() {
						t.Fatalf("typing %q opened the palette at %q", text, r)
					}
				}
			})
		}
	}
}

// A sentence that starts with o, typed on the Board while a card waits, then
// an Enter a moment later: the o focused the card, but the next letter shows
// it was the first letter of a word, so the focus closes again and the Enter
// never reaches the card. Before, the paused card moved its tasks to another
// provider and resumed the run.
func TestTypedSentenceStartingWithODoesNotRunTheCard(t *testing.T) {
	for _, gap := range []time.Duration{160 * time.Millisecond, 250 * time.Millisecond, 600 * time.Millisecond} {
		for _, text := range []string{"ok go on", "on it", "open the plan", "ok stop this run"} {
			t.Run(fmt.Sprintf("%s at %s", text, gap), func(t *testing.T) {
				ran := dvStopRecorder(t)
				w, _ := dvPausedWorkspace(t)
				w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
				dvWaitPaused(t, w)
				ctx := context.Background()
				at := time.Now()
				for _, r := range text {
					w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: r, At: at})
					at = at.Add(gap)
				}
				if w.boardUI.decisionFocus != "" {
					t.Fatalf("the focus the typed o opened is still on %q", w.boardUI.decisionFocus)
				}
				w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: at.Add(1300 * time.Millisecond)})
				w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: at.Add(4 * time.Second)})
				if len(*ran) != 0 {
					t.Fatalf("typed %q then Enter ran %q", text, *ran)
				}
			})
		}
	}
}

// o pressed on its own, then Enter on the paused card: the first Enter only
// asks, and a second Enter a moment later does what the card says. Text
// typed on the focused card and ended with Enter does nothing.
func TestPausedCardEnterAsksFirst(t *testing.T) {
	ran := dvStopRecorder(t)
	w, _ := dvPausedWorkspace(t)
	w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
	dvWaitPaused(t, w)
	ctx := context.Background()
	at := time.Now()
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'o', At: at})
	if w.boardUI.decisionFocus != focusPaused {
		t.Fatalf("o did not focus the paused card: %q", w.boardUI.decisionFocus)
	}
	// Text typed on the focused card, then Enter after a pause.
	at = at.Add(3 * time.Second)
	for _, r := range "go on" {
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: r, At: at})
		at = at.Add(120 * time.Millisecond)
	}
	at = at.Add(1300 * time.Millisecond)
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: at})
	if len(*ran) != 0 {
		t.Fatalf("Enter after typed text ran %q", *ran)
	}
	if !strings.Contains(dvOutput(w), "Wait a moment, then ⏎ to") {
		t.Fatalf("the first Enter did not ask: %q", dvOutput(w))
	}
	// A letter instead of the second Enter takes the question back.
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'z', At: at.Add(2 * time.Second)})
	if len(*ran) != 0 || w.typing.ask != nil {
		t.Fatalf("a letter answered the question: ran %q", *ran)
	}
	at = at.Add(6 * time.Second)
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: at})
	w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: at.Add(2 * time.Second)})
	if !slices.Contains(*ran, "/marshal resume") {
		t.Fatalf("Enter, then Enter a moment later, ran %q", *ran)
	}
}

// typedChatTransport records what the Board sends to the Marshal chat.
type typedChatTransport struct {
	chattransport.Transport
	mu   sync.Mutex
	sent []string
}

func (r *typedChatTransport) Send(_ context.Context, t chattransport.Turn) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, t.Text)
	return nil
}
func (r *typedChatTransport) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sent)
}
func (r *typedChatTransport) Close() error      { return nil }
func (r *typedChatTransport) SessionID() string { return "" }

// changeCardWorkspace is a Board with an open Change card and a Marshal
// chat that records what it is sent.
func changeCardWorkspace(t *testing.T) (*Workspace, *typedChatTransport) {
	t.Helper()
	w := emptyBoardWorkspace(t)
	t.Cleanup(w.Close)
	t.Cleanup(func() { v2Cards.Delete(w) })
	w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
	tr := &typedChatTransport{}
	w.chat.mu.Lock()
	w.chat.tr = tr
	w.chat.mu.Unlock()
	t.Cleanup(func() {
		w.chat.mu.Lock()
		w.chat.tr = nil
		w.chat.mu.Unlock()
	})
	w.change.mu.Lock()
	w.change.card = &changeCard{runID: "run", notStarted: 1, at: time.Now()}
	w.change.mu.Unlock()
	return w, tr
}

// "ok" typed on the Board while a Change card waits, at any ordinary pace,
// with or without an Enter: the card stays and nothing is sent to the
// Marshal. Before, the k kept the old goal. Enter or k pressed on its own
// asks, and only a deliberate Enter a moment later does it.
func TestTypedOkDoesNotDiscardTheChangeCard(t *testing.T) {
	for _, gap := range []time.Duration{160 * time.Millisecond, 250 * time.Millisecond, 600 * time.Millisecond} {
		for _, text := range []string{"ok", "ok\n", "okay\n", "ok do it\n", "k\n", "keep going\n"} {
			t.Run(fmt.Sprintf("%q at %s", text, gap), func(t *testing.T) {
				w, tr := changeCardWorkspace(t)
				ctx := context.Background()
				at := time.Now()
				for _, r := range text {
					ev := KeyEvent{Type: KeyRune, Rune: r, At: at}
					if r == '\n' {
						ev = KeyEvent{Type: KeyEnter, At: at}
					}
					w.handleTerminalKey(ctx, ev)
					at = at.Add(gap)
				}
				// And an Enter after a pause, as after a finished thought.
				w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: at.Add(1300 * time.Millisecond)})
				w.commandWG.Wait()
				card := w.currentChange()
				if card == nil || card.applying {
					t.Fatalf("typed %q changed the card: %+v (footer %q)", text, card, dvOutput(w))
				}
				if got := tr.count(); got != 0 {
					t.Fatalf("typed %q sent the Marshal %q", text, tr.sent)
				}
			})
		}
	}
	for _, tc := range []struct {
		key  KeyEvent
		asks string
		done func(*Workspace) bool
	}{
		{KeyEvent{Type: KeyRune, Rune: 'k'}, "⏎ to keep the current goal", func(w *Workspace) bool { return w.currentChange() == nil }},
		{KeyEvent{Type: KeyEnter}, "⏎ to apply this change", func(w *Workspace) bool { c := w.currentChange(); return c != nil && c.applying }},
	} {
		w, tr := changeCardWorkspace(t)
		ctx := context.Background()
		at := time.Now()
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'o', At: at})
		at = at.Add(3 * time.Second)
		ev := tc.key
		ev.At = at
		w.handleTerminalKey(ctx, ev)
		if tc.done(w) || tr.count() != 0 || !strings.Contains(dvOutput(w), tc.asks) {
			t.Fatalf("the key acted at once or did not ask: footer %q, sent %q", dvOutput(w), tr.sent)
		}
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyEnter, At: at.Add(2 * time.Second)})
		w.commandWG.Wait()
		if !tc.done(w) {
			t.Fatalf("the key, then a deliberate Enter, did nothing: footer %q", dvOutput(w))
		}
	}
}

func TestManualYesAcceptsSeparateEnterAtHumanSpeed(t *testing.T) {
	w := &Workspace{}
	w.manualModeSeen.Store(true)
	at := time.Now()
	confirmed := false
	w.askKeyStep(KeyEvent{Type: KeyRune, Rune: 'y', At: at}, "build order-1", func() { confirmed = true })
	w.handleKeyAsk(KeyEvent{Type: KeyEnter, At: at.Add(time.Second)})
	if !confirmed {
		t.Fatal("a separate Enter after one second did not confirm")
	}
}

// On the Auto cards too, Enter a second after y does the step (v0.7.2
// trial: it took about 2.5 seconds; at 1 s "That Enter came too soon").
func TestAutoYesAcceptsSeparateEnterAfterOneSecond(t *testing.T) {
	w := &Workspace{}
	at := time.Now()
	confirmed := false
	w.askKeyStep(KeyEvent{Type: KeyRune, Rune: 'y', At: at}, "retry divide", func() { confirmed = true })
	w.handleKeyAsk(KeyEvent{Type: KeyEnter, At: at.Add(time.Second)})
	if !confirmed {
		t.Fatal("a separate Enter one second after y did not confirm on an Auto card")
	}
	confirmed = false
	w.askKeyStep(KeyEvent{Type: KeyRune, Rune: 'y', At: at}, "retry divide", func() { confirmed = true })
	w.handleKeyAsk(KeyEvent{Type: KeyEnter, At: at.Add(keySettle)})
	if confirmed {
		t.Fatal("an Enter as y settled confirmed")
	}
}

func TestManualRepeatedConfirmKeepsBoardFocus(t *testing.T) {
	w, _ := changeCardWorkspace(t)
	w.manualModeSeen.Store(true)
	at := time.Now()
	w.askKeyStep(KeyEvent{Type: KeyRune, Rune: 'y', At: at}, "build order-1", func() {})
	if !w.handleKeyAsk(KeyEvent{Type: KeyEnter, At: at.Add(time.Second)}) {
		t.Fatal("Enter did not answer the Board question")
	}
	w.handleHomeKey(KeyEvent{Type: KeyEnter, At: at.Add(1100 * time.Millisecond)})
	if w.nativeChatFocused() {
		t.Fatal("the confirmation's repeated Enter moved focus to the chat")
	}
}

// The answered question leaves the footer: after y and Enter confirmed the
// requirements, "Wait a moment, then ⏎ to confirm all · y keeps waiting"
// stayed under the Board.
func TestAnsweredKeyAskLeavesTheFooter(t *testing.T) {
	w := &Workspace{}
	at := time.Now()
	w.askKeyStep(KeyEvent{Type: KeyRune, Rune: 'y', At: at}, "confirm all", func() {})
	if !strings.Contains(w.state.LastOutput, "to confirm all") || w.boardUI.ackSeq == w.outputSeq.Load() {
		t.Fatalf("the question is not in the footer: %q", w.state.LastOutput)
	}
	w.handleKeyAsk(KeyEvent{Type: KeyEnter, At: at.Add(time.Second)})
	if w.boardUI.ackSeq != w.outputSeq.Load() {
		t.Fatalf("the answered question stayed in the footer: %q", w.state.LastOutput)
	}
}

// With MARSHAL_WEB_OPEN=0 the From-you line does not promise a browser:
// a shows the link there, and c on the card copies it.
func TestArchitectureHintWhenTheBrowserIsKeptClosed(t *testing.T) {
	t.Setenv("MARSHAL_WEB_OPEN", "0")
	if got := archOpenHint(); strings.Contains(got, "browser") || !strings.Contains(got, "link") {
		t.Fatalf("kept closed: %q", got)
	}
	t.Setenv("MARSHAL_WEB_OPEN", "")
	if got := archOpenHint(); got != "a opens it in the browser" {
		t.Fatalf("browser allowed: %q", got)
	}
}

// A revision waiting for the owner's Accept after an accepted one is the
// owner's turn: Home said "planning the tasks · nothing" while rev 3
// waited, and the owner was never asked.
func TestPendingRevisionIsNotPlanning(t *testing.T) {
	w := &Workspace{}
	w.arch.snap = archSnapshot{Loaded: true, Status: app.ArchitectureStatus{Exists: true, Accepted: true}}
	goal := model.GoalContract{ID: "GOAL-2", DesiredOutcome: "second goal"}
	if !w.planningNow(true, goal) {
		t.Fatal("fixture: an accepted architecture with a goal is planning")
	}
	w.gates.contract = &gateContract{ID: "django-project", Revision: 3}
	if w.planningNow(true, goal) {
		t.Fatal("a pending revision 3 still reads as planning the tasks")
	}
}
