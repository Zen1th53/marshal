//go:build governed

package tui

import (
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
)

// newNativeChatTransport returns the provider's transport. In this edition
// Claude asks before using a tool on the pipes Marshal already holds.
func newNativeChatTransport(provider string) (chattransport.Transport, error) {
	if provider == "claude" {
		return proposalmcp.NewClaudeChat(nil), nil
	}
	return app.NewNativeChatTransport(provider)
}

// startChatPermissionBroker starts nothing in this edition: Claude's
// questions need no broker (newNativeChatTransport).
func (w *Workspace) startChatPermissionBroker(string) (string, func(), error) {
	return "", func() {}, nil
}
