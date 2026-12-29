package marshal

import (
	"io"
	"slices"

	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/web"
)

// inACopy are the places that go into a saved copy beside the records, which are the
// conversations, the memory, the tasks and the runs. The index of the code is made anew
// at any time and stays out. The last comparison and who builds a part are single files. The
// tree is what was found and chosen about the project's branches, and the places are what
// tasks point at.
var inACopy = []string{"architecture/map", "architecture/inside", "architecture/compared.json", "architecture/builders.json", "architecture/tree", "architecture/places"}

// copiesOfWeb is what the saved copies need in the Web window, answered by the project
// branch. Marshal starts anew to bring one back.
func (r *root) copiesOfWeb() web.CopiesNeeds {
	return web.CopiesNeeds{
		List: func() ([]web.ProjectCopy, int, error) {
			all, unreadable, err := r.opened.Copies()
			return convert(all, func(c project.Copy) web.ProjectCopy {
				return web.ProjectCopy{ID: c.ID, Made: c.Made, Name: c.Name, Same: c.Same, Safety: c.Safety, Size: c.Size}
			}), unreadable, err
		},
		Save: func() error {
			_, err := r.opened.SaveCopy(inACopy...)
			return err
		},
		Check:   r.opened.CheckCopy,
		Restore: func(id string) (string, error) { return startsAnew, r.restoreCopy(id) },
		Remove:  r.opened.RemoveCopy,
		Open:    r.openCopy,
		Take: func(from io.Reader) error {
			_, err := r.opened.TakeCopy(from)
			if err == nil {
				r.cleanCopies(false) // it can be from before a Forget
			}
			return err
		},
	}
}

// openCopy is a saved copy as a file, with its name, for both windows.
func (r *root) openCopy(id string) (string, io.ReadCloser, error) {
	all, _, _ := r.opened.Copies()
	name := "project"
	if at := slices.IndexFunc(all, func(c project.Copy) bool { return c.ID == id }); at >= 0 {
		name = all[at].Name + " " + all[at].Made.Local().Format("2006-01-02 15.04")
	}
	content, err := r.opened.OpenCopy(id)
	return name + ".marshal-copy", content, err
}
