package screen

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen/canvas"
)

// paintPage paints a list over the conversation, under the Actions button. A
// click beside it closes it; the top line keeps its own buttons.
func paintPage(c *canvas.Canvas, p Page, f *Frame) {
	width := min(pageMost, c.Cols-2)
	x, y := c.Cols-width-1, 1
	inner := width - 4
	fixed := 3 // the two borders and the line with the title
	if p.Find {
		fixed++
	}
	remark := []string{}
	if p.Remark != "" {
		remark = canvas.Wrap(p.Remark, inner)
	}
	room := max(c.Rows-1-y-fixed-len(remark), 1)
	first, count := 0, len(p.Rows)
	if count > room {
		count = max(room-2, 1) // two rows say that there is more
		first = min(max(p.Selected-count/2, 0), len(p.Rows)-count)
	}
	more := len(p.Rows) > room
	height := fixed + count + len(remark)
	if more {
		height += 2
	}

	for row := 1; row < c.Rows; row++ {
		c.Reclick(0, row, c.Cols, Close)
	}
	c.Clear(x, y, width, height, inside)
	c.Put(x, y, "┌"+strings.Repeat("─", width-2)+"┐", canvas.Accent, "")
	for row := y + 1; row < y+height-1; row++ {
		c.Put(x, row, "│", canvas.Accent, "")
		c.Put(x+width-1, row, "│", canvas.Accent, "")
	}
	c.Put(x, y+height-1, "└"+strings.Repeat("─", width-2)+"┘", canvas.Accent, "")

	y++
	end := x + width - 2
	c.Put(x+2, y, canvas.Cut(p.Title, inner-20), canvas.Strong, "")
	c.Put(end-9, y, "[ Close ]", canvas.Press, Close)
	if p.Back {
		c.Put(end-19, y, "[ Back ]", canvas.Press, Back)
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
	if more {
		y++
		if first > 0 {
			c.Put(x+2, y, "[ ↑ More ]", canvas.Press, Earlier)
		}
	}
	for i := first; i < first+count; i++ {
		y++
		paintRow(c, p.Rows[i], x+2, y, inner, i == p.Selected)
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

func paintRow(c *canvas.Canvas, r Row, x, y, width int, selected bool) {
	style, id, lead := canvas.Plain, r.ID, "  "
	switch {
	case r.Head:
		style, id, lead = canvas.Strong, "", ""
	case r.Off:
		style, id = canvas.Dim, ""
	case selected:
		style = canvas.Chosen
	}
	if r.Mark {
		lead = "● "
	}
	c.Put(x, y, strings.Repeat(" ", width), style, id)
	note := canvas.Cut(r.Note, width/2)
	c.Put(x, y, lead+canvas.Cut(r.Label, width-len(note)-4), style, id)
	if style == canvas.Plain {
		style = canvas.Dim
	}
	c.Put(x+width-canvas.Width(note), y, note, style, id)
}

func firstChar(text string) (string, int) {
	for i := range text {
		if i > 0 {
			return text[:i], i
		}
	}
	return text, len(text)
}
