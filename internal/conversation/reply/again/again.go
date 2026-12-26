package again

import "strings"

const (
	lost    = "[Marshal sent the user's message below once before and ended before the reply was complete. Look first at what is already done, and do only the rest.]"
	limited = "[A usage limit cut off the reply to the user's message below. The user has already seen this part of it. Go on from where it stopped, and do not repeat what is done.]"
	cut     = "[... the beginning is left out here ...]\n"
	most    = 24_000 // characters
)

// Lost is said when nobody knows how far the engine came.
func Lost() string { return lost }

// Limited is said after a limit, with what had arrived of the reply. It is ""
// when nothing had.
func Limited(arrived string) string {
	arrived = strings.TrimSpace(arrived)
	if arrived == "" {
		return ""
	}
	if all := []rune(arrived); len(all) > most {
		arrived = cut + string(all[len(all)-most:])
	}
	return limited + "\n" + arrived
}
