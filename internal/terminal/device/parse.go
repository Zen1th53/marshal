package device

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Kind says what happened at the terminal.
type Kind int

const (
	Ignored Kind = iota
	Typed        // Text: one character
	Pasted       // Text: everything pasted at once
	Enter
	NewLine
	Backspace
	Delete
	DeleteWord
	Left
	Right
	Up
	Down
	WordLeft
	WordRight
	Home
	End
	PageUp
	PageDown
	Escape
	Interrupt // Ctrl+C
	Menu      // Ctrl+K
	Click     // X, Y: the left button went down on this cell, counted from 0
	WheelUp
	WheelDown
	LookedAt   // the terminal has the keyboard now
	LookedAway // another program has it
	Resized    // Cols, Rows
	Ground     // Light: the colour of the terminal's ground, which was asked for
	Ended      // the terminal is gone or the program was told to end
)

// Event is one thing that happened at the terminal.
type Event struct {
	Kind       Kind
	Text       string
	X, Y       int
	Cols, Rows int
	Light      bool
}

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
	pasteMost  = 1 << 20

	groundStart = "\x1b]11;"
	groundMost  = 64 // bytes of that answer
)

var controls = map[byte]Kind{
	0x01: Home, 0x03: Interrupt, 0x05: End, 0x08: Backspace, 0x0a: NewLine,
	0x0b: Menu, 0x0d: Enter, 0x17: DeleteWord, 0x7f: Backspace,
}

var sequences = map[string]Kind{
	"A": Up, "B": Down, "C": Right, "D": Left,
	"H": Home, "1~": Home, "F": End, "4~": End,
	"5~": PageUp, "6~": PageDown, "3~": Delete,
	"1;5D": WordLeft, "1;3D": WordLeft, "1;5C": WordRight, "1;3C": WordRight,
	"I": LookedAt, "O": LookedAway,
	"13;2u": NewLine, "27;2;13~": NewLine,
}

// parse reads the first event of b and says how many bytes it took: none when
// the rest of it has not arrived yet.
func parse(b []byte) (Event, int) {
	if b[0] == 0x1b {
		return parseEscape(b)
	}
	if kind, ok := controls[b[0]]; ok {
		return Event{Kind: kind}, 1
	}
	if b[0] < 0x20 {
		return Event{}, 1
	}
	if !utf8.FullRune(b) {
		return Event{}, 0
	}
	r, n := utf8.DecodeRune(b)
	if r == utf8.RuneError {
		return Event{}, n
	}
	return Event{Kind: Typed, Text: string(r)}, n
}

func parseEscape(b []byte) (Event, int) {
	if len(b) == 1 {
		return Event{}, 0
	}
	if bytes.HasPrefix(b, []byte(pasteStart)) {
		body := b[len(pasteStart):]
		if i := bytes.Index(body, []byte(pasteEnd)); i >= 0 {
			return Event{Kind: Pasted, Text: string(body[:i])}, len(pasteStart) + i + len(pasteEnd)
		}
		return Event{}, 0
	}
	switch b[1] {
	case '\r', '\n': // Alt+Enter
		return Event{Kind: NewLine}, 2
	case 'b':
		return Event{Kind: WordLeft}, 2
	case 'f':
		return Event{Kind: WordRight}, 2
	case 0x7f:
		return Event{Kind: DeleteWord}, 2
	case '[', 'O':
	case ']':
		return ground(b)
	default:
		return Event{Kind: Escape}, 1
	}
	for i := 2; i < len(b); i++ {
		c := b[i]
		switch {
		case c >= 0x40 && c <= 0x7e:
			seq := string(b[2 : i+1])
			if strings.HasPrefix(seq, "<") {
				return mouse(seq), i + 1
			}
			return Event{Kind: sequences[seq]}, i + 1
		case c < 0x20 || c > 0x7e: // not a sequence: Escape, then something else
			return Event{Kind: Escape}, 1
		}
	}
	return Event{}, 0
}

