package screen

import (
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen/canvas"
	"github.com/Zen1th53/marshal/internal/terminal/screen/pace"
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
	askedLeast = 4  // where there is little room
	topRows    = 2
	leastBody  = 3
	leastTotal = 10
)

// Screen paints the window. It remembers only where the conversation is
// scrolled to and the rows it broke before.
type Screen struct {
	pairs  []pairRows
	known  map[int]known
	total  int // rows of the conversation at the last painting
	scroll int // rows below the window, 0 at the end
	height int
	starts map[int]int // the row each entry of the conversation begins on
	goal   int         // the key of the entry to bring into view, or 0
	whole  bool        // what is there at the next painting is shown whole
	hides  bool        // some text was not shown yet at the last painting
}

type known struct {
	rev, width int
	fold       int // of the entry
	lines      []line
	mark       int        // the row of lines that a step stands on
	state      StepState  // of a step
	ended      int        // the beat at which its end was seen here, -1 when it was not
	head       int        // rows of a reply before its text
	letters    int        // of that text, as it is shown
	pace       *pace.Pace // while it is written out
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
	page             place // where the page is, no width for none
	pageRows         int

	QuitBlocked bool // the warning could not be shown
	Hides       bool // some text has come that is not shown yet: it wants to be painted again soon

	PageFirst, PageRoom int // the page's top row, and how many fit
}

// At returns what a click on a cell means, "" for nothing.
func (f Frame) At(x, y int) string {
	if f.canvas == nil {
		return ""
	}
	return f.canvas.At(x, y)
}

// OnPage reports whether a cell belongs to the open page.
func (f Frame) OnPage(x, y int) bool {
	return x >= f.page.x && x < f.page.x+f.page.width && y >= f.page.y && y < f.page.y+f.pageRows
}

// Place turns a cell of the message box into a row and column of its text.
func (f Frame) Place(x, y int) (row, col int) { return y - f.boxY + f.boxFirst, max(x-f.boxX, 0) }

// FieldPlace does the same for the text written on a page.
func (f Frame) FieldPlace(x, y int) (row, col int) {
	return y - f.fieldY + f.fieldFirst, max(x-f.fieldX, 0)
}

// BoxWidth is the width the text being written has on a screen of cols cells.
func (w Writing) BoxWidth(cols int) int {
	room := cols - boxLeft - boxRight
	if label := w.recipient(cols); label != "" {
		room -= canvas.Width(label) + 1
	}
	return max(room, 2)
}

// Scroll moves the conversation; up is positive.
func (s *Screen) Scroll(rows int) { s.scroll = max(s.scroll+rows, 0) }

// ScrollPage moves it by most of what is visible.
func (s *Screen) ScrollPage(pages int) { s.Scroll(pages * max(s.height-2, 1)) }

// Show brings an entry of the conversation into view at the next painting.
func (s *Screen) Show(key int) { s.goal = key }

// Follow goes to the end of the conversation and stays there.
func (s *Screen) Follow() { s.scroll = 0 }

// Whole shows at the next painting whatever has come by then, without writing it out.
func (s *Screen) Whole() { s.whole = true }

// Paint paints the view.
func (s *Screen) Paint(v View) Frame {
	c := canvas.New(v.Cols, v.Rows)
	f := Frame{CursorX: -1, canvas: c}
	colours := canvas.None
	if v.Colour {
		switch {
		case v.Appearance == "dark" && !v.Few:
			colours = canvas.Dark
		case v.Appearance == "light" && !v.Few:
			colours = canvas.Light
		case v.OnLight && v.Few:
			colours = canvas.FewOnLight
		case v.OnLight:
			colours = canvas.OnLight
		default:
			colours = canvas.System
		}
	}
	painted := func() []string {
		if v.Plain {
			c.ToASCII()
		}
		return c.Painted(colours)
	}
	if v.Rows < leastTotal || v.Cols < 30 {
		f.QuitBlocked = paintSmall(c, v)
		f.Painted = painted()
		return f
	}
	s.paintTop(c, v)
	paintStatus(c, v)
	bodyEnd := s.paintBox(c, v, &f)
	room := place{0, 1, v.Cols, bodyEnd} // of the page
	talk := v
	talkEnd := bodyEnd
	if v.Page != nil {
		switch v.Page.Place = Fits(v.Page.Place, v.Cols, v.Rows); v.Page.Place {
		case Beside:
			talk.Cols = v.Cols - besideWidth(v.Cols) - 1
			room.x, room.width = talk.Cols+1, besideWidth(v.Cols)
		case Below:
			talkEnd = topRows + max((bodyEnd-topRows)/3, leastBody)
			room.y = talkEnd
		}
	}
	s.paintBody(c, talk, topRows, talkEnd)
	f.Hides = s.hides
	if v.Page != nil {
		if v.Page.Place == Over {
			c.Fade(1, bodyEnd) // what lies behind the page is not for reading now
		}
		paintPage(c, *v.Page, room, &f)
		if v.Writing.Stop.ID != "" { // nothing may lie over Stop
			paintSend(c, v)
		}
	}
	f.Painted = painted()
	return f
}

