package thought

import (
	"strings"
	"unicode/utf8"
)

// kept is how many characters of one thought stay.
const kept = 16_000

// Keep is a whole thought as it is saved: without the empty space around it, and of
// a very long one only the end, which led to what came next. "" is nothing to keep.
func Keep(text string) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= kept {
		return text
	}
	all := []rune(text)
	text = string(all[len(all)-kept:])
	if _, rest, found := strings.Cut(text, "\n"); found && strings.TrimSpace(rest) != "" {
		text = rest
	}
	return "…\n" + strings.TrimSpace(text)
}
