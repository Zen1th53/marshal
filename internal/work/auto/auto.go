package auto

import "strings"

// Answer is what Auto always says.
const Answer = "locked: soon"

// Settle takes how an older Marshal left the project: the mode it saved, whether it
// still has the folder open, and for each of its Auto runs that did not end the
// branches with its work. It returns the mode the project has now, which is always
// Manual, and one sentence for each thing the user should know. It is not known here
// when an older Marshal that is not open will go on with a run, so none is called closed.
func Settle(savedMode string, held bool, runs [][]string) (mode string, notes []string) {
	if savedMode == "auto" {
		note := "Auto is locked and comes soon, so this project is now in Manual."
		if held {
			note = "Auto is locked and comes soon, so this Marshal has the project in Manual."
		}
		notes = append(notes, note)
	}
	for _, branches := range runs {
		note := "An Auto run of the older Marshal is not finished. It is not continued here, and this Marshal has delivered nothing of it."
		if held {
			note = "An Auto run of the older Marshal is not finished. It is left alone here, because the older Marshal still has this folder open and can go on with it or deliver it."
		}
		switch last := len(branches) - 1; {
		case last == 0:
			note += " Its work is on the branch " + branches[0] + "."
		case last > 0:
			note += " Its work is on the branches " + strings.Join(branches[:last], ", ") + " and " + branches[last] + "."
		}
		notes = append(notes, note)
	}
	return "manual", notes
}
