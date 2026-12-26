package canvas

import (
	"strings"
	"unicode"

	"github.com/rivo/uniseg"
)

// Style is how a cell looks.
type Style int

const (
	Plain Style = iota
	Dim
	Strong
	Accent
	Press // something to click
	Good
	Bad
	Name   // of a file, or a piece of code
	Second // the bar beside advice
	Link   // a page in the Web, to click
)

// Colours says which colours the painted rows have.
type Colours int

const (
	None   Colours = iota // no colours at all
	System                // the terminal's own
	Dark                  // light words on a dark ground, whatever the terminal has
	Light
	OnLight    // the terminal's own ground, which is light, with words that can be read there
	FewOnLight // the same where there are only its own few colours
)

// codes are the looks of the styles. Dark and Light set the ground too, so with
// them every cell needs its code, plain ones as well.
var codes = [...]map[Style]string{
	None: {Dim: "2", Strong: "1", Press: "1", Bad: "1", Link: "4"},
	System: {Second: "35", Dim: "2", Strong: "1", Accent: "36", Press: "1;36", Good: "32", Bad: "31",
		Name: "36", Link: "4;36"},
	Dark: {Second: "38;5;183;48;5;234", Plain: "38;5;252;48;5;234", Dim: "38;5;245;48;5;234", Strong: "1;38;5;255;48;5;234",
		Accent: "38;5;80;48;5;234", Press: "1;38;5;80;48;5;234", Good: "38;5;114;48;5;234",
		Bad: "38;5;210;48;5;234", Name: "38;5;152;48;5;234", Link: "4;38;5;80;48;5;234"},
	Light: {Second: "38;5;91;48;5;255", Plain: "38;5;236;48;5;255", Dim: "38;5;242;48;5;255", Strong: "1;38;5;232;48;5;255",
		Accent: "38;5;24;48;5;255", Press: "1;38;5;24;48;5;255", Good: "38;5;22;48;5;255",
		Bad: "38;5;124;48;5;255", Name: "38;5;60;48;5;255", Link: "4;38;5;24;48;5;255"},
	OnLight: {Second: "35", Dim: "38;5;242", Strong: "1", Accent: "38;5;24", Press: "1;38;5;24", Good: "38;5;22",
		Bad: "38;5;124", Name: "38;5;60", Link: "4;38;5;24"},
	FewOnLight: {Second: "35", Dim: "2", Strong: "1", Accent: "34", Press: "1;34", Good: "32", Bad: "31",
		Name: "34", Link: "4;34"},
}

type cell struct {
	text  string // "" for the second half of a wide character
	style Style
	click string
}

// Canvas is a grid of cells. What is painted on a cell and what a click on it
// means are written by the same call, so the two cannot differ.
type Canvas struct {
	Cols, Rows int
	cells      []cell
}

// New returns an empty canvas.
func New(cols, rows int) *Canvas {
	c := &Canvas{Cols: max(cols, 1), Rows: max(rows, 1)}
	c.cells = make([]cell, c.Cols*c.Rows)
	c.Clear(0, 0, c.Cols, c.Rows, "")
	return c
}

// Clear empties a part of the canvas; a click there means click from now on.
func (c *Canvas) Clear(x, y, width, height int, click string) {
	for row := max(y, 0); row < min(y+height, c.Rows); row++ {
		for col := max(x, 0); col < min(x+width, c.Cols); col++ {
			c.set(col, row, cell{text: " ", click: click})
		}
	}
}

// Put paints text from x on, cut at the right edge, and returns the column
// behind it. A click on it means click; "" means nothing.
func (c *Canvas) Put(x, y int, text string, style Style, click string) int {
	if y < 0 || y >= c.Rows {
		return x
	}
	for rest, state := Clean(text), -1; rest != ""; {
		var char string
		var cells int
		char, rest, cells, state = uniseg.FirstGraphemeClusterInString(rest, state)
		if cells == 0 {
			continue
		}
		if x+cells > c.Cols {
			break
		}
		if x >= 0 {
			c.set(x, y, cell{char, style, click})
			for i := 1; i < cells; i++ {
				c.set(x+i, y, cell{"", style, click})
			}
		}
		x += cells
	}
	return x
}

// set writes one cell; half of a wide character that stays behind becomes a space.
func (c *Canvas) set(x, y int, new cell) {
	i := y*c.Cols + x
	if x+1 < c.Cols && c.cells[i+1].text == "" {
		c.cells[i+1].text = " "
	}
	if new.text != "" && c.cells[i].text == "" && x > 0 {
		c.cells[i-1].text = " "
	}
	c.cells[i] = new
}

// At returns what a click on a cell means.
func (c *Canvas) At(x, y int) string {
	if x < 0 || y < 0 || x >= c.Cols || y >= c.Rows {
		return ""
	}
	return c.cells[y*c.Cols+x].click
}

// Painted returns the rows for a terminal in the given colours.
func (c *Canvas) Painted(colours Colours) []string {
	looks := codes[colours]
	rows := make([]string, c.Rows)
	for y := range rows {
		var b strings.Builder
		now := ""
		for _, cell := range c.cells[y*c.Cols : (y+1)*c.Cols] {
			if look := looks[cell.style]; look != now {
				b.WriteString("\x1b[0m")
				if look != "" {
					b.WriteString("\x1b[" + look + "m")
				}
				now = look
			}
			b.WriteString(cell.text)
		}
		if now != "" {
			b.WriteString("\x1b[0m")
		}
		rows[y] = b.String()
	}
	return rows
}

