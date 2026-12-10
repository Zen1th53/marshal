package marshal

import (
	"errors"
	"strings"
)

// ParseWorkerTestPrefix reads plain command words, allowing quotes around a
// complete word. The saved spelling is used in briefs and shell permissions.
func ParseWorkerTestPrefix(raw string) ([]string, error) {
	invalid := errors.New("worker-test-command needs a plain command prefix")
	if strings.ContainsAny(raw, "\r\n\x00;&|<>()*?[]{}$`\\") {
		return nil, invalid
	}
	var words []string
	for rest := strings.Trim(raw, " \t"); rest != ""; rest = strings.TrimLeft(rest, " \t") {
		if quote := rest[0]; quote == '"' || quote == '\'' {
			word, tail, ok := strings.Cut(rest[1:], string(quote))
			if !ok || tail != "" && tail[0] != ' ' && tail[0] != '\t' {
				return nil, invalid
			}
			words = append(words, word)
			rest = tail
			continue
		}
		end := strings.IndexAny(rest, " \t")
		if end < 0 {
			end = len(rest)
		}
		word := rest[:end]
		if strings.ContainsAny(word, "\"'") {
			return nil, invalid
		}
		words = append(words, word)
		rest = rest[end:]
	}
	if len(words) != 0 && words[0] == "" {
		return nil, invalid
	}
	return words, nil
}
