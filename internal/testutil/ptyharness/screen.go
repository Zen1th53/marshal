//go:build linux || darwin

package ptyharness

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// Color is a cell's foreground or background: "" for the terminal's default,
// a palette number such as "1" or "208", or "r;g;b".
type Color string

// Cell is one character cell. Text is empty in the right half of a wide
// character and may hold combining characters after the first.
type Cell struct {
	Text                                  string
	Foreground, Background                Color
	Bold, Dim, Italic, Underline, Inverse bool
	Blink, Hidden, Strike                 bool
}

type parseState int

const (
	ground parseState = iota
	escape
	designate // ESC and an intermediate byte, such as a character set
	control
	command    // OSC: ends at BEL or the string terminator
	stringData // DCS, SOS, PM, APC: ends at the string terminator
	stringEnd  // ESC inside a string
)

// screen is the terminal the program paints. It handles what full-screen
// programs send and swallows every other control sequence, so an unknown one
// never shows up as text. It does not re-wrap rows when the width changes:
// the program redraws on the resize signal.
type screen struct {
	cols, rows  int
	reply       func(string)
	grid        [][]Cell
	x, y        int
	pending     bool // the last column is written; the next character wraps
	top, bottom int
	pen         Cell // colours and attributes of the next character
	saved       cursor
	main        *mainScreen // set while the alternate screen shows
	noWrap      bool
	state       parseState
	args        []byte
	partial     []byte          // a character cut off at the end of a read
	modes       map[string]bool // private modes switched on or off so far
}

type cursor struct {
	x, y int
	pen  Cell
}

type mainScreen struct {
	grid [][]Cell
	x, y int
}

func newScreen(cols, rows int, reply func(string)) *screen {
	s := &screen{cols: cols, rows: rows, reply: reply}
	s.reset()
	return s
}

func (s *screen) reset() {
	*s = screen{cols: s.cols, rows: s.rows, reply: s.reply, bottom: s.rows - 1}
	s.grid = s.blankGrid()
}

func (s *screen) blankGrid() [][]Cell {
	grid := make([][]Cell, s.rows)
	for y := range grid {
		grid[y] = blankRow(s.cols, "")
	}
	return grid
}

// blankRow is an erased row; erased cells take the current background.
func blankRow(cols int, background Color) []Cell {
	return slices.Repeat([]Cell{{Text: " ", Background: background}}, cols)
}

func (s *screen) text() string {
	rows := make([]string, len(s.grid))
	for y, row := range s.grid {
		var b strings.Builder
		for _, cell := range row {
			b.WriteString(cell.Text)
		}
		rows[y] = strings.TrimRight(b.String(), " ")
	}
	return strings.Join(rows, "\n")
}

func (s *screen) resize(cols, rows int) {
	s.grid, s.y = fit(s.grid, s.y, cols, rows)
	if s.main != nil {
		s.main.grid, s.main.y = fit(s.main.grid, s.main.y, cols, rows)
		s.main.x = min(s.main.x, cols-1)
	}
	s.cols, s.rows = cols, rows
	s.x, s.pending = min(s.x, cols-1), false
	s.top, s.bottom = 0, rows-1
}

// fit cuts rows below the cursor first, then rows off the top.
func fit(grid [][]Cell, y, cols, rows int) ([][]Cell, int) {
	cut := max(0, len(grid)-rows)
	below := min(cut, len(grid)-1-y)
	grid = grid[cut-below : len(grid)-below]
	y -= cut - below
	for i, row := range grid {
		if len(row) > cols {
			split(row, cols)
			row = row[:cols]
		}
		grid[i] = append(slices.Clone(row), blankRow(cols-len(row), "")...)
	}
	for len(grid) < rows {
		grid = append(grid, blankRow(cols, ""))
	}
	return grid, y
}

