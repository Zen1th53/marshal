package archconform

import "strings"

// pyJoinLines joins the lines a backslash continues ("import a, \" then
// "b"), so a statement reads as one line. The text keeps its length and
// its line count: the newlines a logical line loses move to its end, so
// every later statement keeps its offset and its line number.
func pyJoinLines(masked string) string {
	if !strings.Contains(masked, "\\\n") && !strings.Contains(masked, "\\\r\n") {
		return masked
	}
	b := []byte(masked)
	n := len(b)
	out := make([]byte, 0, n)
	for i := 0; i < n; {
		if b[i] != '\\' || pyLineBreakAt(b, i+1) == 0 {
			out = append(out, b[i])
			i++
			continue
		}
		// A continued logical line: copy it with each backslash and break
		// turned into blanks, then put the breaks back at its end.
		var breaks []byte
		for i < n && b[i] != '\n' {
			if w := pyLineBreakAt(b, i+1); b[i] == '\\' && w > 0 {
				out = append(out, ' ')
				breaks = append(breaks, b[i+1:i+1+w]...)
				i += 1 + w
				continue
			}
			out = append(out, b[i])
			i++
		}
		out = append(out, breaks...)
	}
	return string(out)
}

// pyLineBreakAt is the width of the line break at i: 1 for "\n", 2 for
// "\r\n", 0 for none.
func pyLineBreakAt(b []byte, i int) int {
	switch {
	case i < len(b) && b[i] == '\n':
		return 1
	case i+1 < len(b) && b[i] == '\r' && b[i+1] == '\n':
		return 2
	}
	return 0
}
