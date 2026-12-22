package marshal

import "strings"

// UndeliveredWork is where the work of a run closed without delivery is.
type UndeliveredWork struct {
	// Integration is the branch of the merged work, "" when nothing merged.
	Integration string `json:",omitempty"`
	// Branches hold commits of tasks that were not merged.
	Branches []string `json:",omitempty"`
	// Folders are worktrees with changes no commit holds, relative to the
	// project.
	Folders []string `json:",omitempty"`
}

// Short is Place for a line that must never cut a name: without merged work
// it says only that nothing was merged.
func (w UndeliveredWork) Short() string {
	if w.Integration != "" {
		return "work on " + w.Integration
	}
	return "nothing merged"
}

// Place names the main place of the work in a few words, for a line that has
// no room for all of them.
func (w UndeliveredWork) Place() string {
	switch {
	case w.Integration != "":
		return "work on " + w.Integration
	case len(w.Branches) != 0:
		return "nothing merged · work on " + w.Branches[0]
	case len(w.Folders) != 0:
		return "nothing merged · work in " + w.Folders[0]
	}
	return "nothing merged"
}

// Sentences say in full where the work is.
func (w UndeliveredWork) Sentences() string {
	var out []string
	if w.Integration != "" {
		out = append(out, "The merged work stays on the branch "+w.Integration+".")
	} else {
		out = append(out, "Nothing was merged.")
	}
	if n := len(w.Branches); n == 1 {
		out = append(out, "Work that was not merged stays on the branch "+w.Branches[0]+".")
	} else if n > 1 {
		out = append(out, "Work that was not merged stays on the branches "+strings.Join(w.Branches, ", ")+".")
	}
	if n := len(w.Folders); n == 1 {
		out = append(out, "Unfinished files stay in the folder "+w.Folders[0]+".")
	} else if n > 1 {
		out = append(out, "Unfinished files stay in the folders "+strings.Join(w.Folders, ", ")+".")
	}
	return strings.Join(out, " ")
}
