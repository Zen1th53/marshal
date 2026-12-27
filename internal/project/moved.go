package project

import (
	"errors"
	"path/filepath"

	opennode "github.com/Zen1th53/marshal/internal/project/open"
	"github.com/Zen1th53/marshal/internal/project/running"
)

// MaybeMoved returns the project that p may be: when p was opened for the first time,
// exactly one known folder was gone, and it still is. A folder moved to another disk
// looks like that, and nothing else tells, so the user is asked: "Is this the project
// that was at <Folder>?" It is false when there is nothing to ask, or it was answered.
func (h *Head) MaybeMoved(p *Project) (Recent, bool, error) {
	dir, err := h.projects()
	if err != nil {
		return Recent{}, false, err
	}
	was, ok, err := opennode.MaybeMoved(dir, p.ID)
	if err != nil || !ok {
		return Recent{}, false, err
	}
	return Recent{Folder: was.Folder, Name: filepath.Base(was.Folder), Opened: was.Opened}, true, nil
}

// AnswerMoved is the user's click on that question. After yes, open the folder again: it
// is the former project then, with all its data. What p has saved until now is first
// saved as a copy, with the places that SaveCopy takes, so stop work before. After no,
// nothing changes. Neither is asked again.
func (h *Head) AnswerMoved(p *Project, yes bool, places ...string) error {
	dir, err := h.projects()
	if err != nil {
		return err
	}
	return opennode.AnswerMoved(dir, p.ID, yes, func(was opennode.Project) error {
		release, err := running.Lock(filepath.Join(dir, was.ID, "writer.lock"), false)
		if errors.Is(err, running.ErrBusy) {
			return ErrOpenElsewhere
		}
		if err != nil {
			return errors.New("Marshal could not lock this project.")
		}
		defer release()
		_, err = p.SaveCopy(places...)
		return err
	})
}
