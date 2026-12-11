package tui

import "regexp"

// A terminal shows no markdown: a worker's note written with **Changed** would
// show its asterisks. Only paired asterisk emphasis that opens at a word start
// is removed; file globs (*.go, a/**/b) and names with underscores
// (__init__.py) stay as they are.
var (
	markdownStrong = regexp.MustCompile(`(^|[\s(])\*\*([^*\s](?:[^*\n]*[^*\s])?)\*\*($|[\s).,;:!?])`)
	markdownStar   = regexp.MustCompile(`(^|[\s(])\*([^*\s](?:[^*\n]*[^*\s])?)\*($|[\s).,;:!?])`)
	// markdownCode is a command or a name between backticks: the terminal
	// shows the words, not the marks around them.
	markdownCode = regexp.MustCompile("`+([^`\n]+)`+")
)

// stripMarkdownEmphasis is text without its paired markdown emphasis markers.
func stripMarkdownEmphasis(text string) string {
	if text == "" {
		return text
	}
	// Twice, so two emphasised words next to each other (sharing the space
	// between them) are both cleared.
	for range 2 {
		text = markdownStrong.ReplaceAllString(text, "$1$2$3")
		text = markdownStar.ReplaceAllString(text, "$1$2$3")
	}
	return markdownCode.ReplaceAllString(text, "$1")
}
