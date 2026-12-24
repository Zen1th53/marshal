package recall

import "github.com/Zen1th53/marshal/internal/memory/recall/lately"

// Talk is one conversation, TalkTurn one message in it with its answer.
type (
	Talk     = lately.Talk
	TalkTurn = lately.Turn
)

// Choice is whose work the user lets Lately tell, as it is saved; Hidden is one
// entry of it.
type (
	Choice = lately.Choice
	Hidden = lately.Hidden
)

// Lately tells an engine what was done in the last conversations but those in
// except, at most limit characters.
func Lately(talks []Talk, except []string, engine string, c Choice, limit int) (string, error) {
	hidden, err := c.All()
	if err != nil { // what the user forbade is not known
		return "", err
	}
	return lately.Tell(talks, except, lately.Told(hidden, engine), limit), nil
}