// ground reads the answer to AskGround, "rgb:" and three numbers of one to four hexadecimal
// digits. Anything else after these two bytes is Escape and what was typed after it.
func ground(b []byte) (Event, int) {
	if len(b) < len(groundStart) && strings.HasPrefix(groundStart, string(b)) {
		return Event{}, 0
	}
	if !bytes.HasPrefix(b, []byte(groundStart)) {
		return Event{Kind: Escape}, 1
	}
	end := bytes.IndexAny(b[1:], "\x07\x1b") + 1
	switch {
	case end == 0 && len(b) < groundMost:
		return Event{}, 0
	case end == 0:
		return Event{}, len(b)
	}
	n := end + 1
	if b[end] == 0x1b {
		if n == len(b) {
			return Event{}, 0
		}
		if b[n] != '\\' {
			return Event{}, end
		}
		n++
	}
	_, colour, _ := strings.Cut(string(b[len(groundStart):end]), ":")
	parts := strings.Split(colour, "/")
	if len(parts) < 3 {
		return Event{}, n
	}
	bright := 0.0
	for i, share := range []float64{0.299, 0.587, 0.114} { // how bright an eye sees each of them
		most := uint64(1)<<(4*len(parts[i])) - 1
		v, err := strconv.ParseUint(parts[i], 16, 16)
		if err != nil {
			return Event{}, n
		}
		bright += share * float64(v) / float64(most)
	}
	return Event{Kind: Ground, Light: bright > 0.5}, n
}

// mouse reads an SGR report, "<button;column;row" and M for down or m for up.
// Only the left button going down is a click; motion and releases are nothing.
func mouse(seq string) Event {
	parts := strings.Split(seq[1:len(seq)-1], ";")
	if len(parts) != 3 || !strings.HasSuffix(seq, "M") {
		return Event{}
	}
	button, err1 := strconv.Atoi(parts[0])
	column, err2 := strconv.Atoi(parts[1])
	row, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || column < 1 || row < 1 {
		return Event{}
	}
	const held = 4 | 8 | 16 // Shift, Alt and Ctrl do not matter
	kinds := map[int]Kind{0: Click, 64: WheelUp, 65: WheelDown}
	return Event{Kind: kinds[button&^held], X: column - 1, Y: row - 1}
}

// restOfPaste streams a long or stalled paste. Only an end marker restores
// normal input. If it was lost, starting another paste lets its end marker
// finish both without treating anything in between as a key.
func restOfPaste(b []byte) (text string, n int, over bool) {
	for i, c := range b {
		if c != 0x1b {
			continue
		}
		switch {
		case bytes.HasPrefix(b[i:], []byte(pasteEnd)):
			return strings.ToValidUTF8(string(b[:i]), ""), i + len(pasteEnd), true
		case bytes.HasPrefix(b[i:], []byte(pasteStart)):
			return strings.ToValidUTF8(string(b[:i]), ""), i + len(pasteStart), false
		case bytes.HasPrefix([]byte(pasteEnd), b[i:]), bytes.HasPrefix([]byte(pasteStart), b[i:]):
			return strings.ToValidUTF8(string(b[:i]), ""), i, false
		}
	}
	n = len(b)
	for i := 1; i < utf8.UTFMax && i <= n; i++ {
		if utf8.RuneStart(b[n-i]) {
			if !utf8.FullRune(b[n-i : n]) {
				n -= i // the other half of a character is still to come
			}
			break
		}
	}
	return strings.ToValidUTF8(string(b[:n]), ""), n, false
}

// giveUp decides bytes that nothing has followed: a lone ESC is the Escape key,
// the rest of a cut sequence means nothing.
func giveUp(b []byte) (Event, int) {
	if b[0] == 0x1b && len(b) <= 2 {
		return Event{Kind: Escape}, 1
	}
	return Event{}, len(b)
}
