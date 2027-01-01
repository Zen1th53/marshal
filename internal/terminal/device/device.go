package device

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device/ability"
	"github.com/Zen1th53/marshal/internal/terminal/device/signals"
)

// ErrNoTerminal says that input or output is not an interactive terminal.
var ErrNoTerminal = errors.New("the terminal window needs an interactive terminal")

const (
	modesOn  = "\x1b[?1049h\x1b[?2004h\x1b[?1000h\x1b[?1006h\x1b[?1004h"
	modesOff = "\x1b[?1004l\x1b[?1006l\x1b[?1000l\x1b[?2004l\x1b[0m\x1b[?25h\x1b[?1049l"
)

// Device is a terminal that was taken over.
type Device struct {
	out      io.Writer
	events   chan Event
	ctx      context.Context
	stop     context.CancelFunc
	reader   sync.WaitGroup
	giveBack func()
	once     sync.Once

	cols, rows int
	painted    []string
	cursor     [2]int

	knows      signals.Knows
	titleSaved bool
	title      string // as it was set last
}

// Ability is what a terminal can show.
type Ability = ability.Ability

// Abilities reads from the environment what the terminal can show.
func Abilities() Ability { return ability.Of(os.Getenv) }

// Attach works on plain streams of a given size: no terminal is needed.
func Attach(in io.Reader, out io.Writer, cols, rows int) *Device {
	d := newDevice(out)
	fmt.Fprint(out, modesOn)
	d.start(cols, rows, func(chunks chan<- []byte) {
		for {
			buf := make([]byte, 4096)
			n, err := in.Read(buf)
			if n > 0 && !give(d.ctx, chunks, buf[:n]) || err != nil {
				return
			}
		}
	})
	return d
}

func newDevice(out io.Writer) *Device {
	d := &Device{out: out, events: make(chan Event, 64), giveBack: func() {}}
	d.ctx, d.stop = context.WithCancel(context.Background())
	return d
}

func (d *Device) start(cols, rows int, read func(chan<- []byte)) {
	d.Resize(cols, rows)
	chunks := make(chan []byte)
	d.reader.Add(1)
	go func() {
		defer d.reader.Done()
		defer close(chunks)
		read(chunks)
	}()
	go d.pump(chunks)
}

// Events is everything that happens at the terminal, the size first.
func (d *Device) Events() <-chan Event { return d.events }

// Resize tells the window a new size.
func (d *Device) Resize(cols, rows int) {
	give(d.ctx, d.events, Event{Kind: Resized, Cols: cols, Rows: rows})
}

// Close gives the terminal back. Calling it again changes nothing.
func (d *Device) Close() {
	d.once.Do(func() {
		d.stop()
		if d.titleSaved {
			fmt.Fprint(d.out, signals.TitleBack)
		}
		fmt.Fprint(d.out, modesOff)
		d.giveBack()
	})
}

// Paint writes the rows that changed and puts the cursor on a cell counted from
// 0; a negative column hides it.
func (d *Device) Paint(rows []string, cols, cursorX, cursorY int) {
	if cols != d.cols || len(rows) != d.rows {
		d.cols, d.rows, d.painted = cols, len(rows), nil
	}
	cursor := [2]int{cursorX, cursorY}
	if d.painted != nil && cursor == d.cursor && slices.Equal(rows, d.painted) {
		return
	}
	var frame strings.Builder
	// The terminal holds what it shows between the two 2026 marks, where it
	// knows them, and passes over them where it does not.
	frame.WriteString("\x1b[?2026h\x1b[?25l")
	if d.painted == nil {
		frame.WriteString("\x1b[0m\x1b[2J")
	}
	for i, row := range rows {
		if d.painted == nil || d.painted[i] != row {
			// Erased first: after a full row the cursor still stands on its last cell.
			fmt.Fprintf(&frame, "\x1b[%d;1H\x1b[2K%s", i+1, row)
		}
	}
	if cursorX >= 0 {
		fmt.Fprintf(&frame, "\x1b[%d;%dH\x1b[?25h", cursorY+1, cursorX+1)
	}
	frame.WriteString("\x1b[?2026l")
	if n, err := io.WriteString(d.out, frame.String()); err != nil || n != frame.Len() {
		d.painted = nil
		return
	}
	d.painted, d.cursor = slices.Clone(rows), cursor
}

// Title sets the title of the terminal's tab. Close brings the old one back.
func (d *Device) Title(text string) {
	if !d.knows.Titles || text == "" || text == d.title {
		return
	}
	if !d.titleSaved {
		d.titleSaved = d.writeSignal(signals.KeepTitle)
		if !d.titleSaved {
			return
		}
	}
	d.title = ""
	if d.writeSignal(signals.Title(text)) {
		d.title = text
	}
}

func (d *Device) writeSignal(s string) bool {
	n, err := io.WriteString(d.out, s)
	return err == nil && n == len(s)
}

// Notice reports whether a notice was written to the terminal.
func (d *Device) Notice(text string) bool {
	return d.knows.Notices && d.writeSignal(signals.Notice(text))
}

// Bell rings the terminal, which most of them also show on their icon.
func (d *Device) Bell() { fmt.Fprint(d.out, signals.Bell) }

// Copy asks the terminal to put a text on the clipboard. It does not tell
// whether it has.
func (d *Device) Copy(text string) { fmt.Fprint(d.out, signals.Copy(text)) }

// pump turns the bytes that arrive into events.
func (d *Device) pump(chunks <-chan []byte) {
	quiet := 30 * time.Millisecond
	if os.Getenv("SSH_CONNECTION") != "" {
		quiet = 100 * time.Millisecond // the bytes of one key arrive further apart
	}
	var buf []byte
	pasting := false
	cutPaste := func() {
		buf = buf[len(pasteStart):]
		pasting = true
	}
	take := func(event Event, n int) {
		buf = buf[n:]
		if event.Kind != Ignored {
			give(d.ctx, d.events, event)
		}
	}
	for {
		for len(buf) > 0 {
			if pasting {
				text, n, over := restOfPaste(buf)
				pasting = !over
				if text != "" {
					take(Event{Kind: Pasted, Text: text}, 0)
				}
				buf = buf[n:]
				if n == 0 {
					break
				}
				continue
			}
			event, n := parse(buf)
			if n == 0 {
				if bytes.HasPrefix(buf, []byte(pasteStart)) && len(buf) > pasteMost {
					cutPaste()
					continue
				}
				break
			}
			take(event, n)
		}
		var undecided <-chan time.Time
		if !pasting && len(buf) > 0 {
			wait := quiet
			if bytes.HasPrefix(buf, []byte(pasteStart)) || bytes.HasPrefix(buf, []byte(groundStart)) {
				wait = time.Second
			}
			undecided = time.After(wait)
		}
		select {
		case <-d.ctx.Done():
			return
		case <-undecided:
			if bytes.HasPrefix(buf, []byte(pasteStart)) {
				cutPaste()
			} else {
				take(giveUp(buf))
			}
		case chunk, open := <-chunks:
			if !open {
				give(d.ctx, d.events, Event{Kind: Ended})
				return
			}
			buf = append(buf, chunk...)
		}
	}
}

func give[T any](ctx context.Context, to chan<- T, value T) bool {
	select {
	case to <- value:
		return true
	case <-ctx.Done():
		return false
	}
}
