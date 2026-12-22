//go:build linux && governed

package tui

import (
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
)

// pipedTransport is newNativeChatTransport with the processes of r.
func pipedTransport(provider string, r chattransport.Runner) (chattransport.Transport, error) {
	if provider == "claude" {
		return proposalmcp.NewClaudeChat(r), nil
	}
	return chattransport.New(provider, r)
}
