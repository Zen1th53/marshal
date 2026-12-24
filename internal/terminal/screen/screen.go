package screen

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen/canvas"
)

const (
	boxLeft    = 7  // before the text being written: " [ + ] "
	boxRight   = 10 // behind it: " [ Send ] "
	boxMost    = 6  // rows
	textMost   = 100
	pageMost   = 64
	wideMost   = 110
	fieldMost  = 5  // rows
	askedMost  = 12 // rows of an open question before the rest is folded
	topRows    = 2
	leastBody  = 3
	leastTotal = 10
)

// Screen paints the window. It remembers only where the conversation is
// scrolled to and the rows it broke before.
type Screen struct {
	known  map[int]known
	total  int // rows of the conversation at the last painting
	scroll int // rows below the window, 0 at the end
	height int
}

type known struct {
	rev, width int
	lines      []line
}

// Frame is a painted screen.
type Frame struct {
	Painted          []string // for a terminal
	CursorX, CursorY int      // CursorX is -1 when there is none
	canvas           *canvas.Canvas
	boxX, boxY       int
	boxFirst         int
	fieldX, fieldY   int
	fieldFirst       int

	PageFirst, PageRoom int // the page's top row, and how many fit
}

// At returns what a click on a cell means, "" for nothing.
func (f Frame) At(x, y int) string {
	if f.canvas == nil {
		return ""
	}
	return f.canvas.At(x, y)
}

// Place turns a cell of the message box into a row and column of its text.
func (f Frame) Place(x, y int) (row, col int) { return y - f.boxY + f.boxFirst, max(x-f.boxX, 0) }

// FieldPlace does the same for the text written on a page.
func (f Frame) FieldPlace(x, y int) (row, col int) {
	return y - f.fieldY + f.fieldFirst, max(x-f.fieldX, 0)
}

// BoxWidth is the width the text being written has on a screen of cols cells.
func BoxWidth(cols int) int { return max(cols-boxLeft-boxRight, 2) }

// Scroll moves the conversation; up is positive.
func (s *Screen) Scroll(rows int) { s.scroll = max(s.scroll+rows, 0) }

// ScrollPage moves it by most of what is visible.
func (s *Screen) ScrollPage(pages int) { s.Scroll(pages * max(s.height-2, 1)) }

// Follow goes to the end of the conversation and stays there.
func (s *Screen) Follow() { s.scroll = 0 }

// Paint paints the view.
func (s *Screen) Paint(v View) Frame {
	c := canvas.New(v.Cols, v.Rows)
	f := Frame{CursorX: -1, canvas: c}
	colours := canvas.None
	if v.Colour {
		switch v.Appearance {
		case "dark":
			colours = canvas.Dark
		case "light":
			colours = canvas.Light
		default:
			colours = canvas.System
		}
	}
	if v.Rows < leastTotal || v.Cols < 30 {
		c.Put(0, 0, canvas.Cut("Marshal needs more room", v.Cols), canvas.Strong, "")
		c.Put(0, 1, "[ "+v.Quit.Label+" ]", canvas.Press, v.Quit.ID)
		f.Painted = c.Painted(colours)
		return f
	}
	s.paintTop(c, v)
	paintStatus(c, v)
	bodyEnd := s.paintBox(c, v, &f)
	s.paintBody(c, v, topRows, bodyEnd)
	if v.Page != nil {
		c.Fade(1, bodyEnd) // what lies behind the page is not for reading now
		paintPage(c, *v.Page, bodyEnd, &f)
		if v.Writing.Stop.ID != "" { // nothing may lie over Stop
			paintSend(c, v)
		}
	}
	f.Painted = c.Painted(colours)
	return f
}

func (s *Screen) paintTop(c *canvas.Canvas, v View) {
	c.Put(1, 0, "Marshal", canvas.Strong, "")
	quit := "[ " + v.Quit.Label + " ]"
	x := v.Cols - canvas.Width(quit) - 1
	c.Put(x, 0, quit, canvas.Press, v.Quit.ID)
	x = c.Put(x-13, 0, "[ Actions ]", canvas.Press, Actions) - 11
	if v.Calls.ID != "" {
		label := "[ " + v.Calls.Label + " ]"
		if at := x - canvas.Width(label) - 2; at > 8 {
			c.Put(at, 0, label, canvas.Press, v.Calls.ID)
			x = at
		}
	}
	if room := x - 14; v.Place != "" && room > 0 {
		c.Put(8, 0, " · "+canvas.Cut(v.Place, room), canvas.Dim, "")
	}
	c.Put(0, 1, strings.Repeat("─", v.Cols), canvas.Dim, "")
}

