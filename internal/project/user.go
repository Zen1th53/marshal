package project

import "github.com/Zen1th53/marshal/internal/project/state"

// Records of the user belong to the user and not to one project: settings, an
// answer that counts everywhere. They need no open project, and their kinds
// and keys never meet those of a project.

// PutUser saves a record of the user in one step, in place of the one with the
// same kind and key. After a crash the old or the new one is there, never a
// half.
func (h *Head) PutUser(r Record) error {
	s, err := h.userRecords()
	if err != nil {
		return err
	}
	return put(s, r)
}

// GetUser returns a record of the user, and false when there is none.
func (h *Head) GetUser(kind, key string) (Record, bool, error) {
	s, err := h.userRecords()
	if err != nil {
		return Record{}, false, err
	}
	return get(s, kind, key)
}

// ListUser returns the user's records of a kind, oldest first by their time,
// then by key. When some cannot be read, the others are returned together with
// the error.
func (h *Head) ListUser(kind string) ([]Record, error) {
	s, err := h.userRecords()
	if err != nil {
		return nil, err
	}
	return list(s, kind)
}

// DeleteUser removes a record of the user. Removing one that is not there is no
// error.
func (h *Head) DeleteUser(kind, key string) error {
	s, err := h.userRecords()
	if err != nil {
		return err
	}
	return s.Delete(kind, key)
}

func (h *Head) userRecords() (state.Store, error) {
	dir, err := h.kept()
	if err != nil {
		return state.Store{}, err
	}
	return state.OfUser(dir), nil
}
