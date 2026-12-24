package marshal

import (
	"io"
	"slices"

	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// copiesOfTerminal is what the saved copies need in the terminal window, answered by the
// project branch.
func (r *root) copiesOfTerminal() terminal.Copies {
	return terminal.Copies{
		List: func() ([]terminal.SavedCopy, int, error) {
			all, unreadable, err := r.opened.Copies()
			return convert(all, func(c project.Copy) terminal.SavedCopy {
				return terminal.SavedCopy{ID: c.ID, Made: c.Made, Name: c.Name, Same: c.Same, Safety: c.Safety, Size: c.Size}
			}), unreadable, err
		},
		Save: func() error {
			_, err := r.opened.SaveCopy(inACopy...)
			return err
		},
		Check:   r.opened.CheckCopy,
		Restore: r.restoreCopy,
		Remove:  r.opened.RemoveCopy,
		Open: func(id string) (string, io.ReadCloser, error) {
			all, _, _ := r.opened.Copies()
			name := "project"
			if at := slices.IndexFunc(all, func(c project.Copy) bool { return c.ID == id }); at >= 0 {
				name = all[at].Name + " " + all[at].Made.Local().Format("2006-01-02 15.04")
			}
			content, err := r.opened.OpenCopy(id)
			return name + ".marshal-copy", content, err
		},
		Take: func(from io.Reader) error {
			_, err := r.opened.TakeCopy(from)
			return err
		},
	}
}