func paintStatus(c *canvas.Canvas, v View) {
	y, end := v.Rows-1, v.Cols-1
	if v.Status.Web.ID != "" {
		x := end - canvas.Width(v.Status.Web.Label)
		c.Put(x, y, v.Status.Web.Label, canvas.Press, v.Status.Web.ID)
		end = x - 2
	}
	const between = " · "
	room := end - 1
	for _, p := range v.Status.Parts {
		if p.Main {
			room -= canvas.Width(p.Text) + 3
		}
	}
	x := 1
	for _, p := range v.Status.Parts {
		text, style := p.Text, canvas.Accent
		if !p.Main {
			if text = canvas.Cut(p.Text, room); canvas.Width(text) < min(4, canvas.Width(p.Text)) {
				continue
			}
			room -= canvas.Width(text) + 3
			style = canvas.Dim
		} else if p.Calm {
			style = canvas.Good
		}
		if text == "" {
			continue
		}
		if x > 1 {
			x = c.Put(x, y, between, canvas.Dim, "")
		}
		x = c.Put(x, y, canvas.Cut(text, max(end-x, 1)), style, "")
	}
}

// paintSend paints the button at the end of the message box.
func paintSend(c *canvas.Canvas, v View) {
	y, w := v.Rows-2, v.Writing
	switch {
	case w.Stop.ID != "":
		c.Put(v.Cols-9, y, "[ "+w.Stop.Label+" ]", canvas.Press, w.Stop.ID)
	case w.Ready:
		c.Put(v.Cols-9, y, "[ Send ]", canvas.Press, Send)
	default:
		c.Put(v.Cols-9, y, "[ Send ]", canvas.Dim, Send)
	}
}

// paintBox paints the message box and returns the row it begins on.
func (s *Screen) paintBox(c *canvas.Canvas, v View, f *Frame) int {
	w := v.Writing
	var fileRows [][]Button
	used := v.Cols
	for _, file := range w.Files {
		file.Label = canvas.Cut(file.Label, max(v.Cols-14, 8))
		width := canvas.Width(file.Label) + 8
		if used+width > v.Cols-2 {
			fileRows, used = append(fileRows, nil), 0
		}
		fileRows[len(fileRows)-1] = append(fileRows[len(fileRows)-1], file)
		used += width
	}
	most := max(v.Rows-1-1-topRows-leastBody, 1)
	height := min(len(w.Rows), boxMost, most)
	if room := most - height; len(fileRows) > room {
		fileRows = fileRows[len(fileRows)-room:]
	}
	first := min(max(w.Row-height+1, 0), len(w.Rows)-height)
	top := v.Rows - 1 - height - len(fileRows) - 1

	c.Put(0, top, strings.Repeat("─", v.Cols), canvas.Dim, "")
	if v.Notice != "" {
		c.Put(1, top, " "+canvas.Cut(v.Notice, v.Cols-4)+" ", canvas.Accent, "")
	} else {
		c.Put(1, top, " "+canvas.Cut(w.Label, v.Cols-4)+" ", canvas.Dim, Box)
	}
	for i, row := range fileRows {
		x := 1
		for _, file := range row {
			x = c.Put(x, top+1+i, "[ "+file.Label+" × ]", canvas.Press, file.ID) + 1
		}
	}
	y := top + 1 + len(fileRows)
	c.Clear(0, y, v.Cols, height, Box)
	for i := range height {
		c.Put(boxLeft, y+i, w.Rows[first+i], canvas.Plain, Box)
	}
	if len(w.Rows) == 1 && w.Rows[0] == "" {
		c.Put(boxLeft, y, canvas.Cut(w.Hint, BoxWidth(v.Cols)), canvas.Dim, Box)
	}
	last := y + height - 1
	c.Clear(0, last, boxLeft, 1, "")
	c.Clear(v.Cols-boxRight, last, boxRight, 1, "")
	c.Put(1, last, "[ + ]", canvas.Press, Attach)
	paintSend(c, v)
	f.boxX, f.boxY, f.boxFirst = boxLeft, y, first
	f.CursorX, f.CursorY = boxLeft+w.Col, y+w.Row-first
	return top
}

// paintBody paints the end of the conversation, or where it is scrolled to,
// between two rows.
func (s *Screen) paintBody(c *canvas.Canvas, v View, top, bottom int) {
	lines := s.conversation(v)
	s.height = bottom - top
	if s.scroll > 0 && len(lines) > s.total {
		s.scroll += len(lines) - s.total // hold still what is being read
	}
	s.total = len(lines)
	s.scroll = min(s.scroll, max(len(lines)-s.height, 0))
	first := max(len(lines)-s.height-s.scroll, 0)
	for i, l := range lines[first:min(first+s.height, len(lines))] {
		l.paint(c, top+i)
	}
	if s.scroll > 0 {
		label := "[ ↓ Newest ]"
		c.Put(v.Cols-canvas.Width(label)-1, bottom-1, label, canvas.Press, Newest)
	}
}
