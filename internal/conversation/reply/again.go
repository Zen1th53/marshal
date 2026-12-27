package reply

import "github.com/Zen1th53/marshal/internal/conversation/reply/again"

// Lost is what the engine is told with a message that Marshal sent before it
// ended by accident.
func Lost() string { return again.Lost() }

// Limited is what the engine is told with a message whose reply a limit cut
// off, or "" when nothing of the reply had arrived.
func Limited(arrived string) string { return again.Limited(arrived) }

// Arrived collects the full reply for a permission check before shortening.
func Arrived(parts []Part) string {
	arrived := ""
	for _, p := range parts {
		switch {
		case p.Text != "":
			arrived += p.Text + "\n"
		case p.Added != nil:
			arrived += "[The user added meanwhile: " + p.Added.Text + "]\n"
			for _, f := range p.Added.Files {
				arrived += "[with the file: " + f.Path + "]\n"
			}
		case p.Activity != nil:
			state := "done"
			if p.Activity.State != Done {
				state = "not finished"
			}
			arrived += "[" + p.Activity.Title + ": " + state + "]\n"
		}
	}
	return arrived
}
