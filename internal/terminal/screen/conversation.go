package screen

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen/canvas"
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
		}
		lines = append(lines, line{{text: mark, style: style}, {text: canvas.Cut(e.Text, width-2), style: canvas.Dim}})
	case Question:
		lines = append(lines, plain("┌ Question "+strings.Repeat("─", max(width-11, 0)), canvas.Accent))
		wrapped("│ ", "│ ", e.Text, canvas.Accent, canvas.Strong)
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

var beats = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

func movingLine(m Moving, width int) line {
	head := string(beats[m.Beat%len(beats)]) + " " + canvas.Cut(m.Word, width-10) // room for the time
	l := line{{text: head, style: canvas.Accent}}
	used := canvas.Width(head)
	if m.For >= time.Second {
		took := fmt.Sprintf("  %d s", int(m.For.Seconds()))
		l = append(l, piece{text: took, style: canvas.Dim})
		used += len(took)
	}
	rows := strings.Split(strings.TrimSpace(m.Thought), "\n")
	if thought := rows[len(rows)-1]; thought != "" && width-used > 10 {
		l = append(l, piece{text: "  " + canvas.Cut(plainWords(thought), width-used-2), style: canvas.Dim})
	}
	return l
}

// The marks of markdown that a terminal would show as they are. Only marks in
// pairs around words go, so names like *.go and __init__.py stay.
var (
	strongMarks = regexp.MustCompile(`(^|[\s(])\*\*([^*\s](?:[^*\n]*[^*\s])?)\*\*($|[\s).,;:!?])`)
	starMarks   = regexp.MustCompile(`(^|[\s(])\*([^*\s](?:[^*\n]*[^*\s])?)\*($|[\s).,;:!?])`)
	codeMarks   = regexp.MustCompile("`+([^`\n]+)`+")
	heading     = regexp.MustCompile(`^#{1,6} +(.+)$`)
)

func plainWords(text string) string {
	for range 2 { // two marked words can share the space between them
		text = strongMarks.ReplaceAllString(text, "$1$2$3")
		text = starMarks.ReplaceAllString(text, "$1$2$3")
	}
	return codeMarks.ReplaceAllString(text, "$1")
}

func replyLines(text string, width int) []line {
	var lines []line
	code := false
	for _, row := range strings.Split(strings.TrimSpace(canvas.Clean(text)), "\n") {
		if strings.HasPrefix(strings.TrimSpace(row), "```") {
			code = !code
			continue
		}
		style, indent := canvas.Plain, ""
		if code {
			style, indent = canvas.Accent, "  "
		} else if m := heading.FindStringSubmatch(row); m != nil {
			style, row = canvas.Strong, plainWords(m[1])
		} else {
			row = plainWords(row)
		}
		for _, part := range canvas.Wrap(row, width-len(indent)) {
			lines = append(lines, plain(indent+part, style))
		}
	}
	return lines
}
