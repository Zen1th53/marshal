package setup

// Identity checks the Git settings for commits. A first message needs no commit.
func Identity(name, email string) Check {
	name, email = single(name), single(email)
	c := Check{Name: "Your name in Git", Ready: name != "" && email != "", CanWait: true}
	missing := "name and email address"
	switch {
	case c.Ready:
		return c
	case name != "":
		missing = "email address"
	case email != "":
		missing = "name"
	}
	c.Sentence = "Your Git settings are missing your " + missing + ". Workers cannot start unless Git knows your name and email address."
	c.Label, c.Step = "Tell Git your name", GitName
	return c
}
