package screen

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen/canvas"
	"github.com/Zen1th53/marshal/internal/terminal/screen/prose"
)

// line is one row of the conversation.
type line []piece

type piece struct {
	text  string
	style canvas.Style
	click string
}

func (l line) paint(c *canvas.Canvas, y int) {
	x := 1
	for _, p := range l {
		x = c.Put(x, y, p.text, p.style, p.click)
	}
}

func plain(text string, style canvas.Style) line { return line{{text: text, style: style}} }

// conversation is every row of the conversation, the moving line and the chips.
func (s *Screen) conversation(v View) []line {
	width := min(v.Cols-4, textMost)
	var lines []line
	seen := make(map[int]known, len(v.Entries))
	for _, e := range v.Entries {
		k, ok := s.known[e.Key]
		if !ok || k.rev != e.Rev || k.width != width {
			k = known{e.Rev, width, entryLines(e, width)}
		}
		seen[e.Key] = k
		lines = append(lines, k.lines...)
	}
	s.known = seen
	if len(v.Entries) == 0 {
		lines = append(lines, nil)
		for _, text := range v.Greeting {
			for _, row := range canvas.Wrap(text, width) {
				lines = append(lines, plain(row, canvas.Plain))
			}
		}
	}
	if v.Moving.Word != "" {
		lines = append(lines, nil, movingLine(v.Moving, width))
	}
	if v.Card != nil {
		lines = append(lines, entryLines(*v.Card, width)...)
	}
	if len(v.Chips) > 0 {
		lines = append(append(lines, nil), buttonLines(v.Chips, nil, width)...)
	}
	return lines
}

func entryLines(e Entry, width int) []line {
	var lines []line
	wrapped := func(first, rest, text string, mark, style canvas.Style) {
		for i, row := range canvas.Wrap(text, width-canvas.Width(first)) {
			lead := first
			if i > 0 {
				lead = rest
			}
			lines = append(lines, line{{text: lead, style: mark}, {text: row, style: style}})
		}
	}
	if e.At != "" && e.Kind != You {
		lines = append(lines, nil, line{{text: "Marshal", style: canvas.Strong}, {text: "  " + e.At, style: canvas.Dim}})
	} else if e.Kind != You && e.Kind != Step {
		lines = append(lines, nil)
	}
	switch e.Kind {
	case You:
		lines = append(lines, nil, line{{text: "▌ You", style: canvas.Strong}, {text: "  " + e.At, style: canvas.Dim}})
		if e.Text != "" {
			wrapped("▌ ", "▌ ", e.Text, canvas.Accent, canvas.Plain)
		}
		for _, name := range e.Files {
			lines = append(lines, line{{text: "▌ ", style: canvas.Accent}, {text: canvas.Cut("+ "+name, width-2), style: canvas.Dim}})
		}
	case Reply:
		lines = append(lines, replyLines(e.Text, width)...)
	case Step:
		mark, style := "• ", canvas.Accent
		if e.State == Done {
			mark, style = "✓ ", canvas.Good
		} else if e.State == Failed {
			mark, style = "✗ ", canvas.Bad
		} else if e.State == Refused {
			mark, style = "– ", canvas.Dim
		}
		lines = append(lines, line{{text: mark, style: style}, {text: canvas.Cut(e.Text, width-2), style: canvas.Dim}})
	case Question:
		head := "┌ " + canvas.Cut(cmp.Or(e.Title, "Question"), width-3) + " "
		lines = append(lines, plain(head+strings.Repeat("─", max(width-canvas.Width(head), 0)), canvas.Accent))
		wrapped("│ ", "│ ", e.Text, canvas.Accent, canvas.Strong)
		if e.More != "" {
			wrapped("│ ", "│ ", e.More, canvas.Accent, canvas.Plain)
		}
		if e.Answer != "" {
			wrapped("│ ✓ ", "│   ", e.Answer, canvas.Accent, canvas.Plain)
		} else {
			lines = append(append(lines, plain("│", canvas.Accent)),
				buttonLines(e.Choices, line{{text: "│ ", style: canvas.Accent}}, width)...)
		}
		lines = append(lines, plain("└"+strings.Repeat("─", max(width-1, 0)), canvas.Accent))
	case Facts:
		wrapped("", "", e.Text, canvas.Dim, canvas.Dim)
	case Trouble:
		wrapped("! ", "  ", e.Text, canvas.Bad, canvas.Plain)
		lines = append(lines, buttonLines(e.Choices, line{{text: "  "}}, width)...)
	}
	return lines
}

