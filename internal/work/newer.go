package work

import "slices"

// newer finds the latest version of each run. A result gives way to work in
// progress or another result the user can accept, including one with tree
// findings. Any continuation replaces unfinished or declined work. Only a
// merged version replaces a merged run.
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
			stands := one.State == RunAccepted || k.State != RunAccepted && (unfinished || one.State == Running || one.canDecide())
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
