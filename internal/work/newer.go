package work

import "slices"

// newer finds for each run the last one that has its work in a later version. For a
// result, a version that was stopped, failed, changed nothing or was declined stands for
// none: then the result counts again. Work that is no result, because it did not come to
// its end or was declined, is stood for by whatever went on from it, however that ended:
// it began with all that was there. A merged run is only stood for by a merged one.
func newer(all []kept) map[string]string {
	next := map[string][]kept{}
	at := map[string]kept{}
	for _, k := range all {
		at[k.ID] = k
	}
	for _, k := range all {
		from, there := at[k.From]
		if !there {
			continue
		}
		// What goes on after a merge begins from the user's branch: it is new work. One
		// that has not begun yet, or waits for its turn, has no branch and no base so far.
		begins := k.State == Running && k.Branch == "" && from.State != RunAccepted
		if begins || k.Branch != "" && (k.AskSolve || k.Base == from.Base) {
			next[k.From] = append(next[k.From], k)
		}
	}
	found := map[string]string{}
	for _, k := range all {
		unfinished := k.State == RunStopped || k.State == RunFailed || k.State == RunDeclined
		var last kept
		seen := map[string]bool{k.ID: true}
		for look := slices.Clone(next[k.ID]); len(look) > 0; look = look[1:] {
			one := look[0]
			if seen[one.ID] {
				continue
			}
			seen[one.ID] = true
			look = append(look, next[one.ID]...)
			stands := one.State == RunAccepted || k.State != RunAccepted && (unfinished || one.State == Running || one.State == RunFinished && !one.Empty)
			if stands && (last.ID == "" || one.Started.After(last.Started)) {
				last = one
			}
		}
		if last.ID != "" {
			found[k.ID] = last.ID
		}
	}
	return found
}
