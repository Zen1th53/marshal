package marshal

import "github.com/Zen1th53/marshal/internal/architecture"

// openMap gives the architecture branch the project and a folder for its files.
// It scans nothing. Ask stays empty: a question of the engine while it draws the
// map could not be answered yet.
func (r *root) openMap() (*architecture.Project, error) {
	keep, err := r.opened.Place("architecture")
	if err != nil {
		return nil, err
	}
	return r.architecture.Open(architecture.Needs{Folder: r.opened.Folder, Keep: keep})
}
