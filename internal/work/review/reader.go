package review

import "strings"

// Reader makes the reviewer's answer readable while it comes in pieces: the lines
// that are written for Marshal become plain ones. A line is held back until it is
// whole.
type Reader struct{ part string }

// Read takes a piece and returns the lines that are whole now.
func (r *Reader) Read(text string) string {
	r.part += text
	at := strings.LastIndexByte(r.part, '\n')
	if at < 0 {
		return ""
	}
	lines := strings.Split(r.part[:at], "\n")
	r.part = strings.Clone(r.part[at+1:])
	for i, line := range lines {
		lines[i] = plainly(line)
	}
	return strings.Join(lines, "\n") + "\n"
}

// Rest returns what is still held back.
func (r *Reader) Rest() string {
	line := r.part
	r.part = ""
	return plainly(line)
}

func plainly(line string) string {
	if nothing.MatchString(line) {
		return "The reviewer found nothing wrong."
	}
	m := finding.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return line
	}
	place := strings.Trim(m[2], " \t`*")
	if place != "" {
		place += ": "
	}
	return "- " + place + strings.TrimSpace(m[3]) + " (" + strings.ToLower(m[1]) + ")"
}
