package terminal

import "sync"

// The figures of a worker leave out what was changed while its branch was
// connected. Those of connected work are counted from all that would be merged.

// tally holds these figures. The runs are read by several at once.
type tally struct {
	mu   sync.Mutex
	runs map[string]counted
}

// counted is what one version of connected work changes.
type counted struct {
	decision              string
	files, added, removed int
}

// recount puts the figures of a whole connection in the runs, asking for the changes once
// for each version. They stay with work that was merged. After an error they stay as
// they were.
func (w *window) recount(runs []Run) {
	t := &w.tally
	for i := range runs {
		r := &runs[i]
		t.mu.Lock()
		c, known := t.runs[r.ID]
		if !r.CanUndoJoin && r.State != RunAccepted {
			delete(t.runs, r.ID)
			known = false
		}
		t.mu.Unlock()
		if r.CanUndoJoin && !r.Joining && w.needs.Work.Diff != nil && (!known || c.decision != r.Decision) {
			if diff, err := w.needs.Work.Diff(w.ctx, r.ID); err == nil {
				c, known = counted{decision: r.Decision, files: len(diff.Files)}, true
				for _, f := range diff.Files {
					c.added, c.removed = c.added+f.Added, c.removed+f.Removed
				}
				t.mu.Lock()
				if t.runs == nil {
					t.runs = map[string]counted{}
				}
				t.runs[r.ID] = c
				t.mu.Unlock()
			}
		}
		if known {
			r.Files, r.Added, r.Removed = c.files, c.added, c.removed
		}
	}
}
