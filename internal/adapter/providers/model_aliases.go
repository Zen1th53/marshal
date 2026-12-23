package providers

import (
	"slices"
	"strings"
)

// SameModel matches a Claude CLI family alias to a versioned ID. Two
// different concrete releases are never interchangeable.
func SameModel(provider, a, b string) bool {
	if a == b {
		return true
	}
	if provider != "claude" && provider != "claude-code" {
		return false
	}
	alias := func(short, full string) bool {
		if !slices.Contains([]string{"opus", "sonnet", "fable", "haiku"}, short) {
			return false
		}
		version, ok := strings.CutPrefix(full, "claude-"+short+"-")
		if !ok || version == "" {
			return false
		}
		for _, part := range strings.Split(version, "-") {
			if part == "" || strings.Trim(part, "0123456789") != "" {
				return false
			}
		}
		return true
	}
	return alias(a, b) || alias(b, a)
}

func ContainsModel(provider string, models []string, id string) bool {
	return slices.ContainsFunc(models, func(m string) bool { return SameModel(provider, m, id) })
}
