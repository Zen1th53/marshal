//go:build governed

package tui

// startChatPermissionBroker refuses a Claude chat in this edition: Claude asks
// before it uses a tool, and here nothing can bring that question to the
// owner. A chat that cannot ask must not start.
func (w *Workspace) startChatPermissionBroker(string) (string, func(), error) {
	return "", nil, &chatRefusal{"Claude cannot be the Marshal in this edition yet: its questions before using a tool cannot reach you here. Choose Codex with /marshal model codex"}
}
