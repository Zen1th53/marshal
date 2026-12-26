package screen

import (
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen/canvas"
	"github.com/Zen1th53/marshal/internal/terminal/screen/prose"
)

const (
	columnGap   = 2
	columnLeast = 8 // a narrower column is not made narrower still
)

func (l line) text() string {
	var b strings.Builder
	for _, p := range l {
		b.WriteString(p.text)
	}
	return b.String()
}

// tableLines lays a table out in columns, with a rule under its head. What does not fit is
// broken within its column; where even that has no room each row becomes a list.
func tableLines(t *prose.Table, width int) []line {
	var head []line
	for _, c := range t.Head {
		head = append(head, piecesOf(c))
	}
	rows := make([][]line, len(t.Rows))
	wide := make([]int, len(head))
	for i, c := range head {
		wide[i] = max(canvas.Width(c.text()), 1)
	}
	for r, row := range t.Rows {
		for i, c := range row {
			rows[r] = append(rows[r], piecesOf(c))
			wide[i] = max(wide[i], canvas.Width(rows[r][i].text()))
		}
	}
	room, need := width-columnGap*(len(wide)-1), 0
	for _, n := range wide {
		need += n
	}
	broken := need > room
	for ; need > room; need-- {
		widest := slices.Index(wide, slices.Max(wide))
		if wide[widest] <= columnLeast {
			return listedRows(head, rows, width)
		}
		wide[widest]--
	}
	lines := columns(head, wide, t.Sides)
	var rule []string
	for _, n := range wide {
		rule = append(rule, strings.Repeat("─", n))
	}
	lines = append(lines, plain(strings.Join(rule, strings.Repeat(" ", columnGap)), canvas.Dim))
	for i, row := range rows {
		if broken && i > 0 { // else nobody sees where a row ends
			lines = append(lines, nil)
		}
		lines = append(lines, columns(row, wide, t.Sides)...)
	}
	return lines
}

// columns is one row of a table, on as many lines as its longest cell needs.
func columns(cells []line, wide []int, sides []prose.Side) []line {
	parts, high := make([][]line, len(cells)), 0
	for i, c := range cells {
		parts[i] = wrapPieces(c, wide[i], 0)
		high = max(high, len(parts[i]))
	}
	lines := make([]line, high)
	for y := range lines {
		blank := 0 // cells to leave before the next text
		for i, part := range parts {
			var l line
			if y < len(part) {
				l = part[y]
			}
			free, before := wide[i]-canvas.Width(l.text()), 0
			switch sides[i] {
			case prose.Right:
				before = free
			case prose.Middle:
				before = free / 2
			}
			if len(l) > 0 {
				if blank+before > 0 {
					lines[y] = append(lines[y], piece{text: strings.Repeat(" ", blank+before)})
				}
				lines[y] = append(lines[y], l...)
				blank = free - before + columnGap
			} else {
				blank += wide[i] + columnGap
			}
		}
	}
	return lines
}

// listedRows names each cell by the head of its column, one under the other.
func listedRows(head []line, rows [][]line, width int) []line {
	if len(rows) == 0 {
		rows = [][]line{make([]line, len(head))}
	}
	var lines []line
	for r, row := range rows {
		if r > 0 {
			lines = append(lines, nil)
		}
		for i, c := range row {
			if len(c) == 0 && len(head[i]) == 0 {
				continue
			}
			whole := slices.Clone(head[i])
			if len(whole) > 0 {
				whole = append(whole, piece{text: ": "})
			}
			lines = append(lines, wrapPieces(append(whole, c...), width, 0)...)
		}
	}
	return lines
}