// buttonLines puts buttons beside each other while they fit. One that is wider
// than a row takes several, and every one of them can be clicked.
func buttonLines(buttons []Button, lead line, width int) []line {
	var lines []line
	used := width + 1
	room := width
	for _, p := range lead {
		room -= canvas.Width(p.text)
	}
	for _, b := range buttons {
		label := strings.Join(strings.Fields(canvas.Clean(b.Label)), " ")
		if canvas.Width(label)+4 > room {
			rows := canvas.Wrap(label, room-4)
			for i, row := range rows {
				open, end := "  ", "  "
				if i == 0 {
					open = "[ "
				}
				if i == len(rows)-1 {
					end = " ]"
				}
				lines = append(lines, append(line{}, append(lead, piece{open + row + end, canvas.Press, b.ID})...))
			}
			used = width + 1
			continue
		}
		size := canvas.Width(label) + 4
		if used+2+size > room {
			lines = append(lines, append(line{}, lead...))
			used = 0
		} else {
			lines[len(lines)-1] = append(lines[len(lines)-1], piece{text: "  "})
			used += 2
		}
		lines[len(lines)-1] = append(lines[len(lines)-1], piece{"[ " + label + " ]", canvas.Press, b.ID})
		used += size
	}
	return lines
}

// wave is a small light that runs to and fro while something is at work.
func wave(beat int) line {
	const cells = 7
	at := beat % (2*cells - 2)
	if at >= cells {
		at = 2*cells - 2 - at
	}
	var l line
	for i := range cells {
		switch max(at-i, i-at) {
		case 0:
			l = append(l, piece{text: "●", style: canvas.Press})
		case 1:
			l = append(l, piece{text: "•", style: canvas.Accent})
		default:
			l = append(l, piece{text: "·", style: canvas.Dim})
		}
	}
	return l
}

func movingLine(m Moving, width int) line {
	l := wave(m.Beat)
	head := " " + canvas.Cut(m.Word, width-len(l)-10) // room for the time
	used := len(l) + canvas.Width(head)
	l = append(l, piece{text: head, style: canvas.Accent})
	if m.For >= time.Second {
		took := fmt.Sprintf("  %d s", int(m.For.Seconds()))
		l = append(l, piece{text: took, style: canvas.Dim})
		used += len(took)
	}
	rows := strings.Split(strings.TrimSpace(m.Thought), "\n")
	if thought := rows[len(rows)-1]; thought != "" && width-used > 10 {
		l = append(l, piece{text: "  " + canvas.Cut(prose.Words(thought), width-used-2), style: canvas.Dim})
	}
	return l
}

var looks = map[prose.Look]canvas.Style{prose.Strong: canvas.Strong, prose.Code: canvas.Name,
	prose.File: canvas.Name, prose.Web: canvas.Link}

func replyLines(text string, width int) []line {
	var lines []line
	for _, l := range prose.Lines(canvas.Clean(text)) {
		if l.Code {
			for _, row := range canvas.Wrap(l.Spans[0].Text, width-2) {
				lines = append(lines, plain("  "+row, canvas.Name))
			}
			continue
		}
		var pieces line
		for _, s := range l.Spans {
			p := piece{text: s.Text, style: looks[s.Look]}
			if s.Address != "" {
				p.click = Open + s.Address
			}
			pieces = append(pieces, p)
		}
		lines = append(lines, wrapPieces(pieces, width)...)
	}
	return lines
}

// wrapPieces breaks a line into rows; every word keeps its look and its click.
func wrapPieces(pieces line, width int) []line {
	var whole strings.Builder
	for _, p := range pieces {
		whole.WriteString(p.text)
	}
	text, at := whole.String(), 0
	var lines []line
	for _, row := range canvas.Wrap(text, width) {
		for !strings.HasPrefix(text[at:], row) {
			at++ // a space the break has swallowed
		}
		from, to := at, at+len(row)
		var l line
		start := 0
		for _, p := range pieces {
			end := start + len(p.text)
			if a, b := max(from, start), min(to, end); a < b {
				l = append(l, piece{p.text[a-start : b-start], p.style, p.click})
			}
			start = end
		}
		lines, at = append(lines, l), to
	}
	return lines
}
