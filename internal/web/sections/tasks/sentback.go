package tasks

import "strings"

// repaired is the line that work writes between what a worker said and what it said after
// Marshal had sent its work back.
const repaired = "After repair:"

// saidMost is how many letters of that a page gets with every change.
const saidMost = 2000

// sentBack is what the user reads before accepting work that was sent back, one paragraph to a
// line, or empty. Nobody else tells that something they ordered may be gone from it.
func (r Run) sentBack() string {
	var out []string
	if r.TakenOut != "" {
		out = append(out, r.TakenOut)
	}
	if r.Unchanged {
		out = append(out, "It was sent back, and nothing was changed.")
	}
	if says := r.afterRepair(); says != "" {
		out = append(out, "Marshal sent this back because it broke a rule of the tree. The worker then says:", says)
	}
	return strings.Join(out, "\n")
}

// afterRepair is what the worker said last, without what it asks to have connected: that has
// its own place.
func (r Run) afterRepair() string {
	said, there := "", false
	for line := range strings.Lines(r.Report) {
		line = strings.TrimSpace(line)
		switch {
		case line == repaired:
			said, there = "", true
		case there && line != "" && !strings.HasPrefix(line, "Join:"):
			said += line + "\n"
		}
	}
	said = strings.TrimSpace(said)
	if letters := []rune(said); len(letters) > saidMost {
		said = strings.TrimSpace(string(letters[:saidMost])) + "…" // the opened work has the whole report
	}
	return said
}
