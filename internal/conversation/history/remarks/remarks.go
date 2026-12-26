package remarks

import "strings"

// Lines groups remarks by turn in the conversation heading. A checkpoint
// replaces the reply body independently of these lines.
type Lines map[string][]string

// Add appends in display order.
func (l *Lines) Add(turn string, lines ...string) {
	if len(lines) == 0 {
		return
	}
	if *l == nil {
		*l = Lines{}
	}
	(*l)[turn] = append((*l)[turn], lines...)
}

// With returns the searchable text of one turn.
func (l Lines) With(turn, text string) string {
	if len(l[turn]) == 0 {
		return text
	}
	return text + "\n" + strings.Join(l[turn], "\n")
}
