//go:build linux && !governed

package tui

import (
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// pipedTransport is newNativeChatTransport with the processes of r.
func pipedTransport(provider string, r chattransport.Runner) (chattransport.Transport, error) {
	return chattransport.New(provider, r)
}
