package tui

import (
	"bytes"
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

// What still comes of a paste that stalled is text, never a row of keys, and a
// single key after it is a key again.
func TestRestOfAStalledPasteIsText(t *testing.T) {
	r, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer wr.Close()
	term := NewTerminal(r, nil)
	key := func(in string) KeyEvent {
		t.Helper()
		if in != "" {
			if _, err := wr.WriteString(in); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		event, err := term.ReadKeyContext(ctx)
		if err != nil {
			t.Fatalf("after %q: %v", in, err)
		}
		return event
	}
	if e := key("\x1b[200~first "); e.Type != KeyPaste || !e.PasteCut {
		t.Fatalf("the stalled part: %+v", e)
	}
	if e := key("q\ry second"); e.Type != KeyPaste || e.Paste != "q\ry second" {
		t.Fatalf("the part after the silence: %+v", e)
	}
	if e := key(" end\x1b[201~x"); e.Type != KeyPaste || e.Paste != " end" || e.PasteCut {
		t.Fatalf("the end: %+v", e)
	}
	if e := key(""); e.Type != KeyRune || e.Rune != 'x' {
		t.Fatalf("the key after the paste: %+v", e)
	}
	key("\x1b[200~lost end")
	if e := key("q"); e.Type != KeyRune || e.Rune != 'q' {
		t.Fatalf("a key after a paste without an end: %+v", e)
	}
}

// A frame that was cut leaves the terminal holding what it shows, so giving it
// back ends the frame first.
func TestTerminalIsGivenBackAfterACutFrame(t *testing.T) {
	var out bytes.Buffer
	term := NewTerminal(nil, &out)
	term.EnterAltScreen()
	(&Screen{term: term, sync: true}).Render([]string{"text"}, 10, 1, 1, 1)
	out.Reset()
	term.handBack()
	if got := out.String(); !strings.HasPrefix(got, synchronizedEnd) || !strings.Contains(got, altScreenOff) {
		t.Fatalf("given back with %q", got)
	}
}

// A crash in work beside the screen gives the terminal back before the program
// ends.
func TestCrashBesideTheScreenGivesTheTerminalBack(t *testing.T) {
	back := make(chan struct{})
	l := workerLifecycle{crashed: func() { close(back) }}
	if !l.start(t.Context(), nil, func(context.Context) {}) {
		t.Fatal("not started")
	}
	l.wg.Wait()
	select {
	case <-back:
		t.Fatal("given back without a crash")
	default:
	}
	// Goexit unwinds like a panic and does not end the test program.
	l.start(t.Context(), nil, func(context.Context) { runtime.Goexit() })
	select {
	case <-back:
	case <-time.After(10 * time.Second):
		t.Fatal("not given back")
	}
}
