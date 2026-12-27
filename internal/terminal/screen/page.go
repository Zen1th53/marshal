package screen

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen/canvas"
	"github.com/Zen1th53/marshal/internal/terminal/screen/prose"
)

// PageText is the width that words have on a page.
func PageText(cols int, wide bool, at Place) int {
	if at == Beside {
		cols = besideWidth(cols)
	}
	return max(pageWidth(cols, wide)-4, 2)
}

func pageWidth(cols int, wide bool) int {
	if wide {
		return min(wideMost, cols-2)
	}
	return min(pageMost, cols-2)
}

// besideLeast is the width a window needs for a page beside the conversation, and
// belowLeast the height for one under it.
const (
	besideLeast = 110
	belowLeast  = 32
)

// Fits returns the place itself, or Over when the window is too small for it.
func Fits(p Place, cols, rows int) Place {
	if p == Beside && cols < besideLeast || p == Below && rows < belowLeast {
		return Over
	}
	return p
}

func besideWidth(cols int) int { return cols / 2 }

// place is a part of the window: its corner, its width, and the row under it.
type place struct{ x, y, width, bottom int }

// paintPage paints a list over the conversation, under the Actions button and,
// where there is room, above the message box, which begins at bottom. A click
// beside it closes it; the top line keeps its own buttons.
func paintPage(c *canvas.Canvas, p Page, at place, f *Frame) {
	width := pageWidth(at.width, p.Wide)
	x, y, bottom := at.x+at.width-width-1, at.y, at.bottom
	inner := width - 4
	fixed := 3 // the two borders and the line with the title
	airy := c.Rows >= 24
	if airy {
		fixed++ // a line under the title
	}
	if p.Find {
		fixed++
	}
	var field []string
	if p.Field != nil {
		field = p.Field.Rows
		f.fieldFirst = max(p.Field.Row-fieldMost+1, 0)
		field = field[f.fieldFirst:min(f.fieldFirst+fieldMost, len(field))]
		fixed += len(field) + 2 // its label and a free line
	}
	remark := []string{}
	if p.Remark != "" {
		remark = canvas.Wrap(p.Remark, inner)
	}
	if bottom < 12 {
		bottom = c.Rows - 1
	}
	room := max(bottom-y-fixed-len(remark), 1)
	first, count := 0, len(p.Rows)
	more := count > room
	if more {
		count = max(room-2, 1) // two rows say that there is more
		first = min(max(p.First, 0), len(p.Rows)-count)
		if p.Show >= 0 {
			first = max(min(first, p.Show), p.Show-count+1)
		}
	}
	f.PageFirst, f.PageRoom = first, count
	height := fixed + count + len(remark)
	if more {
		height += 2
	}
	f.page, f.pageRows = place{x: x, y: y, width: width}, height
	boxX, boxY := f.CursorX, f.CursorY
	defer func() {
		if p.Asleep {
			f.CursorX, f.CursorY = boxX, boxY
		}
	}()

	if p.Place == Over {
		for row := 1; row < c.Rows; row++ {
			c.Reclick(0, row, c.Cols, Close)
		}
		c.Clear(x-1, y+1, 1, height-1, Close) // a little air beside the words behind it
	}
	c.Clear(x, y, width, height, inside)
	c.Put(x, y, "┌"+strings.Repeat("─", width-2)+"┐", canvas.Dim, "")
	for row := y + 1; row < y+height-1; row++ {
		c.Put(x, row, "│", canvas.Dim, "")
		c.Put(x+width-1, row, "│", canvas.Dim, "")
	}
	c.Put(x, y+height-1, "└"+strings.Repeat("─", width-2)+"┘", canvas.Dim, "")

	y++
	end := x + width - 2
	left := end - 9
	c.Put(left, y, "[ Close ]", canvas.Press, Close)
	if p.Back {
		left -= 10
		c.Put(left, y, "[ Back ]", canvas.Press, Back)
	}
	if label := "[ " + p.Turn.Label + " ]"; p.Turn.ID != "" && left-x-2 > canvas.Width(label)+20 {
		left -= canvas.Width(label) + 2
		c.Put(left, y, label, canvas.Press, p.Turn.ID)
	}
	c.Put(x+2, y, canvas.Cut(p.Title, max(left-x-3, 1)), canvas.Strong, "")
	if airy {
		y++
		c.Put(x, y, "├"+strings.Repeat("─", width-2)+"┤", canvas.Dim, "")
	}
	f.CursorX = -1
	if p.Find {
		y++
		at := c.Put(x+2, y, "Find: ", canvas.Dim, "")
		// The end of what is looked for stays visible.
		text, col := p.FindText, p.FindCol
		for col > inner-8 && text != "" {
			_, size := firstChar(text)
			col -= canvas.Width(text[:size])
			text = text[size:]
		}
		c.Put(at, y, canvas.Cut(text, inner-6), canvas.Plain, "")
		f.CursorX, f.CursorY = at+col, y
	}
	if p.Field != nil {
		y++
		c.Put(x+2, y, canvas.Cut(p.Field.Label, inner), canvas.Dim, "")
		f.fieldX, f.fieldY = x+4, y+1
		for _, row := range field {
			y++
			c.Put(x+2, y, "▌ ", canvas.Accent, "")
			c.Clear(x+4, y, inner-2, 1, Field)
			c.Put(x+4, y, row, canvas.Plain, Field)
		}
		y++
		f.CursorX, f.CursorY = x+4+p.Field.Col, f.fieldY+p.Field.Row-f.fieldFirst
	}
	if more {
		y++
		if first > 0 {
			c.Put(x+2, y, "[ ↑ More ]", canvas.Press, Earlier)
		}
	}
	for i := first; i < first+count; i++ {
		y++
		paintRow(c, p.Rows[i], x+2, y, inner)
		if i == p.Pointer {
			c.Put(x+1, y, "›", canvas.Press, "")
		}
	}
	if more {
		y++
		if first+count < len(p.Rows) {
			c.Put(x+2, y, "[ ↓ More ]", canvas.Press, Later)
		}
	}
	style := canvas.Dim
	if p.RemarkBad {
		style = canvas.Bad
	}
	for _, row := range remark {
		y++
		c.Put(x+2, y, row, style, "")
	}
}

