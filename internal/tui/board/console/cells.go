package console

import (
	"strings"
	"unicode"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/rivo/uniseg"
)

type ink int

const (
	normal ink = iota
	bold
	dim
	accent
	warn
	inverse
	status
)

// Use explicit 256-colour pairs so contrast doesn't depend on the
// terminal's default background. Reset each span before returning it.
func (v View) paint(i ink, text string) string {
	if v.Plain || text == "" {
		return text
	}
	fg, bg := "253", "232"
	muted, sky, amber, bar := "247", "75", "215", "235"
	if v.Light {
		fg, bg = "233", "231"
		muted, sky, amber, bar = "240", "24", "94", "254"
	}
	attr := ""
	switch i {
	case bold:
		attr = "1;"
	case dim:
		fg = muted
	case accent:
		fg = sky
	case warn:
		fg = amber
	case inverse:
		attr = "1;7;"
	case status:
		bg = bar
	}
	return "\x1b[" + attr + "38;5;" + fg + ";48;5;" + bg + "m" + text + "\x1b[0m"
}

func (v View) symbol(glyph, fallback string) string {
	if v.ASCII {
		return fallback
	}
	return glyph
}

// CaretCol is the column of the caret in the prompt row, counted from 1.
func (v View) CaretCol() int {
	at := uniseg.StringWidth(v.symbol("›", ">")) + 1 + uniseg.StringWidth(clean(displayText(v.Draft)))
	if v.Cols >= 4 {
		at += 2
	}
	return max(1, min(v.Cols, at))
}

func (v View) prompt() string {
	w := v.Cols
	prefix := v.symbol("›", ">")
	if w >= 4 {
		prefix = " " + prefix + " "
	}
	room := w - len([]rune(prefix))
	draft := clean(displayText(v.Draft))
	if v.Keys {
		draft += clean(displayText(v.After))
		if draft == "" {
			draft = "tab to type"
		}
		return v.paint(dim, prefix+pad(v.fit(draft, room), room))
	}
	row := v.paint(accent, prefix)
	if room == 0 {
		return row
	}
	under, after, wide := " ", "", 1
	if v.After != "" {
		if first, rest, n, _ := uniseg.FirstGraphemeClusterInString(clean(displayText(v.After)), -1); n > 0 && n <= room {
			under, after, wide = first, rest, n
		}
	}
	// Keep the last complete graphemes beside the caret.
	for n := uniseg.StringWidth(draft); n > room-wide; {
		_, rest, size, _ := uniseg.FirstGraphemeClusterInString(draft, -1)
		draft = rest
		n -= size
	}
	return row + v.paint(normal, draft) + v.paint(inverse, under) + v.paint(normal, pad(v.fit(after, room-wide-uniseg.StringWidth(draft)), room-wide-uniseg.StringWidth(draft)))
}

func (v View) status(b vm.Board) string {
	focus, hint := " TYPE ", " tab keys "
	if v.Keys {
		focus, hint = " KEYS ", " ? keys "
	}
	if v.Cols < 6 {
		focus = strings.TrimSpace(focus)
	}
	focus = focus[:min(len(focus), v.Cols)]
	room := v.Cols - len(focus)
	var text string
	if v.Status != nil {
		text = clean(displayText(v.Status(b, room)))
	} else {
		mode := b.Top.WorkMode
		if b.Top.ChooseWorkMode {
			mode = "choose mode"
		}
		engine := strings.TrimSpace(b.Marshal.Provider + " " + b.Marshal.Model)
		for _, part := range []string{mode, engine, b.Top.Project} {
			if part == "" {
				continue
			}
			next := " " + clean(displayText(part)) + " "
			if text != "" {
				next = v.symbol("›", ">") + next
			}
			if uniseg.StringWidth(text+next) <= room {
				text += next
			}
		}
		if uniseg.StringWidth(text)+len(hint) <= room {
			text = pad(text, room-len(hint)) + hint
		}
	}
	return v.paint(inverse, focus) + v.paint(status, pad(v.fit(text, room), room))
}

func (v View) line(text string, i ink) string {
	margin := min(1, v.Cols/2)
	return v.paint(i, pad(spaces(margin)+v.fit(clean(text), max(1, v.Cols-2)), v.Cols))
}

func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, text)
}

func spaces(n int) string        { return strings.Repeat(" ", max(n, 0)) }
func pad(s string, n int) string { return s + spaces(n-uniseg.StringWidth(s)) }

func (v View) fit(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if uniseg.StringWidth(s) <= n {
		return s
	}
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		n -= g.Width()
		if n < 1 {
			start, _ := g.Positions()
			return s[:start] + v.symbol("…", "~")
		}
	}
	return s
}

func wrap(text string, width int) []string {
	var out []string
	for _, paragraph := range strings.Split(text, "\n") {
		var line strings.Builder
		used := 0
		for _, word := range strings.Fields(clean(paragraph)) {
			if used > 0 {
				if used+1+uniseg.StringWidth(word) > width {
					out = append(out, line.String())
					line.Reset()
					used = 0
				} else {
					line.WriteByte(' ')
					used++
				}
			}
			g := uniseg.NewGraphemes(word)
			for g.Next() {
				if g.Width() > width {
					continue
				}
				if used+g.Width() > width {
					out = append(out, line.String())
					line.Reset()
					used = 0
				}
				line.WriteString(g.Str())
				used += g.Width()
			}
		}
		out = append(out, line.String())
	}
	return out
}
