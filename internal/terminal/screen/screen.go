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
	if v.Rows < leastTotal || v.Cols < 30 {
		c.Put(0, 0, canvas.Cut("Marshal needs more room", v.Cols), canvas.Strong, "")
		c.Put(0, 1, "[ "+v.Quit.Label+" ]", canvas.Press, v.Quit.ID)
		f.Painted = c.Painted(v.Colour)
		return f
	}
	s.paintTop(c, v)
	paintStatus(c, v)
	bodyEnd := s.paintBox(c, v, &f)
	s.paintBody(c, v, topRows, bodyEnd)
	if v.Page != nil {
		paintPage(c, *v.Page, &f)
	}
	f.Painted = c.Painted(v.Colour)
	return f
}

func (s *Screen) paintTop(c *canvas.Canvas, v View) {
	c.Put(1, 0, "Marshal", canvas.Strong, "")
	quit := "[ " + v.Quit.Label + " ]"
	x := v.Cols - canvas.Width(quit) - 1
	c.Put(x, 0, quit, canvas.Press, v.Quit.ID)
	c.Put(x-13, 0, "[ Actions ]", canvas.Press, Actions)
	c.Put(0, 1, strings.Repeat("─", v.Cols), canvas.Dim, "")
}

func paintStatus(c *canvas.Canvas, v View) {
	y, end := v.Rows-1, v.Cols-1
	if v.Status.Web.ID != "" {
		x := end - canvas.Width(v.Status.Web.Label)
		c.Put(x, y, v.Status.Web.Label, canvas.Press, v.Status.Web.ID)
		end = x - 2
	}
	// The state counts most, so a narrow line cuts what stands before it.
	state := canvas.Cut(v.Status.State, max(end-1, 1))
	room := end - 1 - canvas.Width(state) - 3
	var before []string
	for _, part := range []string{v.Status.Project, v.Status.Engine} {
		if part != "" {
			before = append(before, part)
		}
	}
	x := 1
	if text := canvas.Cut(strings.Join(before, " · "), room); text != "" {
		x = c.Put(x, y, text+" · ", canvas.Dim, "")
	}
	c.Put(x, y, state, canvas.Accent, "")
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
		c.Put(1, top, " Message ", canvas.Dim, Box)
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
	last := y + height - 1
	c.Clear(0, last, boxLeft, 1, "")
	c.Clear(v.Cols-boxRight, last, boxRight, 1, "")
	c.Put(1, last, "[ + ]", canvas.Press, Attach)
	switch {
	case w.Stop.ID != "":
		c.Put(v.Cols-9, last, "[ "+w.Stop.Label+" ]", canvas.Press, w.Stop.ID)
	case w.Ready:
		c.Put(v.Cols-9, last, "[ Send ]", canvas.Press, Send)
	default:
		c.Put(v.Cols-9, last, "[ Send ]", canvas.Dim, Send)
	}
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
