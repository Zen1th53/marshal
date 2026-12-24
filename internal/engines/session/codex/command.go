package codex

import (
	"regexp"
	"strings"
)

// around is the shell in which Codex runs every command. A shell from any other place
// stays in sight.
var around = regexp.MustCompile(`(?s)^(?:/(?:usr/(?:local/)?|opt/homebrew/)?bin/)?(?:bash|zsh|sh) -l?c (.+)$`)

// Command is a command without the shell around it. The user decides by it, so the shell
// goes only when it is certain what it runs: one word, in which it changes nothing.
func Command(whole string) string {
	found := around.FindStringSubmatch(whole)
	if found == nil {
		return whole
	}
	if inside, ok := word(found[1]); ok && strings.TrimSpace(inside) != "" {
		return inside
	}
	return whole
}

const plainRunes = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-./:=,+@%"

// word reads a text that is one word for a shell. It reports false when the text is more
// than that, or when the shell would put something else in its place.
func word(text string) (string, bool) {
	var out strings.Builder
	for text != "" {
		switch text[0] {
		case '\'':
			inside, rest, ok := strings.Cut(text[1:], "'")
			if !ok {
				return "", false
			}
			out.WriteString(inside)
			text = rest
		case '"':
			i := 1
			for ; i < len(text) && text[i] != '"'; i++ {
				switch text[i] {
				case '$', '`':
					return "", false
				case '\\':
					if i+1 < len(text) && strings.IndexByte("$`\"\\", text[i+1]) >= 0 {
						i++
					} else if i+1 < len(text) && text[i+1] == '\n' {
						return "", false
					}
				}
				out.WriteByte(text[i])
			}
			if i >= len(text) {
				return "", false
			}
			text = text[i+1:]
		case '\\':
			if len(text) < 2 || text[1] != '\'' {
				return "", false
			}
			out.WriteByte('\'')
			text = text[2:]
		default:
			if strings.IndexByte(plainRunes, text[0]) < 0 {
				return "", false
			}
			out.WriteByte(text[0])
			text = text[1:]
		}
	}
	return out.String(), true
}

var listing = regexp.MustCompile(`^List files in '(.+)'$`)

// Step is the title of a step in other words where those of the adapter can be untrue: it
// says "List files in" also of a single file, and of one that is not there.
func Step(title string) string {
	if found := listing.FindStringSubmatch(title); found != nil {
		return "Look at " + found[1]
	}
	return title
}
