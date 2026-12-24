package auto

import "fmt"

// Answer is what Auto always says.
const Answer = "locked: soon"

// Settle takes how an earlier Marshal left the project: its saved mode, and the
// branches of Auto runs that did not end. It returns the mode the project has
// now, which is always Manual, and one sentence for each thing the user should know.
func Settle(savedMode string, branches []string) (mode string, notes []string) {
	if savedMode == "auto" {
		notes = append(notes, "Auto is locked and comes soon, so this project is now in Manual.")
	}
	for _, branch := range branches {
		notes = append(notes, fmt.Sprintf("An unfinished Auto run was closed and nothing of it was delivered. Its work is on the branch %s.", branch))
	}
	return "manual", notes
}
