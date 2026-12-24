package state

const (
	heading = `What goes on in the project now, as Marshal knows it. The user did not write this. Answer from it when they ask, and do not bring it up otherwise.
Where something waits for the user, they decide it with a click on its card in Marshal: tell them so, and do not decide it for them. When they ask what waits, or what comes next, name what waits by its title and say what is to be decided. When nothing here waits, say that no plan, build, review or merge waits. The ids are for your tools: never write one to the user.
`
	nothing = "Nothing of what Marshal told you before about work in the project is going on any more, and nothing of it waits for the user."
)

// Tell returns what the engine has to be told, or "" when it knows it. told is
// what it was told last, and now is what is true.
func Tell(told, now string) string {
	switch now {
	case told:
		return ""
	case "":
		return nothing
	}
	return heading + now
}
