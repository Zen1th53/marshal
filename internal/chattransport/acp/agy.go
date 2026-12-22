package acp

import (
	"fmt"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// AgyOptions is what a host decides for a conversation with agy.
type AgyOptions struct {
	// Version is Marshal's version, which agy is told.
	Version string
	// Instructions are added to agy's own instructions in a new session.
	Instructions string
	// MCPServers are the servers agy connects to in every session.
	MCPServers []MCPServer
	// Choices are set in every new process; see Options.Choices.
	Choices []chattransport.Choice
}

// NewAgy returns an unstarted session driver for agy. It refuses for now.
func NewAgy(AgyOptions, chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	return nil, fmt.Errorf("%w: agy is not available yet", chattransport.ErrUnqualified)
}
