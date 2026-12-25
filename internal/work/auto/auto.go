package auto

// Settle takes how an older Marshal left the project: the mode it saved, whether it
// still has the folder open, and for each of its Auto runs that did not end whether
// there is work of it. The project is in Manual now, whatever was saved.
// It returns one sentence for each thing the user should know. It is not known here when
// an older Marshal that is not open will go on with a run, so none is called closed.
func Settle(savedMode string, held bool, runs []bool) (notes []string) {
	if savedMode == "auto" {
		note := "Auto is locked and comes soon, so this project is now in Manual."
		if held {
			note = "Auto is locked and comes soon, so this Marshal has the project in Manual."
		}
		notes = append(notes, note)
	}
	for _, kept := range runs {
		note := "An Auto run of the older Marshal is not finished. It is not continued here, and this Marshal has delivered nothing of it."
		if held {
			note = "An Auto run of the older Marshal is not finished. It is left alone here, because the older Marshal still has this folder open and can go on with it or deliver it."
		}
		if kept && !held {
			note += " Its work is kept."
		}
		notes = append(notes, note)
	}
	return notes
}
