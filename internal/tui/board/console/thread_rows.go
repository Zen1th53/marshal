package console

import (
	"strings"
	"unicode"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/rivo/uniseg"
)

type threadTone int

const (
	threadNormal threadTone = iota
	threadPrompt
	threadDim
	threadAccent
	threadOK
	threadWarn
	threadBad
	threadAdded // a line of a diff, on its own ground
	threadRemoved
)

func threadState(state vm.ThreadState) (string, threadTone) {
	switch state {
	case vm.ThreadComplete:
		return "complete", threadOK
	case vm.ThreadFailed, vm.ThreadRefused:
		return string(state), threadBad
	case vm.ThreadInterrupted:
		return "interrupted", threadWarn
	case vm.ThreadQueued, vm.ThreadRunning, vm.ThreadStreaming:
		return string(state), threadAccent
	default:
		return "unavailable", threadDim
	}
}

func threadClean(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r), r == '\u2028', r == '\u2029':
			return ' '
		}
		return r
	}, text)
}

func (l *ThreadLayout) message(key ThreadScroll, text string, prompt, streaming bool) {
	v := l.view
	indent := min(2, v.width()-1)
	prefix := strings.Repeat(" ", indent)
	tone := threadNormal
	if prompt {
		tone = threadPrompt
	}
	first := len(l.rows)
	text = threadClean(text)
	l.wrap(key, text, prefix, tone)
	if prompt && indent == 2 {
		r := &l.rows[first]
		r.suffix, r.suffixTone = r.text[indent:], threadPrompt
		r.text, r.tone = v.glyph("› ", "> "), threadAccent
	}
	if streaming {
		last := &l.rows[len(l.rows)-1]
		cursor := v.glyph("▍", "|")
		if uniseg.StringWidth(last.text) < v.width() {
			last.suffix, last.suffixTone = cursor, threadAccent
		} else {
			key.offset = len(text)
			l.rows = append(l.rows, threadRow{ThreadScroll: key, text: prefix + cursor, tone: threadAccent})
		}
	}
}

// Preserve indentation, hard breaks and complete graphemes, including in code.
func (l *ThreadLayout) wrap(key ThreadScroll, text, prefix string, tone threadTone) {
	width := l.view.width() - len(prefix)
	base := key.offset
	for paragraph := range strings.SplitSeq(text, "\n") {
		for start := 0; ; {
			end, next := threadBreak(paragraph[start:], width)
			key.offset = base + start
			l.rows = append(l.rows, threadRow{ThreadScroll: key, text: prefix + paragraph[start:start+end], tone: tone})
			start += next
			if start >= len(paragraph) {
				break
			}
		}
		base += len(paragraph) + 1
	}
}

// threadBreak returns the visible end and the next source byte. Only a
// separating space can be skipped. Leading indentation is part of the line.
func threadBreak(text string, width int) (int, int) {
	used, space := 0, -1
	content := false
	g := uniseg.NewGraphemes(text)
	for g.Next() {
		pos, _ := g.Positions()
		if g.Str() != " " {
			content = true
		} else if content {
			space = pos
		}
		if used > 0 && used+g.Width() > width {
			if space >= 0 {
				return space, space + 1
			}
			return pos, pos
		}
		used += g.Width()
	}
	return len(text), len(text)
}

func (l *ThreadLayout) tool(key ThreadScroll, b vm.ThreadBlock, open bool, outputID uint64, output string) {
	v := l.view
	state, tone := threadState(b.State)
	mark := "?"
	switch tone {
	case threadOK:
		mark = v.glyph("✓", "+")
	case threadAccent:
		mark = v.glyph("●", "*")
	case threadBad, threadWarn:
		mark = "!"
	}
	name := toolSummary(b)
	if v.Interactive {
		m := vm.MarkOf(string(b.State))
		mark, state = m.Sign(v.ASCII), m.Word
		if open {
			name = "- " + name
		} else {
			name = "+ " + name
		}
	}
	if took := toolTime(b, v.Now); took != "" {
		state = took + " " + state
	}
	w := v.width()
	row := threadRow{ThreadScroll: key, text: state, tone: threadDim}
	if room := w - 5 - uniseg.StringWidth(state); room > 0 {
		short := v.fit(name, room)
		row.text, row.tone = "  "+mark+" ", tone
		row.suffixTone = threadDim
		row.suffix = short + strings.Repeat(" ", room-uniseg.StringWidth(short)+1) + state
	}
	l.rows = append(l.rows, row)
	if open {
		details := "Tool: " + threadClean(b.Text) + "\nState: " + vm.MarkOf(string(b.State)).Word
		if b.Detail != "" {
			details += "\n" + threadClean(b.Detail)
		}
		if b.ID == outputID && output != "" {
			details += "\n" + threadClean(output)
		}
		key.offset = 1
		l.wrap(key, details, strings.Repeat(" ", min(6, w-1)), threadDim)
	}
}

func (v ThreadView) line(r threadRow) string {
	// Measure and clip before inserting any style sequences.
	text := v.fit(r.text+r.suffix, v.width())
	left := strings.Repeat(" ", min(1, v.Cols-1))
	right := strings.Repeat(" ", v.Cols-len(left)-uniseg.StringWidth(text))
	if v.Plain {
		return left + text + right
	}
	if r.suffix != "" && strings.HasPrefix(text, r.text) {
		return v.paint(left+r.text, r.tone) + v.paint(text[len(r.text):]+right, r.suffixTone)
	}
	return v.paint(left+text+right, r.tone)
}

func (v ThreadView) paint(text string, tone threadTone) string {
	fg := [...]string{"253", "253", "247", "75", "78", "215", "210", "78", "210"}
	bg := "232"
	if v.Light {
		fg = [...]string{"233", "233", "240", "24", "29", "94", "124", "29", "124"}
		bg = "231"
	}
	if tone == threadAdded || tone == threadRemoved {
		grounds := [...]string{"22", "52"}
		if v.Light {
			grounds = [...]string{"194", "224"}
		}
		bg = grounds[tone-threadAdded]
	}
	attr := ""
	if tone == threadPrompt {
		attr = "1;"
	}
	return "\x1b[" + attr + "38;5;" + fg[tone] + ";48;5;" + bg + "m" + text + "\x1b[0m"
}
