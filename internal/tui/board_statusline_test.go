//go:build linux

package tui

import (
	"context"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/testutil/ptyharness"
)

// TestOneFrameOnARealTerminal drives the chat beside the Board on a terminal
// of its own: the keyboard moves between them by click, by key and by a key
// that arrives in two parts, a paste stays text, the frame follows a resize,
// and a program told to end leaves no mode switched on.
func TestOneFrameOnARealTerminal(t *testing.T) {
	if os.Getenv("MARSHAL_TEST_FRAME_CHILD") == "1" {
		w := emptyBoardWorkspace(t)
		w.terminal = NewTerminal(os.Stdin, os.Stdout)
		w.uiEvents = make(chan func(), 64)
		withDrawnChat(t, w)
		if err := w.runRawTerminal(context.Background()); err != nil {
			t.Fatal(err)
		}
		return
	}
	term := ptyharness.Start(t, ptyharness.Options{Cols: 140, Rows: 40, Timeout: 20 * time.Second,
		Env: append(os.Environ(), "MARSHAL_TEST_FRAME_CHILD=1", "MARSHAL_WEB_OPEN=0",
			// Over a network a cut key gets longer to arrive; a busy machine needs it.
			"SSH_CONNECTION=test")},
		os.Args[0], "-test.run=^TestOneFrameOnARealTerminal$")
	focus := func(side string) {
		t.Helper()
		term.WaitFor("keyboard on "+side, func(s string) bool {
			rows := strings.Split(s, "\n")
			return len(rows) > 1 && strings.Contains(rows[1], "KEYS HERE "+side)
		})
	}
	// Exercise split chat on the explicit Board view.
	term.WaitText("TYPE")
	term.Type("/view board\r")
	focus("BOARD")
	term.Type("\x1b[<0;10;10M", "\x1b[<0;10;10m")
	focus("MARSHAL CHAT")
	term.Type("\x1b[200~pasted \x1b[<0;120;10M text\x1b[201~")
	term.WaitText("text")
	focus("MARSHAL CHAT")
	term.Type("\x1b[1;3C")
	focus("BOARD")
	term.Type("\x1b")
	time.Sleep(10 * time.Millisecond)
	term.Type("[1;3D")
	focus("MARSHAL CHAT")
	term.Type("\x1b[<0;120;2M")
	focus("BOARD")
	term.Resize(110, 30)
	term.WaitFor("the frame at its new width", func(s string) bool {
		rows := strings.Split(s, "\n")
		return len(rows) == 30 && strings.Index(rows[1], "│") > 0 && []rune(rows[1])[49] == '│'
	})
	if len(term.ModesOn()) == 0 {
		t.Fatal("no terminal mode is on while the frame is shown")
	}
	if err := syscall.Kill(term.Identity().PID, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := term.Exit(); code != 0 {
		t.Fatalf("exit code %d; the screen shows:\n%s", code, term.Text())
	}
	if on := term.ModesOn(); len(on) != 0 {
		t.Fatalf("terminal modes left on: %v", on)
	}
}

// TestKeysWaitForTheirRest: a lone ESC is Escape once nothing follows, a cut
// sequence is never typed, and a paste without its end neither blocks the keys
// after it nor passes for a whole one.
func TestKeysWaitForTheirRest(t *testing.T) {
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
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		event, err := term.ReadKeyContext(ctx)
		if err != nil {
			t.Fatalf("after %q: %v", in, err)
		}
		return event
	}
	if e := key("\x1b"); e.Type != KeyEsc {
		t.Fatalf("lone ESC: %+v", e)
	}
	if e := key("\x1b[<0;1"); e.Type != KeyUnknown {
		t.Fatalf("cut mouse report: %+v", e)
	}
	if e := key("\x1b[200~half a paste"); e.Type != KeyPaste || e.Paste != "half a paste" || !e.PasteCut {
		t.Fatalf("paste without an end: %+v", e)
	}
	if e := key("x"); e.Type != KeyRune || e.Rune != 'x' {
		t.Fatalf("key after it: %+v", e)
	}
}

func TestModelDisplayName(t *testing.T) {
	for id, want := range map[string][2]string{
		"gpt-6.1-sol":                {"GPT-6.1-Sol", "6.1-Sol"},
		"gpt-5.1-codex-max":          {"GPT-5.1-Codex-Max", "5.1-Codex-Max"},
		"claude-opus-5-5":            {"Claude Opus 5.5", "Opus 5.5"},
		"claude-sonnet-4-5-20250929": {"Claude Sonnet 4.5", "Sonnet 4.5"},
		"o3":                         {"o3", "o3"},
		"":                           {"", ""},
		"gpt-6; rm -rf":              {"GPT-6rm-Rf", "6rm-Rf"},
		// The provider/model separator stays.
		"opencode/deepseek-v4.1-flash-free": {"opencode/deepseek-v4.1-flash-free", "opencode/deepseek-v4.1-flash-free"},
	} {
		long, short := modelDisplayName(id)
		if long != want[0] || short != want[1] {
			t.Errorf("%q: got %q/%q, want %q/%q", id, long, short, want[0], want[1])
		}
	}
}

func waitFor(t *testing.T, ok func() bool, why ...func() string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			msg := "timed out"
			for _, w := range why {
				msg += "\n" + w()
			}
			t.Fatal(msg)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
