package device

import (
	"io"
	"strings"
	"testing"
	"time"
)

// A paste that stalls or is very long never becomes an Enter, which would send.
func TestCutPaste(t *testing.T) {
	long := strings.Repeat("line\r", pasteMost/5+100)
	for name, chunks := range map[string][]string{
		"stalled": {pasteStart + "text\r", "", "more\rte\xc3", "\xa9xt\r\x1b[20", "1~x"},
		"single":  {pasteStart + "first", "", "x", "\rsecond", "\x1b[20", "", "1~x"},
		"long":    {pasteStart + long, long + pasteEnd + "x"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in, keys := io.Pipe()
			d := Attach(in, io.Discard, 80, 24)
			defer d.Close()
			go func() {
				for _, chunk := range chunks {
					if chunk == "" {
						time.Sleep(1200 * time.Millisecond) // longer than a paste may stall
						continue
					}
					_, _ = io.WriteString(keys, chunk)
				}
				keys.Close()
			}()
			var pasted strings.Builder
			for e := range d.Events() {
				switch e.Kind {
				case Pasted:
					pasted.WriteString(e.Text)
				case Resized:
				case Typed:
					if e.Text != "x" {
						t.Fatalf("typed %q", e.Text)
					}
				case Ended:
					want := strings.TrimSuffix(strings.Join(chunks, ""), pasteEnd+"x")
					if got := pasted.String(); got != strings.TrimPrefix(want, pasteStart) {
						t.Fatalf("pasted %d bytes, not the %d sent", len(got), len(want))
					}
					return
				default:
					t.Fatalf("a paste became the event %d", e.Kind)
				}
			}
		})
	}
}

func TestAnotherPasteRecoversLostEnd(t *testing.T) {
	d := newDevice(io.Discard)
	defer d.Close()
	chunks := make(chan []byte, 3)
	chunks <- []byte(pasteStart + strings.Repeat("a", pasteMost))
	chunks <- []byte("\r\x1b[20")
	chunks <- []byte("0~more" + pasteEnd + "x")
	close(chunks)
	d.pump(chunks)
	var text strings.Builder
	for {
		e := <-d.Events()
		switch e.Kind {
		case Pasted:
			text.WriteString(e.Text)
		case Typed:
			if e.Text != "x" || !strings.HasSuffix(text.String(), "\rmore") {
				t.Fatal("lost paste text")
			}
			return
		default:
			t.Fatalf("unexpected event %d", e.Kind)
		}
	}
}

func TestKeysAndMouse(t *testing.T) {
	for b, kind := range controls {
		if e, n := parse([]byte{b}); e.Kind != kind || n != 1 {
			t.Errorf("control %d: %v", b, e)
		}
	}
	for seq, kind := range sequences {
		in := "\x1b[" + seq
		for i := 1; i < len(in); i++ {
			if _, n := parse([]byte(in[:i])); n != 0 {
				t.Errorf("incomplete key %q", in[:i])
			}
		}
		if e, n := parse([]byte(in)); e.Kind != kind || n != len(in) {
			t.Errorf("%q: %v", in, e)
		}
	}
	for seq, kind := range map[string]Kind{"0;2;3M": Click, "4;2;3M": Click, "0;2;3m": Ignored, "32;2;3M": Ignored, "64;2;3M": WheelUp, "65;2;3M": WheelDown, "0;0;3M": Ignored, "1;2;3M": Ignored} {
		in := "\x1b[<" + seq
		if e, n := parse([]byte(in)); n != len(in) || e.Kind != kind || kind != Ignored && (e.X != 1 || e.Y != 2) {
			t.Errorf("%q: %v", in, e)
		}
	}
}

// An incomplete frame cannot be used as the basis of the next update.
type shortOutput struct{ strings.Builder }

func (out *shortOutput) WriteString(s string) (int, error) {
	if out.Len() == 0 {
		return out.Builder.WriteString(s[:len(s)/2])
	}
	return out.Builder.WriteString(s)
}

func TestIncompleteFrameIsRedrawn(t *testing.T) {
	out := &shortOutput{}
	d := newDevice(out)
	defer d.Close()
	for range 2 {
		d.Paint([]string{"first", "last"}, 10, 1, 1)
	}
	if !strings.Contains(out.String(), "last") {
		t.Fatal("the incomplete frame was cached")
	}
}

type cutWriter struct {
	left int
	strings.Builder
}

func (w *cutWriter) Write(p []byte) (int, error) {
	n := min(w.left, len(p))
	w.left -= n
	w.Builder.Write(p[:n])
	if n < len(p) {
		return n, io.ErrShortWrite
	}
	return n, nil
}

func (w *cutWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func TestInterruptedSignals(t *testing.T) {
	for cut := range len("\x1b[22;0t\x1b]0;Waiting\a") {
		out := &cutWriter{left: cut}
		d := newDevice(out)
		d.knows.Titles, d.knows.Notices = true, true
		d.Title("Waiting")
		if d.Notice("Waiting") {
			t.Error("reported a failed notice as delivered")
		}
		out.left = 100
		d.Title("Waiting")
		if !strings.Contains(out.String(), "Waiting\a") {
			t.Fatal("failed title was cached")
		}
		d.Close()
	}
}

func TestInputStream(t *testing.T) {
	input := "Ў\x01\x03\x05\x08\n\x0b\r\x17\x7f\x1b\r\x1b\n\x1bb\x1bf\x1b\x7f" +
		"\x1b[A\x1b[B\x1b[C\x1b[D\x1b[H\x1b[1~\x1b[F\x1b[4~\x1b[5~\x1b[6~\x1b[3~" +
		"\x1b[1;5D\x1b[1;3D\x1b[1;5C\x1b[1;3C\x1b[I\x1b[O\x1b[13;2u\x1b[27;2;13~" +
		"\x1b[<0;15;2M\x1b[<0;15;2m\x1b[<64;1;1M\x1b[<65;1;1M\x1b[200~a\rb\x1b[201~\x1bz"
	d := Attach(strings.NewReader(input), io.Discard, 80, 24)
	defer d.Close()
	for i, want := range []Kind{
		Resized, Typed, Home, Interrupt, End, Backspace, NewLine, Menu, Enter, DeleteWord, Backspace,
		NewLine, NewLine, WordLeft, WordRight, DeleteWord, Up, Down, Right, Left, Home, Home, End, End,
		PageUp, PageDown, Delete, WordLeft, WordLeft, WordRight, WordRight, LookedAt, LookedAway,
		NewLine, NewLine, Click, WheelUp, WheelDown, Pasted, Escape, Typed, Ended,
	} {
		got := <-d.Events()
		if got.Kind != want || want == Click && (got.X != 14 || got.Y != 1) || want == Pasted && got.Text != "a\rb" {
			t.Fatalf("event %d: got %+v, want kind %d", i, got, want)
		}
	}
}

func TestFrameRecoveryAtEveryByte(t *testing.T) {
	rows := []string{"Ҷ", "👩🏽‍💻", "Last"}
	var whole strings.Builder
	d := newDevice(&whole)
	d.Paint(rows, 10, 0, 1)
	frame := whole.String()
	d.Close()
	for i := range len(frame) {
		out := &cutWriter{left: i}
		d := newDevice(out)
		d.Paint(rows, 10, 0, 1)
		out.left = len(frame)
		d.Paint(rows, 10, 0, 1)
		if !strings.HasSuffix(out.String(), frame) {
			t.Fatalf("incomplete redraw after byte %d", i)
		}
		d.Close()
	}
}
