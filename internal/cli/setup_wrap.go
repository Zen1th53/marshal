package cli

import (
	"io"
	"os"
	"strings"

	"github.com/rivo/uniseg"
	"golang.org/x/term"
)

// wrapForTerminal breaks the lines of text between words at the edge of the
// terminal out writes to, which would otherwise break them inside a word. An
// indented line keeps its indent, a list point's further lines start under its
// text. Without a terminal text is returned as it is.
func wrapForTerminal(out io.Writer, text string) string {
	file, ok := out.(*os.File)
	if !ok {
		return text
	}
	cols, _, err := term.GetSize(int(file.Fd()))
	if err != nil || cols < 20 {
		return text
	}
	return wrapLines(text, cols)
}

func wrapLines(text string, cols int) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if uniseg.StringWidth(line) <= cols {
			continue
		}
		body := strings.TrimLeft(line, " ")
		indent := line[:len(line)-len(body)]
		next := indent
		if strings.HasPrefix(body, "- ") {
			next += "  "
		}
		var wrapped strings.Builder
		used := 0
		for j, word := range strings.Fields(body) {
			width := uniseg.StringWidth(word)
			switch {
			case j == 0:
				wrapped.WriteString(indent)
				used = len(indent)
			case used+1+width > cols:
				wrapped.WriteString("\n" + next)
				used = len(next)
			default:
				wrapped.WriteByte(' ')
				used++
			}
			wrapped.WriteString(word)
			used += width
		}
		lines[i] = wrapped.String()
	}
	return strings.Join(lines, "\n")
}
