package recall

import (
	"slices"
	"unicode/utf8"
)

// News is what an engine session does not know yet of the memory.
type News struct {
	First   bool     // the session was told nothing before, so Kept is all that is kept
	All     bool     // with First: Kept is known to be all
	Kept    []Memory // new, or with another text
	Renamed []Renamed
	Gone    []string // titles of kept notes that the user forgot
	Refused []string // titles of proposals of this conversation that the user dropped
	Emptied bool     // with First: notes were kept once, and none is now
}

// Renamed is a kept note that has another title now.
type Renamed struct{ Old, New string }

const (
	newsStart = "The memory of this project was changed since you last heard of it, and the user decided so. " +
		"What was said before about the notes named here, also that one still waits, is out of date. This only informs you and asks nothing of you.\n"
	newsFirst = "This is how the memory of this project stands now. " +
		"What was said before about it, also that a note named here still waits, is out of date. This only informs you and asks nothing of you.\n"
	newsKept    = "Kept now, because the user confirmed it (one with a title that you know takes the place of what you know):\n"
	newsNothing = "Nothing is kept now.\n"
	newsMore    = "More notes went than fit here.\n"
)

// mostLater is how many notes may wait for the next news. Of more, as after taking many
// from a file, the engine only hears that there are more, as with a large memory.
const mostLater = 10

// Tell writes the news for a session, in at most limit characters. It names no tool,
// because the second of two models has none. It is "" without news, or without room.
// left are the notes of Kept that should come with the next news, because these had no
// room for them.
func (n News) Tell(limit int) (text string, left []Memory) {
	var went []string
	for _, r := range n.Renamed {
		went = append(went, "“"+r.Old+"” is now called “"+r.New+"”.\n")
	}
	for _, title := range n.Refused {
		went = append(went, "The user decided not to keep the proposal “"+title+"”.\n")
	}
	for _, title := range n.Gone {
		went = append(went, "No longer kept: “"+title+"”.\n")
	}
	emptied := n.First && n.All && n.Emptied && len(n.Kept) == 0
	if len(n.Kept) == 0 && len(went) == 0 && !emptied {
		return "", nil
	}
	text = newsStart
	if n.First {
		text = newsFirst
	}
	size := utf8.RuneCountInString
	half := limit
	if len(n.Kept) > 0 { // the notes themselves need room too
		half = size(text) + (limit-size(text))/2
	}
	for i, line := range went {
		need := size(text + line)
		if i < len(went)-1 {
			need += size(newsMore)
		}
		if need > half {
			text += newsMore
			break
		}
		text += line
	}
	switch {
	case len(n.Kept) > 0:
		text += newsKept
		found := fillSaying(newestFirst(n.Kept), limit-size(text), blockMorePlain)
		text += found.Text
		if len(found.Memories) == 0 {
			text += blockMorePlain
		}
		if !n.First && found.Left <= mostLater && len(found.Memories)+len(went) > 0 { // else it never fits
			left = slices.DeleteFunc(slices.Clone(n.Kept), func(m Memory) bool {
				return slices.ContainsFunc(found.Memories, func(f Memory) bool { return f.ID == m.ID })
			})
		}
		if n.First && n.All && found.Left == 0 && size(text+allGiven) <= limit {
			text += allGiven
		}
	case n.First && n.All && size(text+newsNothing) <= limit:
		text += newsNothing
	}
	if size(text) > limit {
		return "", nil
	}
	return text, left
}