// Width is how many cells text takes.
func Width(text string) int { return uniseg.StringWidth(Clean(text)) }

// Chars are the characters of a text as a reader sees them, each with its marks.
func Chars(text string) []string {
	var all []string
	for rest, state := Clean(text), -1; rest != ""; {
		var char string
		char, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		all = append(all, char)
	}
	return all
}

// Cut shortens text to a width and marks the cut.
func Cut(text string, width int) string {
	text = strings.ReplaceAll(Clean(text), "\n", " ")
	if uniseg.StringWidth(text) <= width {
		return text
	}
	var b strings.Builder
	used := 0
	for rest, state := text, -1; rest != ""; {
		var char string
		var cells int
		char, rest, cells, state = uniseg.FirstGraphemeClusterInString(rest, state)
		if used+cells > width-1 {
			break
		}
		b.WriteString(char)
		used += cells
	}
	if width < 1 {
		return ""
	}
	return b.String() + "…"
}

// Wrap breaks text into rows of a width, between words where it can. Spaces at
// the beginning of a line stay, for code and lists.
func Wrap(text string, width int) []string { return WrapHanging(text, width, 0) }

// WrapHanging is Wrap with less room, by hang, for every row after the first one
// of a line.
func WrapHanging(text string, width, hang int) []string {
	var rows []string
	for _, line := range strings.Split(Clean(text), "\n") {
		for room := width; ; room = width - hang {
			row, rest := breakLine(line, max(room, 2))
			rows = append(rows, row)
			if rest == "" {
				break
			}
			line = rest
		}
	}
	return rows
}

func breakLine(line string, width int) (row, rest string) {
	used, at, space := 0, 0, 0
	for tail, state := line, -1; tail != ""; {
		var char string
		var cells int
		char, tail, cells, state = uniseg.FirstGraphemeClusterInString(tail, state)
		if used+cells > width {
			if char == " " {
				space = at
			}
			if strings.TrimSpace(line[:space]) == "" {
				return line[:at], line[at:]
			}
			return line[:space], strings.TrimLeft(line[space:], " ")
		}
		if char == " " {
			space = at
		}
		at += len(char)
		used += cells
	}
	return line, ""
}

// Clean removes what would steer a terminal instead of being read on it: escape
// sequences, control characters and marks that turn the reading direction.
func Clean(text string) string {
	if strings.IndexFunc(text, steers) < 0 {
		return text
	}
	var b strings.Builder
	for i := 0; i < len(text); {
		if text[i] == 0x1b {
			i += escapeLength(text[i:])
			continue
		}
		next := i + 1
		for next < len(text) && text[next] != 0x1b {
			next++
		}
		for _, r := range text[i:next] {
			if r == '\t' {
				b.WriteString("    ")
			} else if !steers(r) {
				b.WriteRune(r)
			}
		}
		i = next
	}
	return b.String()
}

func steers(r rune) bool {
	return r != '\n' && unicode.IsControl(r) || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}

func escapeLength(s string) int {
	if len(s) < 2 {
		return 1
	}
	switch s[1] {
	case '[':
		for i := 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7e {
				return i + 1
			}
			if s[i] < 0x20 || s[i] > 0x7e {
				return i
			}
		}
		return len(s)
	case ']', 'P', '_', '^', 'X': // up to BEL or ESC \
		for i := 2; i < len(s); i++ {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b {
				return min(i+2, len(s))
			}
			if s[i] == '\n' {
				return i
			}
		}
		return len(s)
	}
	return 1
}

// Fade makes everything on the rows from one to before another quiet.
func (c *Canvas) Fade(from, to int) {
	for i := from * c.Cols; i < min(to*c.Cols, len(c.cells)); i++ {
		c.cells[i].style = Dim
	}
}

// ascii are signs that a terminal without UTF-8 can show in the place of
// Marshal's own.
var ascii = map[string]string{"─": "-", "│": "|", "┌": "+", "┐": "+", "└": "+", "┘": "+", "├": "+", "┤": "+",
	"●": "*", "•": "*", "·": ".", "◦": "o", "✓": "+", "✗": "x", "–": "-", "−": "-", "→": ">", "▌": "|", "…": "~",
	"▾": "v", "↑": "^", "↓": "v", "×": "x", "›": ">", "█": "#", "░": "-", "’": "'"}

// ToASCII puts plain signs in the place of Marshal's own. Each takes one cell,
// so nothing moves. Letters of the user stay as they are.
func (c *Canvas) ToASCII() {
	for i := range c.cells {
		if sign, ok := ascii[c.cells[i].text]; ok {
			c.cells[i].text = sign
		}
	}
}

// Reclick makes a click on width cells of a row mean click, whatever is painted.
func (c *Canvas) Reclick(x, y, width int, click string) {
	for col := x; col < min(x+width, c.Cols); col++ {
		c.cells[y*c.Cols+col].click = click
	}
}
