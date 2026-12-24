package link

import (
	"regexp"
	"strings"
)

// The key of a link is 43 letters and digits. After the address of this computer
// a shorter one counts too, since a text can be cut off in it.
var key = regexp.MustCompile(`(?:(https?://(?:127\.0\.0\.1|localhost):[0-9]+/)\?t=[A-Za-z0-9_-]{1,43}|\?t=[A-Za-z0-9_-]{43})`)

// border is what a terminal puts at the end and the beginning of a line; wrap is
// a line end with it. In a JSON text both are written with a backslash.
const border = `(?:[ \t│┃║|]|\\t)*`

var wrap = regexp.MustCompile(border + `(?:\r?\n|(?:\\r)?\\n)` + border)

// Text puts removed in the place of the key in every link to the Web window,
// also in one that is broken over several lines. Other lines stay as they are.
func Text(text, removed string) string {
	if !strings.Contains(text, "?") {
		return text
	}
	// The links are looked for in the text without its line ends. breaks holds
	// where, in the flat text, a line end was, and how much was left out up to it.
	var flat strings.Builder
	var breaks [][2]int
	from := 0
	for _, w := range wrap.FindAllStringIndex(text, -1) {
		flat.WriteString(text[from:w[0]])
		breaks = append(breaks, [2]int{flat.Len(), w[1] - flat.Len()})
		from = w[1]
	}
	flat.WriteString(text[from:])

	left := 0
	original := func(at int) int {
		for len(breaks) > 0 && breaks[0][0] <= at {
			left = breaks[0][1]
			breaks = breaks[1:]
		}
		return at + left
	}
	var out strings.Builder
	from = 0
	joined := flat.String()
	for _, m := range key.FindAllStringSubmatchIndex(joined, -1) {
		out.WriteString(text[from:original(m[0])])
		if m[2] >= 0 {
			out.WriteString(joined[m[2]:m[3]])
		}
		out.WriteString("?t=" + removed)
		from = original(m[1]-1) + 1
	}
	return out.String() + text[from:]
}
