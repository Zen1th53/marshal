package prose

import (
	"regexp"
	"strings"
)

// Side is where the text of a column stands.
type Side int

const (
	Left Side = iota
	Middle
	Right
)

// Table is rows of cells. All rows have as many cells as there are Sides.
type Table struct {
	Head  [][]Span
	Rows  [][][]Span
	Sides []Side
}

var ruler = regexp.MustCompile(`^ {0,3}\|?\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?\s*$`)

// table reads the table that begins with the first of these rows, and tells how many of
// them it takes; nil when none begins there. It is one only with the ruler under its head.
func table(all []string) (*Table, int) {
	if len(all) < 2 || !strings.Contains(all[0], "|") || !strings.Contains(all[1], "|") || !ruler.MatchString(all[1]) {
		return nil, 0
	}
	head, under := cells(all[0]), cells(all[1])
	if len(head) != len(under) {
		return nil, 0
	}
	t := &Table{}
	for i, u := range under {
		side := Left
		if strings.HasSuffix(u, ":") {
			if side = Right; strings.HasPrefix(u, ":") {
				side = Middle
			}
		}
		t.Sides = append(t.Sides, side)
		t.Head = append(t.Head, spans(head[i], Strong))
	}
	size := 2
	for ; size < len(all) && strings.Contains(all[size], "|") && !fence.MatchString(all[size]); size++ {
		row := make([][]Span, len(head))
		for i, c := range cells(all[size]) {
			if i < len(row) {
				row[i] = spans(c, Plain)
			} else { // a bar too many: nothing of it is lost
				row[len(row)-1] = append(row[len(row)-1], spans(" | "+c, Plain)...)
			}
		}
		t.Rows = append(t.Rows, row)
	}
	return t, size
}

// cells are the texts between the bars of a row. A bar in code or behind a backslash is text.
func cells(row string) []string {
	row = strings.TrimPrefix(strings.TrimSpace(row), "|")
	var all []string
	var b strings.Builder
	for i := 0; i < len(row); i++ {
		switch {
		case strings.HasPrefix(row[i:], `\|`):
			b.WriteByte('|')
			i++
		case row[i] == '`':
			rest := row[i:]
			marks := len(rest) - len(strings.TrimLeft(rest, "`"))
			size := marks
			if end := strings.Index(rest[marks:], rest[:marks]); end > 0 {
				size = end + 2*marks
			}
			b.WriteString(strings.ReplaceAll(rest[:size], `\|`, "|"))
			i += size - 1
		case row[i] == '|':
			all = append(all, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(row[i])
		}
	}
	if last := strings.TrimSpace(b.String()); last != "" || len(all) == 0 {
		all = append(all, last)
	}
	return all
}
