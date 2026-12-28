package tasks

// saying is what the engine said at its end that connected a branch.
type saying struct {
	text string
	seen bool // a reading has found the connection
}

// forgetSayings drops the words of connections that were taken back, in whatever window.
// It needs mu.
func (p *Page) forgetSayings(runs []Run) {
	for _, r := range runs {
		switch said := p.connected[r.ID]; {
		case said == nil:
		case r.CanUndoJoin:
			said.seen = true
		case said.seen && r.State != RunAccepted:
			delete(p.connected, r.ID)
		}
	}
}

// count is what one version of connected work changes.
type count struct {
	decision              string
	files, added, removed int
}

// count puts the figures of a whole connection in the runs: a worker's own ones leave out
// what the engine changed that connected its branch. The changes are asked for once for each
// version. After an error the figures stay as they were.
func (p *Page) count(runs []Run) map[string]count {
	p.mu.Lock()
	before := p.counted
	p.mu.Unlock()
	counted := map[string]count{}
	for i := range runs {
		r := &runs[i]
		c, known := before[r.ID]
		if r.CanUndoJoin && !r.Joining && p.needs.Diff != nil && (!known || c.decision != r.Decision) {
			if diff, err := p.needs.Diff(p.ctx, r.ID); err == nil {
				c, known = count{decision: r.Decision, files: len(diff.Files), added: diff.Added, removed: diff.Removed}, true
			}
		}
		if known && (r.CanUndoJoin || r.State == RunAccepted) {
			counted[r.ID] = c
			r.Files, r.Added, r.Removed = c.files, c.added, c.removed
		}
	}
	return counted
}
