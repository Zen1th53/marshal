package work

import "slices"

// Wanted says for what a run needs the user.
type Wanted string

const (
	WantsWord    Wanted = "word"    // it is built: to be accepted, sent back or declined
	WantsAccount Wanted = "account" // the chosen account is gone and another is needed
	WantsLimit   Wanted = "limit"   // its worker met a limit, and nobody has gone on with it yet
	WantsCut     Wanted = "cut"     // the end of Marshal cut it off, and nobody has gone on with it yet
)

// wanted is the one rule for what waits for the user among the runs. Newer has to be
// filled in for all of them.
func wanted(all []kept, k kept) Wanted {
	switch {
	case k.Newer != "":
	case k.canDecide():
		return WantsWord
	case k.State == RunFailed && (k.AccountGone || k.Limit != nil) && !slices.ContainsFunc(all, k.takenUp):
		if k.AccountGone {
			return WantsAccount
		}
		return WantsLimit
	case k.State == RunStopped && k.Closed && !slices.ContainsFunc(all, k.takenUp):
		// One that never began to go on with earlier work is told of there, when that waits.
		from := slices.IndexFunc(all, func(a kept) bool { return a.ID == k.From })
		if k.Branch == "" && from >= 0 && wanted(all, all[from]) != "" {
			return ""
		}
		return WantsCut
	}
	return ""
}

// canDecide reports whether this result would need a decision if it were
// the latest version. A tree violation can leave even stopped work ready
// to accept, repair or decline.
func (k kept) canDecide() bool {
	if k.Empty {
		return false
	}
	if k.State == RunFinished {
		return true
	}
	return (k.State == RunStopped || k.State == RunFailed) && len(k.Breaks) > 0 &&
		k.Branch != "" && k.Limit == nil && !k.AccountGone && !k.Closed
}

// takenUp reports whether another run goes on with this one or does its task anew. One
// that was ended before it began does neither.
func (k kept) takenUp(by kept) bool {
	if by.ID == k.ID || by.State != Running && by.Branch == "" {
		return false
	}
	return by.From == k.ID || by.Started.After(k.Started) && sameTask(by.Task, k.Task)
}

func sameTask(a, b Task) bool {
	if a.ID != "" || b.ID != "" {
		return a.ID == b.ID
	}
	return a == b
}
