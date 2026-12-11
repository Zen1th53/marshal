package tui

import "strings"

const shortRunDigits = 6

// runIDDigits is the digits of a run id "RUN-<digits>" without the zeros the
// clock leaves at its end ("RUN-1796971328144061000" has three on a Mac), or
// false when the id has another shape.
func runIDDigits(id string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.ToUpper(strings.TrimSpace(id)), "RUN-")
	if !ok || rest == "" {
		return "", false
	}
	for _, r := range rest {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	if trimmed := strings.TrimRight(rest, "0"); trimmed != "" {
		rest = trimmed
	}
	return rest, true
}

// shortRunID is a run id as the screen shows it: "RUN-1796971328144061000"
// reads "run …144061", the last six digits once the trailing zeros are
// dropped. Display only: a command the owner types and anything stored keep
// the whole id.
func shortRunID(id string) string {
	return shortRunIDLen(id, shortRunDigits)
}

func shortRunIDLen(id string, n int) string {
	digits, ok := runIDDigits(id)
	if !ok || len(digits) <= n {
		return strings.TrimSpace(id)
	}
	return "run …" + digits[len(digits)-n:]
}

// shortRunIDs gives every id of the rows shown its short form, with as many
// more digits as it takes for no two rows to read alike.
func shortRunIDs(ids []string) []string {
	out := make([]string, len(ids))
	for n := shortRunDigits; ; n++ {
		seen := make(map[string]int, len(ids))
		clash := false
		for i, id := range ids {
			out[i] = shortRunIDLen(id, n)
			if j, dup := seen[out[i]]; dup && ids[j] != id {
				clash = true
			}
			seen[out[i]] = i
		}
		if !clash || n > 40 {
			return out
		}
	}
}