func (s *screen) feed(data []byte) {
	if len(s.partial) > 0 {
		data = append(s.partial, data...)
		s.partial = nil
	}
	for len(data) > 0 {
		if !utf8.FullRune(data) {
			s.partial = slices.Clone(data)
			return
		}
		r, size := utf8.DecodeRune(data)
		data = data[size:]
		s.step(r)
	}
}

func (s *screen) step(r rune) {
	switch s.state {
	case ground:
		s.put(r)
	case escape:
		s.escape(r)
	case designate:
		if r < ' ' || r > '/' {
			s.state = ground
		}
	case control:
		switch {
		case r == 0x1b:
			s.state = escape
		case r == 0x18 || r == 0x1a:
			s.state = ground
		case r < ' ':
			s.put(r)
		case r < '@':
			s.args = append(s.args, byte(r))
		default:
			s.state = ground
			s.control(r, string(s.args))
		}
	case command, stringData:
		if r == 0x1b {
			s.state = stringEnd
		} else if r == 0x07 && s.state == command {
			s.state = ground
		}
	case stringEnd:
		s.state = ground
		if r != '\\' { // not the terminator: a new sequence starts here
			s.escape(r)
		}
	}
}

func (s *screen) put(r rune) {
	switch {
	case r == 0x1b:
		s.state = escape
	case r == '\r':
		s.x, s.pending = 0, false
	case r == '\n' || r == '\v' || r == '\f':
		s.lineFeed()
	case r == '\b':
		s.x, s.pending = max(0, s.x-1), false
	case r == '\t':
		s.x, s.pending = min(s.cols-1, (s.x/8+1)*8), false
	case r >= ' ' && (r < 0x7f || r >= 0xa0):
		s.print(r)
	}
}

func (s *screen) print(r rune) {
	width := uniseg.StringWidth(string(r))
	if width == 0 { // joins the character before it
		x := s.x - 1
		if s.pending {
			x = s.x
		}
		if x > 0 && s.grid[s.y][x].Text == "" {
			x--
		}
		if x >= 0 {
			s.grid[s.y][x].Text += string(r)
		}
		return
	}
	if width > s.cols {
		return
	}
	if s.pending || s.x+width > s.cols {
		if s.noWrap {
			s.x = s.cols - width
		} else {
			s.x = 0
			s.lineFeed()
		}
		s.pending = false
	}
	row := s.grid[s.y]
	split(row, s.x)
	split(row, s.x+width)
	cell := s.pen
	cell.Text = string(r)
	row[s.x] = cell
	if width == 2 {
		cell.Text = ""
		row[s.x+1] = cell
	}
	s.x += width
	if s.x >= s.cols {
		s.x, s.pending = s.cols-1, true
	}
}

// split leaves blanks where a wide character is cut in half at x.
func split(row []Cell, x int) {
	if x > 0 && x < len(row) && row[x].Text == "" {
		row[x-1], row[x] = Cell{Text: " "}, Cell{Text: " "}
	}
}

func (s *screen) lineFeed() {
	s.pending = false
	if s.y == s.bottom {
		s.scroll(s.top, 1)
	} else if s.y < s.rows-1 {
		s.y++
	}
}

// scroll moves the rows from top to the region's end up by n, or down when n
// is negative.
func (s *screen) scroll(top, n int) {
	region := s.grid[top : s.bottom+1]
	k := min(max(n, -n), len(region))
	fresh := make([][]Cell, k)
	for i := range fresh {
		fresh[i] = blankRow(s.cols, s.pen.Background)
	}
	if n > 0 {
		copy(region, slices.Concat(region[k:], fresh))
	} else {
		copy(region, slices.Concat(fresh, region[:len(region)-k]))
	}
}

func (s *screen) erase(y, from, to int) {
	row := s.grid[y]
	to = min(to, s.cols)
	split(row, from)
	split(row, to)
	copy(row[from:to], blankRow(to-from, s.pen.Background))
}

func (s *screen) moveTo(x, y int) {
	s.x = min(max(x, 0), s.cols-1)
	s.y = min(max(y, 0), s.rows-1)
	s.pending = false
}

