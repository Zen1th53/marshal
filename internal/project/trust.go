package project

import (
	"path/filepath"

	opennode "github.com/Zen1th53/marshal/internal/project/open"
	"github.com/Zen1th53/marshal/internal/project/state"
)

const trustedFolder = "trusted-folder"

// ImportTrust runs before the first Open. Ignore browser keys, recent entries
// and project markers. All three can exist without any work in this folder.
func (h *Head) ImportTrust() error {
	const kind, key = "migration", "trusted-folders"
	if _, done, err := h.GetUser(kind, key); done || err != nil {
		return err
	}
	dir, err := h.projects()
	if err != nil {
		return err
	}
	return opennode.BeforeTrust(dir, func(all []opennode.Project) error {
		if _, done, err := h.GetUser(kind, key); done || err != nil {
			return err
		}
		for _, old := range all {
			if opennode.CheckFolder(old.Folder, old.Sign) != nil {
				continue
			}
			store := state.Store{Dir: filepath.Join(dir, old.ID, "records")}
			if store.HasWork() {
				if err := h.PutUser(Record{Kind: trustedFolder, Key: old.Folder, Bytes: []byte(old.Sign)}); err != nil {
					return err
				}
			}
		}
		return h.PutUser(Record{Kind: kind, Key: key})
	})
}

// Admit asks once per real path. A project ID follows a move, trust does not.
func (h *Head) Admit(p *Project, ask func() (bool, error)) (bool, error) {
	saved, found, err := h.GetUser(trustedFolder, p.Folder)
	if err != nil {
		return false, err
	}
	known := found && string(saved.Bytes) == p.sign
	if !known && (found || !state.Earlier(p.Folder).SavedSession()) {
		if yes, err := ask(); err != nil || !yes {
			return false, err
		}
	}
	if err := opennode.CheckFolder(p.Folder, p.sign); err != nil {
		return false, err
	}
	if !known {
		if err := h.PutUser(Record{Kind: trustedFolder, Key: p.Folder, Bytes: []byte(p.sign)}); err != nil {
			return false, err
		}
	}
	return true, nil
}
