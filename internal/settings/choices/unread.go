package choices

// Look is Value with one sentence that says that the choice could not be read and what
// counts in its place; "" when it is as it was made. It does not ask the engines.
func (b *Box) Look(id string) (value []byte, from From, note string, problem error) {
	data, from, err := b.Value(id)
	return data, from, b.unread(id, data, from, err), err
}

func (b *Box) unread(id string, data []byte, from From, err error) string {
	c, ok := find(id)
	if !ok || err == nil {
		return ""
	}
	what, instead := c.lost, c.instead
	if what == "" {
		what = "“" + c.title + "”"
	}
	switch {
	case from == FromUser:
		instead = "your choice for all projects counts"
	case id == Permissions && err != nil: // then no mode of an engine is safe to guess
		instead = "choose them for each conversation"
	case instead == "":
		instead = "“" + b.Say(id, data) + "” counts"
	}
	return "Marshal could not read in Settings " + what + ", so " + instead + "."
}
