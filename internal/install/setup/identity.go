package setup

// Identity tells whether Git knows the name and the email that belong on the
// user's commits. Marshal works without them.
func Identity(name, email string) Check {
	c := Check{Name: "Your name in Git", Ready: name != "" && email != "", CanWait: true}
	missing := "name and email"
	switch {
	case c.Ready:
		return c
	case name != "":
		missing = "email"
	case email != "":
		missing = "name"
	}
	c.Sentence = "Git does not know your " + missing + " yet, so commits made here can carry the name Marshal in place of yours."
	c.Label, c.Step = "Tell Git your name", GitName
	return c
}