var tones = [...]canvas.Style{Normal: canvas.Plain, Quiet: canvas.Dim, Fine: canvas.Good, Wrong: canvas.Bad}

// WrapButtons gives each part of a long button the same click target.
// Do this before scrolling so every line is reachable.
func (p *Page) WrapButtons(width int) {
	var rows []Row
	for i, r := range p.Rows {
		if !r.Push || canvas.Width(r.Label)+4+min(r.Indent, width/3) <= width {
			if rows != nil {
				rows = append(rows, r)
			}
			continue
		}
		if rows == nil {
			rows = append([]Row{}, p.Rows[:i]...)
		}
		lines := canvas.Wrap(r.Label, width-min(r.Indent, width/3)-4)
		for j, label := range lines {
			r.Label, r.continued, r.continues = label, j > 0, j < len(lines)-1
			rows = append(rows, r)
		}
	}
	if rows != nil {
		p.Rows = rows
	}
}

func paintRow(c *canvas.Canvas, r Row, x, y, width int) {
	if side := "[ " + r.Side.Label + " ]"; r.Side.ID != "" && canvas.Width(side) < width/2 {
		width -= canvas.Width(side) + 2
		defer c.Put(x+width+2, y, side, canvas.Press, r.Side.ID)
	}
	indent := min(r.Indent, width/3)
	style, id, lead := canvas.Plain, r.ID, "  "
	switch {
	case r.Words:
		c.Put(x, y, strings.Repeat(" ", width), canvas.Plain, id)
		c.Put(x+indent, y, canvas.Cut(r.Label, width-indent), tones[r.Tone], id)
		return
	case r.Push:
		open, end := "[ ", " ]"
		if r.continued {
			open = "  "
		}
		if r.continues {
			end = "  "
		}
		style = canvas.Press
		if r.Off {
			style, id = canvas.Dim, ""
		}
		c.Put(x+indent, y, open+r.Label+end, style, id)
		return
	case r.Head:
		style, id, lead = canvas.Accent, "", ""
	case r.Off:
		style, id = canvas.Dim, ""
	case r.Locked:
		style = canvas.Dim
	}
	if r.Mark { // the one mark for what is chosen
		lead, style = "● ", canvas.Press
	}
	c.Put(x, y, strings.Repeat(" ", width), canvas.Plain, id)
	note := canvas.Cut(r.Note, width/2)
	c.Put(x+indent, y, lead+canvas.Cut(r.Label, width-indent-canvas.Width(note)-4), style, id)
	c.Put(x+width-canvas.Width(note), y, note, canvas.Dim, id)
}

func firstChar(text string) (string, int) {
	for i := range text {
		if i > 0 {
			return text[:i], i
		}
	}
	return text, len(text)
}

// Wrap breaks plain words into rows of a width, as they are painted.
func Wrap(text string, width int) []string { return canvas.Wrap(text, width) }

// Words is text without the marks of markdown. The rows of a table are laid out for a width.
func Words(text string, width int) string {
	var rows []string
	for _, l := range prose.Lines(canvas.Clean(text)) {
		if l.Table != nil {
			for _, one := range tableLines(l.Table, width) {
				rows = append(rows, one.text())
			}
			continue
		}
		row := ""
		for _, s := range l.Spans {
			row += s.Text
		}
		rows = append(rows, row)
	}
	return strings.Join(rows, "\n")
}
