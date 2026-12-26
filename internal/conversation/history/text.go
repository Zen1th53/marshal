package history

import (
	"slices"
	"strings"
	"unicode"
)

const (
	titleLength = 60 // characters
	around      = 40 // characters shown on each side of a found text
)

// shorten makes one short line of a text.
func shorten(text string) string {
	line := []rune(strings.Join(strings.Fields(text), " "))
	if len(line) <= titleLength {
		return string(line)
	}
	cut := titleLength - 1
	for i := cut; i > titleLength/2; i-- {
		if line[i] == ' ' {
			cut = i
			break
		}
	}
	return string(line[:cut]) + "…"
}

// search looks for wanted in text and returns the words around the first place.
func search(text, wanted string) (excerpt string, ok bool) {
	runes, looked, want := []rune(text), lower(text), lower(wanted)
	at := -1
	for i := 0; i+len(want) <= len(looked) && at < 0; i++ {
		if slices.Equal(looked[i:i+len(want)], want) {
			at = i
		}
	}
	if at < 0 {
		return "", false
	}
	from, to := max(0, at-around), min(len(runes), at+len(want)+around)
	excerpt = strings.Join(strings.Fields(string(runes[from:to])), " ")
	if from > 0 {
		excerpt = "…" + excerpt
	}
	if to < len(runes) {
		excerpt += "…"
	}
	return excerpt, true
}

// lower keeps the number of characters, so that places match the original.
func lower(text string) []rune {
	runes := []rune(text)
	for i, r := range runes {
		runes[i] = unicode.ToLower(r)
	}
	return runes
}
