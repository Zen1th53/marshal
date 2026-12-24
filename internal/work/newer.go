package work

import "slices"

// Current are the runs without those that a later version stands for (Run.Newer), so
// that one piece of work is there once however often it was sent back.
func (h *Head) Current() ([]Run, error) {
	runs, err := h.Runs()
	return slices.DeleteFunc(runs, func(r Run) bool { return r.Newer != "" }), err
}

// newer finds for each run the last one that has its work in a later version. A
// version that was stopped, failed, changed nothing or was declined stands for none:
// then the one before it counts again. A merged run is only stood for by a merged one.
func newer(all []kept) map[string]string {
	next := map[string][]kept{}
	at := map[string]kept{}
	for _, k := range all {
		at[k.ID] = k
	}
	for _, k := range all {
		// What goes on after a merge begins from the user's branch: it is new work.
		if from, there := at[k.From]; there && k.Branch != "" && (k.AskSolve || k.Base == from.Base) {
			next[k.From] = append(next[k.From], k)
		}
	}
	found := map[string]string{}
	for _, k := range all {
		var last kept
		seen := map[string]bool{k.ID: true}
		for look := slices.Clone(next[k.ID]); len(look) > 0; look = look[1:] {
			one := look[0]
			if seen[one.ID] {
				continue
			}
			seen[one.ID] = true
			look = append(look, next[one.ID]...)
			stands := one.State == RunAccepted || k.State != RunAccepted && (one.State == Running || one.State == RunFinished && !one.Empty)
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
