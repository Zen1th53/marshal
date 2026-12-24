package quiet

import (
	"slices"
	"strings"
	"unicode"
)

// Mode is one permission mode as the engine tells it.
type Mode struct {
	ID    string
	Name  string
	About string
}

var (
	// wide are words of an id or a name that let the engine do something by itself.
	wide = []string{"accept", "agent", "all", "allow", "auto", "bypass", "danger", "dangerous", "edit", "edits", "execute",
		"full", "run", "skip", "trust", "unrestricted", "write", "yolo"}
	// lets are words of a description that do the same.
	lets = []string{"unrestricted", "automatically", "without asking", "without approval", "bypass", "accepts all",
		"full access", "not read only", "never ask", "never asks"}
	// reads are words of a description that promise that nothing is changed.
	reads = []string{"read only", "readonly", "only read", "only reads", "without changing", "without making changes",
		"no changes", "cannot change", "cannot edit", "does not change", "does not edit"}
)

// Least returns the mode in which the engine does least: one that only reads, or else one
// that only plans. The engine's own words decide, and its description must not say
// otherwise. A user's own mode with such a word somewhere in its name does not count. ok
// is false when no mode is surely of that kind.
func Least(modes []Mode) (id string, ok bool) {
	best := 0
	for _, m := range modes {
		if r := rank(m); r > best {
			best, id = r, m.ID
		}
	}
	return id, best > 0
}

func rank(m Mode) int {
	name, title, about := plain(m.ID), plain(m.Name), plain(m.About)
	for _, word := range append(strings.Fields(name), strings.Fields(title)...) {
		if slices.Contains(wide, word) {
			return 0
		}
	}
	if m.ID == "" || says(about, lets) {
		return 0
	}
	called := func(names ...string) bool {
		return slices.Contains(names, strings.TrimSuffix(name, " mode")) || slices.Contains(names, strings.TrimSuffix(title, " mode"))
	}
	switch {
	case called("read only", "readonly", "read"):
		return 3
	case called("plan", "plan only", "planning"):
		return 2
	case says(about, reads):
		return 1
	}
	return 0
}

func says(text string, any []string) bool {
	return slices.ContainsFunc(any, func(words string) bool { return strings.Contains(" "+text+" ", " "+words+" ") })
}

// plain writes a text as small words with one space between them: "acceptEdits" and
// "accept-edits" are both "accept edits".
func plain(text string) string {
	var out strings.Builder
	small := false
	for _, r := range text {
		if unicode.IsUpper(r) && small {
			out.WriteByte(' ')
		}
		small = unicode.IsLower(r)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out.WriteRune(unicode.ToLower(r))
		} else {
			out.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(out.String()), " ")
}
