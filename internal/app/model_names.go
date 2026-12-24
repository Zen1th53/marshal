package app

import "strings"

// ModelNames is how a model id reads on screen, long and short:
// "gpt-6.1-sol" is "GPT-6.1-Sol" and "6.1-Sol", "claude-opus-5-5" is
// "Claude Opus 5.5" and "Opus 5.5" (a trailing date stamp goes). Any other
// id is shown as it is. An empty id gives "".
func ModelNames(id string) (long, short string) {
	var clean strings.Builder
	for _, r := range id {
		// '/' separates an OpenCode provider from its model
		// ("opencode/deepseek-v4.1-flash-free"); dropping it ran the two
		// names together.
		if clean.Len() < 40 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '/') {
			clean.WriteRune(r)
		}
	}
	id = clean.String()
	if id == "" {
		return "", ""
	}
	title := func(s string) string {
		if s == "" {
			return s
		}
		return strings.ToUpper(s[:1]) + s[1:]
	}
	lower := strings.ToLower(id)
	switch {
	case strings.HasPrefix(lower, "gpt-"):
		parts := strings.Split(id[4:], "-")
		for i := range parts {
			parts[i] = title(parts[i])
		}
		rest := strings.Join(parts, "-")
		return "GPT-" + rest, rest
	case strings.HasPrefix(lower, "claude-"):
		parts := strings.Split(id[7:], "-")
		if n := len(parts); n > 1 && len(parts[n-1]) == 8 && strings.Trim(parts[n-1], "0123456789") == "" {
			parts = parts[:n-1]
		}
		var words, nums []string
		for _, p := range parts {
			if p != "" && strings.Trim(p, "0123456789") == "" {
				nums = append(nums, p)
			} else {
				words = append(words, title(p))
			}
		}
		rest := strings.Join(words, " ")
		if len(nums) > 0 {
			rest = strings.TrimSpace(rest + " " + strings.Join(nums, "."))
		}
		return "Claude " + rest, rest
	}
	return id, id
}

// ModelDisplayName is the short name of a Claude model, also of an alias such as
// "opus", and the long name of any other.
func ModelDisplayName(id string) string {
	long, short := ModelNames(id)
	switch short {
	case "opus", "sonnet", "haiku", "fable":
		return strings.ToUpper(short[:1]) + short[1:]
	}
	if strings.HasPrefix(strings.ToLower(id), "claude-") {
		return short
	}
	return long
}
