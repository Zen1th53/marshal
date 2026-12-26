package room

// Conversation is one conversation with the room its text takes.
type Conversation struct {
	ID    string
	Bytes int64
	Frees int64 // what is won when its old text goes; 0 when it has to stay
}

// Choose returns the conversations that have to give up their text, given all
// from the oldest to the newest. Room is made from 7/8 of the limit on, down to
// 3/4 of it, so that it is not needed again at once.
func Choose(all []Conversation, limit int64) []string {
	used := int64(0)
	for _, c := range all {
		used += c.Bytes
	}
	if used < limit/8*7 {
		return nil
	}
	var chosen []string
	for _, c := range all {
		if used <= limit/4*3 {
			break
		}
		if c.Frees > 0 {
			chosen = append(chosen, c.ID)
			used -= c.Frees
		}
	}
	return chosen
}
