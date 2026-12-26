package reply

import "github.com/Zen1th53/marshal/internal/conversation/reply/earlier"

// How many characters of the earlier turns an engine is told: usual when the
// size of its context is not known, and otherwise about a quarter of it, within
// bounds. A token has about three characters.
const (
	usual = 96_000
	least = 8_000
	most  = 512_000
)

// Said is what was said in one earlier turn, without thinking and activities.
type Said struct {
	User  string
	Reply string
}

// Before returns the earlier turns as a text for an engine session that does
// not know them, or "" when there are none. context is the size of the engine's
// context in tokens, or 0. whole is false when a part had to be left out.
func Before(turns []Said, context int) (text string, whole bool) {
	var all []earlier.Turn
	for _, t := range turns {
		all = append(all, earlier.Turn(t))
	}
	room := usual
	if context > 0 {
		room = min(max(context/4*3, least), most)
	}
	return earlier.Tell(all, room)
}