func (s *screen) escape(r rune) {
	s.state = ground
	switch {
	case r == '[':
		s.state, s.args = control, nil
	case r == ']':
		s.state = command
	case r == 'P' || r == 'X' || r == '^' || r == '_':
		s.state = stringData
	case r >= ' ' && r <= '/':
		s.state = designate
	case r == '7':
		s.saved = cursor{s.x, s.y, s.pen}
	case r == '8':
		s.pen = s.saved.pen
		s.moveTo(s.saved.x, s.saved.y)
	case r == 'D':
		s.lineFeed()
	case r == 'E':
		s.x = 0
		s.lineFeed()
	case r == 'M':
		s.pending = false
		if s.y == s.top {
			s.scroll(s.top, -1)
		} else {
			s.y = max(0, s.y-1)
		}
	case r == 'c':
		s.reset()
	}
}

func (s *screen) control(final rune, args string) {
	private := args != "" && strings.ContainsRune("<=>?", rune(args[0]))
	if private {
		if args[0] == '?' && (final == 'h' || final == 'l') {
			for _, p := range strings.Split(args[1:], ";") {
				s.mode(p, final == 'h')
			}
		}
		return
	}
	if strings.Trim(args, "0123456789;:") != "" {
		return // an intermediate byte: another command with the same letter
	}
	if final == 'm' {
		s.color(strings.Split(args, ";"))
		return
	}
	params := strings.Split(args, ";")
	param := func(i, fallback int) int {
		if i < len(params) {
			if n, err := strconv.Atoi(params[i]); err == nil && n > 0 {
				return n
			}
		}
		return fallback
	}
	n, which := param(0, 1), param(0, 0)
	row := s.grid[s.y]
	switch final {
	case 'A':
		limit := 0
		if s.y >= s.top {
			limit = s.top
		}
		s.moveTo(s.x, max(s.y-n, limit))
	case 'B', 'e':
		limit := s.rows - 1
		if s.y <= s.bottom {
			limit = s.bottom
		}
		s.moveTo(s.x, min(s.y+n, limit))
	case 'C', 'a':
		s.moveTo(s.x+n, s.y)
	case 'D':
		s.moveTo(s.x-n, s.y)
	case 'E':
		s.moveTo(0, s.y+n)
	case 'F':
		s.moveTo(0, s.y-n)
	case 'G', '`':
		s.moveTo(n-1, s.y)
	case 'd':
		s.moveTo(s.x, n-1)
	case 'H', 'f':
		s.moveTo(param(1, 1)-1, n-1)
	case 'J':
		from, to := 0, s.rows
		switch which {
		case 0:
			s.erase(s.y, s.x, s.cols)
			from = s.y + 1
		case 1:
			s.erase(s.y, 0, s.x+1)
			to = s.y
		case 2:
		default:
			return
		}
		for y := from; y < to; y++ {
			s.erase(y, 0, s.cols)
		}
	case 'K':
		switch which {
		case 0:
			s.erase(s.y, s.x, s.cols)
		case 1:
			s.erase(s.y, 0, s.x+1)
		case 2:
			s.erase(s.y, 0, s.cols)
		}
	case 'X':
		s.erase(s.y, s.x, s.x+n)
	case '@':
		n = min(n, s.cols-s.x)
		split(row, s.x)
		split(row, s.cols-n)
		copy(row[s.x+n:], slices.Clone(row[s.x:s.cols-n]))
		s.erase(s.y, s.x, s.x+n)
	case 'P':
		n = min(n, s.cols-s.x)
		split(row, s.x)
		split(row, s.x+n)
		copy(row[s.x:], slices.Clone(row[s.x+n:]))
		copy(row[s.cols-n:], blankRow(n, s.pen.Background))
	case 'L', 'M':
		if s.y < s.top || s.y > s.bottom {
			return
		}
		if final == 'L' {
			n = -n
		}
		s.scroll(s.y, n)
		s.x, s.pending = 0, false
	case 'S':
		s.scroll(s.top, n)
	case 'T':
		s.scroll(s.top, -n)
	case 'r':
		if top, bottom := n-1, min(param(1, s.rows), s.rows)-1; top < bottom {
			s.top, s.bottom = top, bottom
			s.moveTo(0, 0)
		}
	case 's':
		s.saved = cursor{s.x, s.y, s.pen}
	case 'u':
		s.pen = s.saved.pen
		s.moveTo(s.saved.x, s.saved.y)
	case 'c':
		s.reply("\x1b[?1;2c")
	case 'n':
		switch which {
		case 5:
			s.reply("\x1b[0n")
		case 6:
			s.reply("\x1b[" + strconv.Itoa(s.y+1) + ";" + strconv.Itoa(s.x+1) + "R")
		}
	}
}

