package tree

import "strings"

// Finding carries the complete sentence including the file and line.
type Finding struct {
	Text              string
	Existing, Unknown bool
}

type Check struct {
	// Refused marks a new break. The user can still accept it.
	Refused, Unclear bool
	First            string
	Findings         []Finding
	Limits           []string
}

// Lines keeps a new break visible even when there is also an unknown use.
func (c Check) Lines(all bool) string {
	var current, old, unknown []string
	firstUnknown := c.Unclear && !c.Refused
	for _, f := range c.Findings {
		if f.Text == c.First && !f.Existing {
			firstUnknown = firstUnknown || f.Unknown
			continue
		}
		if !all && (!c.Refused || f.Existing || f.Unknown) {
			continue
		}
		switch {
		case f.Existing:
			old = append(old, f.Text)
		case f.Unknown:
			unknown = append(unknown, f.Text)
		default:
			current = append(current, f.Text)
		}
	}
	if c.First != "" {
		if firstUnknown {
			unknown = append([]string{c.First}, unknown...)
		} else {
			current = append([]string{c.First}, current...)
		}
	}
	if len(old) > 0 {
		current = append(append(current, "They were there before"), old...)
	}
	if len(unknown) > 0 {
		current = append(append(current, "Not checked"), unknown...)
	}
	return strings.Join(current, "\n")
}
