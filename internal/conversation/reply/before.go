package reply

import "github.com/Zen1th53/marshal/internal/conversation/reply/earlier"

// earlierLimit is how many characters of the earlier turns an engine is told.
const earlierLimit = 24_000

// Said is what was said in one earlier turn, without thinking and activities.
type Said struct {
	User  string
	Reply string
}

// Before returns the earlier turns as a text for an engine session that does
// not know them, or "" when there are none.
func Before(turns []Said) string {
	var all []earlier.Turn
	for _, t := range turns {
		all = append(all, earlier.Turn(t))
	}
	return earlier.Tell(all, earlierLimit)
}
