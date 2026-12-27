package editor

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// Text is a text with a cursor. The cursor moves over whole characters as a
// reader sees them, however many code points one has.
type Text struct {
	text string
	at   int // byte offset, always between two characters
}

func (t *Text) String() string { return t.text }

// Before is the text in front of the cursor.
func (t *Text) Before() string { return t.text[:t.at] }

// Set replaces the text and puts the cursor behind it.
func (t *Text) Set(text string) { t.text, t.at = text, len(text) }

// Insert puts text at the cursor, without what a terminal cannot show. Tabs stay:
// the text is sent as it was pasted.
func (t *Text) Insert(text string) {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	text = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			return -1
		}
		return r
	}, text)
	t.text = t.text[:t.at] + text + t.text[t.at:]
	t.at += len(text)
	// A mark may have joined the character before or behind it.
	for _, p := range places(t.text, 1<<30) {
		if p.at >= t.at {
			t.at = p.at
			break
		}
	}
}

// Left and the methods below move the cursor or remove text at it.
func (t *Text) Left()  { t.at = t.before() }
func (t *Text) Right() { t.at = t.after() }

func (t *Text) WordLeft() {
	head := strings.TrimRightFunc(t.text[:t.at], unicode.IsSpace)
	t.at = 0
	if i := strings.LastIndexFunc(head, unicode.IsSpace); i >= 0 {
		_, size := utf8.DecodeRuneInString(head[i:])
		t.at = i + size
	}
}

func (t *Text) WordRight() {
	tail := t.text[t.at:]
	word := strings.TrimLeftFunc(tail, unicode.IsSpace)
	if i := strings.IndexFunc(word, unicode.IsSpace); i >= 0 {
		t.at += len(tail) - len(word) + i
	} else {
		t.at = len(t.text)
	}
}

func (t *Text) Backspace() {
	from := t.before()
	t.text, t.at = t.text[:from]+t.text[t.at:], from
}

func (t *Text) Delete() { t.text = t.text[:t.at] + t.text[t.after():] }

func (t *Text) DeleteWord() {
	to := t.at
	t.WordLeft()
	t.text = t.text[:t.at] + t.text[to:]
}

// Lines is the text broken into rows of one width, and the cursor's place.
type Lines struct {
	Rows     []string
	Row, Col int
}

// Lines breaks the text for a width.
func (t *Text) Lines(width int) Lines {
	var out Lines
	all := places(t.text, width)
	start := 0
	for i, p := range all {
		if p.at <= t.at {
			out.Row, out.Col = p.row, p.col
		}
		if i > 0 && p.row > all[i-1].row {
			out.Rows = append(out.Rows, strings.TrimSuffix(t.text[start:p.at], "\n"))
			start = p.at
		}
	}
	out.Rows = append(out.Rows, t.text[start:])
	return out
}

// Place puts the cursor on a row and column of the text broken for a width, or
// on the nearest character.
func (t *Text) Place(width, row, col int) {
	for _, p := range places(t.text, width) {
		if p.row > row || p.row == row && p.col > col {
			break
		}
		t.at = p.at
	}
}

// Up and Down move the cursor by one row; at the first or last row it stays.
func (t *Text) Up(width int)   { t.byRows(width, -1) }
func (t *Text) Down(width int) { t.byRows(width, 1) }

func (t *Text) byRows(width, by int) {
	now := t.Lines(width)
	if to := now.Row + by; to >= 0 && to < len(now.Rows) {
		t.Place(width, to, now.Col)
	}
}

// Home and End move the cursor to the ends of its row.
func (t *Text) Home(width int) { t.Place(width, t.Lines(width).Row, 0) }
func (t *Text) End(width int)  { t.Place(width, t.Lines(width).Row, width) }

func (t *Text) before() int {
	last := 0
	for _, p := range places(t.text, 1<<30) {
		if p.at >= t.at {
			break
		}
		last = p.at
	}
	return last
}

func (t *Text) after() int {
	for _, p := range places(t.text, 1<<30) {
		if p.at > t.at {
			return p.at
		}
	}
	return len(t.text)
}

type place struct{ at, row, col int }

// places are the places a cursor can stand on, in order, the last one behind the
// text.
func places(text string, width int) []place {
	width = max(width, 2)
	var all []place
	p := place{}
	for rest, state := text, -1; rest != ""; {
		var char string
		var cells int
		char, rest, cells, state = uniseg.FirstGraphemeClusterInString(rest, state)
		if char == "\t" {
			cells = 4 // as it is painted
		}
		if p.col+cells > width {
			p.row, p.col = p.row+1, 0
		}
		all = append(all, p)
		p.at += len(char)
		p.col += cells
		if char == "\n" {
			p.row, p.col = p.row+1, 0
		}
	}
	if p.col >= width {
		p.row, p.col = p.row+1, 0
	}
	return append(all, p)
}
