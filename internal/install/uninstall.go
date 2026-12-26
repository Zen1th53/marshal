package install

import "github.com/Zen1th53/marshal/internal/install/uninstall"

// Uninstall removes this installation and its local reports after the user
// chooses removal. Stop crash recording and close other sessions first.
func (h *Head) Uninstall() error {
	return uninstall.Remove(h.reporter.Folder)
}