func (s *screen) mode(param string, on bool) {
	// A visible cursor (25) is the ordinary state, so hidden counts as on.
	if s.modes == nil {
		s.modes = map[string]bool{}
	}
	s.modes[param] = on != (param == "25")
	switch param {
	case "7":
		s.noWrap = !on
	case "47", "1047", "1049":
		if on && s.main == nil {
			s.main = &mainScreen{s.grid, s.x, s.y}
			s.grid = s.blankGrid()
		} else if !on && s.main != nil {
			s.grid = s.main.grid
			if param == "1049" {
				s.moveTo(s.main.x, s.main.y)
			}
			s.main = nil
		}
	}
}

// color applies one SGR sequence to the pen.
func (s *screen) color(params []string) {
	p := &s.pen
	for i := 0; i < len(params); i++ {
		parts := strings.Split(params[i], ":")
		code, _ := strconv.Atoi(parts[0])
		switch {
		case code == 0:
			*p = Cell{}
		case code == 1:
			p.Bold = true
		case code == 2:
			p.Dim = true
		case code == 3:
			p.Italic = true
		case code == 4:
			p.Underline = len(parts) < 2 || parts[1] != "0"
		case code == 5:
			p.Blink = true
		case code == 7:
			p.Inverse = true
		case code == 8:
			p.Hidden = true
		case code == 9:
			p.Strike = true
		case code == 22:
			p.Bold, p.Dim = false, false
		case code == 23:
			p.Italic = false
		case code == 24:
			p.Underline = false
		case code == 25:
			p.Blink = false
		case code == 27:
			p.Inverse = false
		case code == 28:
			p.Hidden = false
		case code == 29:
			p.Strike = false
		case code == 38 || code == 48 || code == 58:
			values := parts[1:] // 38:5:n, 38:2:r:g:b or 38:2::r:g:b
			if len(values) == 0 {
				size := 0
				if i+1 < len(params) {
					size = map[string]int{"5": 2, "2": 4}[params[i+1]]
				}
				values = params[i+1 : min(i+1+size, len(params))]
				i += size
			}
			value, ok := extendedColor(values)
			if ok && code == 38 {
				p.Foreground = value
			} else if ok && code == 48 {
				p.Background = value
			}
		case code >= 30 && code <= 37:
			p.Foreground = Color(strconv.Itoa(code - 30))
		case code == 39:
			p.Foreground = ""
		case code >= 40 && code <= 47:
			p.Background = Color(strconv.Itoa(code - 40))
		case code == 49:
			p.Background = ""
		case code >= 90 && code <= 97:
			p.Foreground = Color(strconv.Itoa(code - 82))
		case code >= 100 && code <= 107:
			p.Background = Color(strconv.Itoa(code - 92))
		}
	}
}

func extendedColor(values []string) (Color, bool) {
	switch {
	case len(values) == 2 && values[0] == "5":
		return Color(values[1]), true
	case len(values) >= 4 && values[0] == "2":
		return Color(strings.Join(values[len(values)-3:], ";")), true
	}
	return "", false
}
