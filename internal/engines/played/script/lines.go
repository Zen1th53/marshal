package script

import (
	"fmt"
	"strings"
)

// line is one line of a script with what stands below it.
type line struct {
	number     int
	key, value string
	text       []string // the lines behind a |
	below      []*line
}

func (l *line) wrong(format string, args ...any) error {
	return fmt.Errorf("line %d: %s", l.number, fmt.Sprintf(format, args...))
}

// all is the value and the text below it as one text.
func (l *line) all() string {
	if l.value == "" {
		return strings.Join(l.text, "\n")
	}
	return strings.Join(append([]string{l.value}, l.text...), "\n")
}

// layout puts the lines under each other as they are set in.
func layout(text string) (*line, error) {
	type level struct {
		*line
		depth, inner int // of itself, and of what is below it; -1 is not known yet
	}
	top := &line{}
	open := []*level{{top, -1, -1}}
	for i, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		words := strings.TrimLeft(raw, " ")
		one, depth := &line{number: i + 1}, len(raw)-len(words)
		if strings.TrimSpace(words) == "" || words[0] == '#' {
			continue
		}
		if words[0] == '\t' {
			return nil, one.wrong("it is set in by a tab; use spaces")
		}
		for open[len(open)-1].depth >= depth {
			open = open[:len(open)-1]
		}
		father := open[len(open)-1]
		if father.inner >= 0 && father.inner != depth {
			return nil, one.wrong("it is not set in as the lines before it")
		}
		father.inner = depth
		if words[0] == '|' {
			if father.line == top {
				return nil, one.wrong("this text belongs to no line")
			}
			father.text = append(father.text, strings.TrimPrefix(words[1:], " "))
			continue
		}
		if words = strings.TrimSpace(words); words[0] == '[' {
			one.key = words
		} else {
			key, value, _ := strings.Cut(words, ":")
			one.key, one.value = strings.TrimSpace(key), strings.TrimSpace(value)
		}
		father.below = append(father.below, one)
		open = append(open, &level{one, depth, -1})
	}
	return top, nil
}