// Keep the destructive choice off screen unless the whole warning fits.
func paintSmall(c *canvas.Canvas, v View) bool {
	if v.QuitWarning == "" {
		c.Put(0, 0, canvas.Cut("Marshal needs more room", v.Cols), canvas.Strong, "")
		c.Put(0, 1, "[ "+v.Quit.Label+" ]", canvas.Press, v.Quit.ID)
		return false
	}
	lines := canvas.Wrap(v.QuitWarning, max(1, v.Cols))
	if v.Cols < 8 || len(lines)+1 > v.Rows || v.Cols < 17 && len(lines)+2 > v.Rows {
		c.Put(0, 0, canvas.Cut("Enlarge to quit", v.Cols), canvas.Strong, "")
		c.Put(0, 1, "[ Stay ]", canvas.Press, Close)
		return true
	}
	for y, line := range lines {
		c.Put(0, y, line, canvas.Strong, "")
	}
	c.Put(0, len(lines), "[ Stay ]", canvas.Press, Close)
	c.Put(v.Cols-8, v.Rows-1, "[ Quit ]", canvas.Press, ConfirmQuit)
	return false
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
	const between = " · "
	y, end := v.Rows-1, v.Cols-1
	kept := 0 // what the parts need that give way last
	parts := slices.Clone(v.Status.Parts)
	for _, p := range parts {
		if n := len(p.Shorter); p.Keep && n > 0 {
			kept += canvas.Width(p.Shorter[n-1]) + 3
		} else if p.Main || p.Keep {
			kept += canvas.Width(p.Text) + 3
		}
	}
	parts = slices.DeleteFunc(parts, func(p Part) bool {
		size := canvas.Width(p.Text) + 3
		if p.Whole && kept+size-3 > end-1 {
			return true
		} else if p.Whole {
			kept += size
		}
		return false
	})
	// A name is not cut while something else can be said in fewer words, or not at all.
	less := func(i int, way string) {
		if short := canvas.Width(way); kept-3 > end-1 && short < canvas.Width(parts[i].Text) {
			kept -= canvas.Width(parts[i].Text) - short
			parts[i].Text = way
		}
	}
	for _, main := range []bool{true, false} {
		for i, p := range parts {
			for _, way := range p.Less {
				if p.Main == main {
					less(i, way)
				}
			}
		}
	}
	for i, p := range parts {
		if p.Main && kept-3 > end-1 {
			less(i, "")
			kept -= 3 // what stood between it and the next
		}
	}
	// The button gives way before the name of the model does: it is in Actions too.
	if web := canvas.Width(v.Status.Web.Label); v.Status.Web.ID != "" && kept+web <= end {
		c.Put(end-web, y, v.Status.Web.Label, canvas.Press, v.Status.Web.ID)
		end -= web + 2
	}
	room := max(end-1-kept, 0)        // for the others
	missing := max(kept-3-(end-1), 0) // of what is kept
	x := 1
	for _, p := range parts {
		text, style := p.Text, canvas.Dim
		switch {
		case p.Main && p.Calm:
			style = canvas.Good
		case p.Main:
			style = canvas.Accent
		case p.Whole: // its room is kept
		case p.Keep && len(p.Shorter) == 0:
			text = canvas.Cut(text, max(canvas.Width(text)-missing, 0))
		case p.Shorter != nil:
			ways := append([]string{text}, p.Shorter...)
			if p.Keep {
				room += canvas.Width(ways[len(ways)-1]) + 3
			}
			i := slices.IndexFunc(ways, func(way string) bool { return canvas.Width(way) <= room })
			if i < 0 {
				continue
			}
			text = ways[i]
			room -= canvas.Width(text) + 3
		default:
			if text = canvas.Cut(text, room); canvas.Width(text) < min(4, canvas.Width(p.Text)) {
				continue
			}
			room -= canvas.Width(text) + 3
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
		if above := y - 1; w.Later && w.Ready && len(w.Rows) > 0 {
			c.Put(v.Cols-10, above, "[ Later ]", canvas.Press, Send)
		}
	case w.Ready:
		c.Put(v.Cols-9, y, "[ Send ]", canvas.Press, Send)
	default:
		c.Put(v.Cols-9, y, "[ Send ]", canvas.Dim, Send)
	}
}

func (w Writing) recipient(cols int) string {
	for _, way := range w.Who {
		label := "[ " + way[w.WhoNow].Label + " ▾ ]"
		if canvas.Width(label)+1 <= min(cols-boxLeft-boxRight-2, max(11, cols/2)) {
			return label
		}
	}
	return ""
}

// Put the choices above the draft only while the opener is active.
// Leave the last ten cells clear for Later.
func (w Writing) choices(cols, most int) []line {
	if !w.Choosing {
		return nil
	}
	room := cols - 2
	if w.Later && w.Ready {
		room -= 10
	}
	for _, way := range w.Who {
		var rows []line
		used := room
		for i, b := range way {
			text := "[ " + b.Label + " ]"
			if i == w.Highlight {
				text = "[●" + b.Label + " ]"
			}
			size := canvas.Width(text)
			if size > room {
				rows = nil
				break
			}
			if used+1+size > room {
				rows = append(rows, nil)
				used = 0
			} else {
				j := len(rows) - 1
				rows[j] = append(rows[j], piece{text: " "})
				used++
			}
			j := len(rows) - 1
			rows[j] = append(rows[j], piece{text, canvas.Press, b.ID})
			used += size
		}
		if len(rows) > 0 && len(rows) <= most {
			return rows
		}
	}
	return nil
}

// paintBox paints the message box and returns the row it begins on.
func (s *Screen) paintBox(c *canvas.Canvas, v View, f *Frame) int {
	w := v.Writing
	var fileRows [][]Button
	used := v.Cols
	for i, file := range slices.Concat(w.Files, w.Folded) {
		file.Label = canvas.Cut(file.Label, max(v.Cols-14, 8))
		if i < len(w.Files) {
			file.Label += " ×" // a click takes it out
		}
		width := canvas.Width(file.Label) + 6
		if used+width > v.Cols-2 {
			fileRows, used = append(fileRows, nil), 0
		}
		fileRows[len(fileRows)-1] = append(fileRows[len(fileRows)-1], file)
		used += width
	}
	most := max(v.Rows-1-1-topRows-leastBody, 1)
	choices := w.choices(v.Cols, most-1)
	who := len(choices)
	most -= who
	height := min(len(w.Rows), boxMost, most)
	if room := most - height; len(fileRows) > room {
		fileRows = fileRows[len(fileRows)-room:]
	}
	first := min(max(w.Row-height+1, 0), len(w.Rows)-height)
	top := v.Rows - 1 - height - who - len(fileRows) - 1

	c.Put(0, top, strings.Repeat("─", v.Cols), canvas.Dim, "")
	if v.Notice != "" {
		c.Put(1, top, " "+canvas.Cut(v.Notice, v.Cols-4)+" ", canvas.Accent, "")
	} else {
		c.Put(1, top, " "+canvas.Cut(w.Label, v.Cols-4)+" ", canvas.Dim, Box)
	}
	for i, row := range fileRows {
		x := 1
		for _, file := range row {
			x = c.Put(x, top+1+i, "[ "+file.Label+" ]", canvas.Press, file.ID) + 1
		}
	}
	for i, row := range choices {
		end := v.Cols - 1
		if w.Later && w.Ready {
			end -= 10
		}
		row.paint(c, max(1, end-canvas.Width(row.text())), top+1+len(fileRows)+i)
	}
	y := top + 1 + len(fileRows) + who
	c.Clear(0, y, v.Cols, height, Box)
	for i := range height {
		c.Put(boxLeft, y+i, w.Rows[first+i], canvas.Plain, Box)
	}
	if len(w.Rows) == 1 && w.Rows[0] == "" {
		c.Put(boxLeft, y, canvas.Cut(w.Hint, w.BoxWidth(v.Cols)), canvas.Dim, Box)
	}
	last := y + height - 1
	c.Clear(0, last, boxLeft, 1, "")
	right := boxLeft + w.BoxWidth(v.Cols)
	c.Clear(right, last, v.Cols-right, 1, "")
	if label := w.recipient(v.Cols); label != "" {
		c.Put(right+1, last, label, canvas.Press, w.Opener.ID)
	}
	c.Put(1, last, "[ + ]", canvas.Press, Attach)
	paintSend(c, v)
	f.boxX, f.boxY, f.boxFirst = boxLeft, y, first
	f.CursorX, f.CursorY = boxLeft+w.Col, y+w.Row-first
	return top
}

// paintBody paints the end of the conversation, or where it is scrolled to,
// between two rows.
func (s *Screen) paintBody(c *canvas.Canvas, v View, top, bottom int) {
	s.height = bottom - top
	lines := s.conversation(v)
	if s.scroll > 0 && len(lines) > s.total {
		s.scroll += len(lines) - s.total // hold still what is being read
	}
	s.total = len(lines)
	if start, ok := s.starts[s.goal]; ok && s.goal != 0 {
		s.scroll = max(len(lines)-s.height-start, 0)
	}
	s.goal = 0
	s.scroll = min(s.scroll, max(len(lines)-s.height, 0))
	first := max(len(lines)-s.height-s.scroll, 0)
	pairs := s.pairs
	for i, l := range lines[first:min(first+s.height, len(lines))] {
		at := first + i
		for len(pairs) > 0 && pairs[0].end <= at {
			pairs = pairs[1:]
		}
		if len(pairs) > 0 && at >= pairs[0].start {
			p := pairs[0]
			height := min(first+s.height, p.end) - max(first, p.start)
			p.paint(c, top+i, at, first, height, s.scroll == 0)
		} else {
			l.paint(c, 1, top+i)
		}
	}
	if s.scroll > 0 {
		label := "[ ↓ Newest ]"
		c.Put(v.Cols-canvas.Width(label)-1, bottom-1, label, canvas.Press, Newest)
	}
}
