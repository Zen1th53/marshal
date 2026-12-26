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
