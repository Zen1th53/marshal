//go:build governed

package app

// The shared operator-control actions (34, plus the five owner memory
// actions: confirm, edit, reject, tombstone and owner-read). The Ctrl+N menu
// commands add one scoped grant each.
var expectedLocalControlGrantCount = 39 + len(memoryMenuLocalControlActions) + len(menuRestLocalControlActions)
