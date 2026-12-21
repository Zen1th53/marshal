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
		r.text = v.glyph("› ", "> ") + r.text[indent:]
	}
	if streaming {
		last := &l.rows[len(l.rows)-1]
		cursor := v.glyph("▍", "|")
		if uniseg.StringWidth(last.text) < v.width() {
			last.text += cursor
		} else {
			key.offset = len(text)
			l.rows = append(l.rows, threadRow{key, prefix + cursor, threadAccent})
		}
	}
}

// Preserve indentation, hard breaks and complete graphemes, including in code.
func (l *ThreadLayout) wrap(key ThreadScroll, text, prefix string, tone threadTone) {
	width := l.view.width() - len(prefix)
	base := key.offset
	for paragraph := range strings.SplitSeq(text, "\n") {
		start, used := 0, 0
		g := uniseg.NewGraphemes(paragraph)
		for g.Next() {
			if used+g.Width() > width && used > 0 {
				end, _ := g.Positions()
				key.offset = base + start
				l.rows = append(l.rows, threadRow{key, prefix + paragraph[start:end], tone})
				start, used = end, 0
			}
			used += g.Width()
		}
		key.offset = base + start
		l.rows = append(l.rows, threadRow{key, prefix + paragraph[start:], tone})
		base += len(paragraph) + 1
	}
}

func (l *ThreadLayout) tool(key ThreadScroll, b vm.ThreadBlock, open bool) {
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
	name := strings.ReplaceAll(threadClean(b.Text), "\n", " ")
	w := v.width()
	row := state
	if room := w - 5 - len(state); room > 0 {
		short := v.fit(name, room)
		row = "  " + mark + " " + short + strings.Repeat(" ", room-uniseg.StringWidth(short)+1) + state
	}
	l.rows = append(l.rows, threadRow{key, row, tone})
	if open {
		// The projection has no arguments, output or duration.
		key.offset = 1
		l.wrap(key, "Tool: "+name+"\nState: "+state, strings.Repeat(" ", min(6, w-1)), threadDim)
	}
}

func (v ThreadView) line(text string, tone threadTone) string {
	text = strings.Repeat(" ", min(1, v.Cols-1)) + v.fit(text, v.width())
	text += strings.Repeat(" ", v.Cols-uniseg.StringWidth(text))
	if v.Plain {
		return text
	}
	fg := [...]string{"253", "75", "247", "75", "78", "215", "210"}
	bg := "232"
	if v.Light {
		fg = [...]string{"233", "24", "240", "24", "29", "94", "124"}
		bg = "231"
	}
	attr := ""
	if tone == threadPrompt {
		attr = "1;"
	}
	return "\x1b[" + attr + "38;5;" + fg[tone] + ";48;5;" + bg + "m" + text + "\x1b[0m"
}
