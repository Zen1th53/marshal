package earlier

import (
	"os"
	"path/filepath"
)

// SavedSession needs evidence outside the folder: an archive can bring its
// own .marshal files. Unlike a history search, do not follow an old name
// to a new project, or accept histories kept inside the project itself.
func (r Reader) SavedSession() bool {
	if !r.used() {
		return false
	}
	r.exact = true
	st := r.state()
	if st.failed != nil {
		return false
	}
	for _, e := range engines {
		if set := os.Getenv(e.home); set != "" && !filepath.IsAbs(set) {
			continue
		}
		if found, _ := r.histories(e, st); len(found) > 0 {
			return true
		}
	}
	found, _, _, err := r.openCode(st, "")
	return err == nil && len(found) > 0
}

func (r Reader) outside(file string) bool {
	if !filepath.IsAbs(file) {
		return false
	}
	real, err := filepath.EvalSymlinks(file)
	return err == nil && !within(r.Folder, real)
}
