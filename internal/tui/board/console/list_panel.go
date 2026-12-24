package console

import (
	"strings"

	"github.com/rivo/uniseg"
)

// ListRow is one line of a ListPanel: an action with its command or key, or a
// key with what it does.
type ListRow struct {
	Text, Hint string
	Off        bool   // it cannot run now
	Group      string // the heading over it, when it begins a group
}

// ListPanel is a short list in the Console's own frame: the Actions of
// Ctrl+K, and the keys of ?. Like the other panels it is a bottom sheet, or a
// right split from 100 columns.
type ListPanel struct {
	Title    string
	Query    string // what was typed to search, shown on top
	Rows     []ListRow
	KeyList  bool // Text is a key and Hint its words; no row is selected
	Selected int
	Scroll   int      // first visible row while scrolling or hovering
	Foot     []string // keys and words in turn: "enter", " run  "
	Note     string   // said in place of Foot
	Empty    string   // when there is no row
}

// ListPlace says where the rows of a painted panel are: row First of the list is
// on line Top, and Shown rows follow.
type ListPlace struct {
	Top, First, Shown, Width int
	Most                     int   // the furthest Scroll
	Lines                    []int // the panel's line of each shown row
}

func splitPanel(cols int) (width int, side bool) {
	if cols >= 100 {
		return min(62, cols*48/100), true
	}
	return cols, false
}

// Render returns the panel's lines, each of the panel's own width.
func (p ListPanel) Render(v StatusView, cols, height int) ([]string, ListPlace) {
	if cols <= 0 || height <= 0 {
		return nil, ListPlace{}
	}
	w, side := splitPanel(cols)
	b := panelBody{StatusView: v, width: w - 4}
	if side {
		b.width++
	}
	place := ListPlace{Width: w}
	if b.width < 6 || height < 5 {
		return []string{v.paintStatus(v.field(p.Title, w), statusBold, false)}, place
	}
	foot := p.foot(&b)
	extra := 2
	if foot != "" {
		extra++
	}
	if p.Query != "" {
		extra++
	}
	total := max(1, len(p.Rows))
	heads := 0
	for _, r := range p.Rows {
		if r.Group != "" {
			heads++
		}
	}
	// The headings go first when the window is too short for them.
	if heads > 0 && (side && total+heads+extra+1 > height || !side && total+heads+extra > min(height, max(7, height*68/100))) {
		heads = 0
	}
	total += heads
	h := min(height, total+extra, max(7, height*68/100))
	if side {
		h = height
		if foot != "" {
			extra++
		}
	}
	room := max(1, h-extra)
	place.Most = max(0, len(p.Rows)-room+heads)
	if heads > 0 {
		place.Most = 0 // everything is in sight
	}
	first := min(p.Scroll, place.Most)
	if !p.KeyList && (p.Selected < first || p.Selected >= first+room) {
		first = min(place.Most, max(0, p.Selected-room+1))
	}
	place.First, place.Shown = first, min(room, len(p.Rows)-first)

	rule := v.glyph("─", "-")
	vertical := b.paint(v.glyph("│", "|"), statusMuted)
	blank := b.paint(statusSpaces(b.width), statusNormal)
	pad := b.paint(" ", statusNormal)
	left, right := vertical+pad, pad+vertical
	var lines []string
	if side {
		right = pad
		lines = append(lines, left+b.paint(v.field(p.Title, b.width), statusBold)+right, left+blank+right)
	} else {
		title := " " + strings.TrimSpace(v.field(p.Title, w-8)) + " "
		lines = append(lines, b.paint(v.glyph("┌", "+")+rule, statusMuted)+b.paint(title, statusBold)+
			b.paint(strings.Repeat(rule, max(0, w-3-uniseg.StringWidth(title)))+v.glyph("┐", "+"), statusMuted))
	}
	if p.Query != "" {
		query := v.fit(p.Query, b.width-3)
		lines = append(lines, left+b.paint(v.glyph("› ", "> "), statusAccent)+
			b.paint(query, statusNormal)+b.paint(v.glyph("▍", "|"), statusAccent)+
			b.paint(statusSpaces(b.width-3-uniseg.StringWidth(query)), statusNormal)+right)
	}
	place.Top = len(lines)
	next := first
	for i := range room - heads {
		row := blank
		switch {
		case next < len(p.Rows):
			if group := p.Rows[next].Group; heads > 0 && group != "" {
				lines = append(lines, left+b.paint(b.field(group, b.width), statusMuted)+right)
			}
			row = p.row(&b, next)
			place.Lines = append(place.Lines, len(lines))
			next++
		case i == 0 && len(p.Rows) == 0:
			row = b.paint(v.field(p.Empty, b.width), statusMuted)
		}
		lines = append(lines, left+row+right)
	}
	if foot != "" {
		if side {
			lines = append(lines, left+blank+right)
		}
		lines = append(lines, left+foot+right)
	}
	if !side {
		bottom := strings.Repeat(rule, w-2)
		if place.Most > 0 && w >= 13 {
			bottom = strings.Repeat(rule, w-13) + " j/k more " + rule
			if !p.KeyList {
				bottom = strings.Repeat(rule, w-9) + " more " + rule
			}
		}
		lines = append(lines, b.paint(v.glyph("└", "+")+bottom+v.glyph("┘", "+"), statusMuted))
	}
	for len(lines) < h {
		lines = append(lines, left+blank+right)
	}
	return lines[:min(len(lines), h)], place
}

func (p ListPanel) row(b *panelBody, i int) string {
	r := p.Rows[i]
	if p.KeyList {
		key := min(max(9, uniseg.StringWidth(r.Text)+1), b.width)
		return b.paint(b.field(r.Text, key), statusAccent) + b.paint(b.field(r.Hint, b.width-key), statusNormal)
	}
	hint := min(20, max(0, b.width-32))
	mark, tone := "  ", statusNormal
	if i == p.Selected {
		mark, tone = b.glyph("› ", "> "), statusBold
	}
	if r.Off {
		tone = statusMuted
	}
	text := b.width - 2 - hint
	if hint > 0 {
		text--
	}
	line := b.paint(mark, statusAccent) + b.paint(b.field(r.Text, text), tone)
	if hint > 0 {
		line += b.paint(" "+b.field(r.Hint, hint), statusMuted)
	}
	return line
}

func (p ListPanel) foot(b *panelBody) string {
	if p.Note != "" {
		return b.paint(b.field(p.Note, b.width), statusMuted)
	}
	if len(p.Foot) == 0 {
		return ""
	}
	return b.keyWords(p.Foot, b.width)
}

// keyWords paints keys and their words in turn, cut to width.
func (v StatusView) keyWords(parts []string, width int) string {
	var out strings.Builder
	used := 0
	for i, part := range parts {
		room := width - used
		if room <= 0 {
			break
		}
		part = v.fit(part, room)
		tone := statusNormal
		if i%2 == 0 {
			tone = statusAccent
		}
		out.WriteString(v.paintStatus(part, tone, false))
		used += uniseg.StringWidth(part)
	}
	out.WriteString(v.paintStatus(statusSpaces(width-used), statusNormal, false))
	return out.String()
}

// fit cuts s to at most w cells.
func (v StatusView) fit(s string, w int) string {
	if uniseg.StringWidth(s) <= w {
		return s
	}
	return strings.TrimRight(v.field(s, w), " ")
}

// Arrows names the keys that move while letters are typed.
func (v StatusView) Arrows() string { return v.glyph("↑↓", "Up/Dn") }
