package copies

import "slices"

// Turns returns the turns that a copy gets: all of them, or those before a
// given one. Those that leave names are left out. It is false when the given
// turn is not there.
func Turns(all []string, before string, leave func(id string) bool) ([]string, bool) {
	kept := all
	if before != "" {
		n := slices.Index(all, before)
		if n < 0 {
			return nil, false
		}
		kept = all[:n]
	}
	return slices.DeleteFunc(slices.Clone(kept), leave), true
}
